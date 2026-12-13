package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// Anthropic talks to an Anthropic Messages endpoint (POST <base>/v1/messages).
type Anthropic struct {
	BaseURL, APIKey string
	HTTP            *http.Client
	IdleTimeout     time.Duration
	Retries         int // retries after the first attempt; 0 means the default (3)
	// Sleep waits d or returns ctx.Err() if ctx ends first; nil uses a timer.
	Sleep       func(ctx context.Context, d time.Duration) error
	PromptCache CacheMode

	rejectMemory
}

var (
	_ Provider = (*Anthropic)(nil)
	_ Rejecter = (*Anthropic)(nil)
)

// Stream implements Provider.
func (a *Anthropic) Stream(ctx context.Context, req Request) (<-chan StreamEvent, <-chan error) {
	out := make(chan StreamEvent)
	errc := make(chan error, 1)
	go func() {
		defer close(out)
		defer close(errc)
		if err := a.run(ctx, req, out); err != nil {
			errc <- err
		}
	}()
	return out, errc
}

func (a *Anthropic) run(ctx context.Context, req Request, out chan<- StreamEvent) error {
	// Cancelling on every return path releases the ReadSSE goroutines.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	resp, err := a.post(ctx, req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	p := &antParser{origin: ThinkingOrigin(anthropicAPI, req.Model)}
	payloads, sseErr := ReadSSE(ctx, resp.Body, a.IdleTimeout)
	for payload := range payloads {
		evs, err := p.parse(payload)
		if err != nil {
			return err
		}
		for _, ev := range evs {
			select {
			case out <- ev:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
	if err := <-sseErr; err != nil {
		return err
	}
	if !p.finished {
		return ErrStreamTruncated
	}
	return nil
}

// post sends req. A model that refuses the effort or adaptive thinking gets
// the request once more without them, and no such effort for the rest of
// the process.
func (a *Anthropic) post(ctx context.Context, req Request) (*http.Response, error) {
	if req.ReasoningEffort != "" && a.effortSkipped(req.Model, req.ReasoningEffort) {
		req.ReasoningEffort = ""
	}
	resp, err := a.postOnce(ctx, req)
	var herr *HTTPError
	if !errors.As(err, &herr) {
		return resp, err
	}
	switch {
	case antBadThinking(herr):
		// A thinking block the API will not take back: its own advice is to
		// resend without the blocks. Not a refusal, so nothing is remembered.
		return a.postOnce(ctx, withoutThinking(req))
	case antModelRejected(herr):
		a.reject(RejectModel, req.Model, req.ReasoningEffort, herr.Body)
	case req.ReasoningEffort != "" && antEffortRejected(herr):
		a.reject(RejectEffort, req.Model, req.ReasoningEffort, herr.Body)
		a.SkipEffort(req.Model, req.ReasoningEffort)
		req.ReasoningEffort = ""
		return a.postOnce(ctx, withoutThinking(req))
	}
	return resp, err
}

func (a *Anthropic) postOnce(ctx context.Context, req Request) (*http.Response, error) {
	enc, carriesThinking := encodeAnthropic(req, a.PromptCache)
	body, err := json.Marshal(enc)
	if err != nil {
		return nil, fmt.Errorf("encode request: %w", err)
	}
	r := retrier{HTTP: a.HTTP, Retries: a.Retries, Sleep: a.Sleep, APIKey: a.APIKey}
	return r.do(ctx, func(ctx context.Context) (*http.Request, error) {
		return a.newRequest(ctx, body, carriesThinking)
	}, antContextLength)
}

func (a *Anthropic) newRequest(ctx context.Context, body []byte, carriesThinking bool) (*http.Request, error) {
	url := strings.TrimRight(a.BaseURL, "/") + "/v1/messages"
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	hr.Header.Set("Content-Type", "application/json")
	hr.Header.Set("Accept", "text/event-stream")
	hr.Header.Set("anthropic-version", anthropicVersion)
	if a.APIKey != "" {
		hr.Header.Set("x-api-key", a.APIKey)
	}
	if carriesThinking {
		hr.Header.Set("anthropic-beta", anthropicThinkingBeta)
	}
	return hr, nil
}

// withoutThinking drops thinking blocks, for a retry to a model that
// refused the thinking settings they require.
func withoutThinking(req Request) Request {
	msgs := make([]Message, len(req.Messages))
	for i, m := range req.Messages {
		msgs[i] = m
		var kept []ContentBlock
		for _, b := range m.Content {
			if b.Type != BlockThinking {
				kept = append(kept, b)
			}
		}
		msgs[i].Content = kept
	}
	req.Messages = msgs
	return req
}

func antContextLength(herr *HTTPError) error {
	if herr.Status == http.StatusBadRequest && strings.Contains(strings.ToLower(herr.Body), "prompt is too long") {
		return fmt.Errorf("%w: %s", ErrContextLength, herr.Body)
	}
	return nil
}

// antModelRejected: the Messages API answers an unknown model with 404
// not_found_error naming the model.
func antModelRejected(e *HTTPError) bool {
	b := strings.ToLower(e.Body)
	return e.Status == http.StatusNotFound && strings.Contains(b, "not_found_error") && strings.Contains(b, "model")
}

// antBadThinking: a 400 about a thinking block's signature (altered, or
// bound to a conversation jas has since edited).
func antBadThinking(e *HTTPError) bool {
	b := strings.ToLower(e.Body)
	return e.Status == http.StatusBadRequest && strings.Contains(b, "signature") && strings.Contains(b, "thinking")
}

// antEffortRejected: a 400 that names the effort or thinking settings.
func antEffortRejected(e *HTTPError) bool {
	if e.Status != http.StatusBadRequest {
		return false
	}
	b := strings.ToLower(e.Body)
	return strings.Contains(b, "effort") || strings.Contains(b, "output_config") || strings.Contains(b, "thinking")
}
