package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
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
	// badThinking holds origins whose thinking blocks the API refused; they
	// are left out of later requests so each does not fail once first.
	badMu       sync.Mutex
	badThinking map[string]bool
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
	origin := ThinkingOrigin(anthropicAPI, req.Model)
	if a.thinkingRefused(origin) {
		req = withoutThinking(req)
	}
	resp, err := a.postOnce(ctx, req)
	var herr *HTTPError
	if !errors.As(err, &herr) {
		return resp, err
	}
	switch {
	case antModelRejected(herr):
		a.reject(RejectModel, req.Model, req.ReasoningEffort, herr.Body)
	case req.ReasoningEffort != "" && antEffortRejected(herr):
		effort := req.ReasoningEffort
		req.ReasoningEffort = "" // thinking blocks stay: they still get drop_block
		resp, rerr := a.postOnce(ctx, req)
		if rerr == nil { // only now is the effort known to be the cause
			a.reject(RejectEffort, req.Model, effort, herr.Body)
			a.SkipEffort(req.Model, effort)
		}
		return resp, rerr
	case antBadThinking(herr):
		return a.retryThinking(ctx, req, origin, err)
	}
	return resp, err
}

// retryThinking answers a 400 about thinking (a block the API will not
// take back, or a turn the thinking settings do not fit): resend without
// the blocks, as the API advises, then if that is still refused, without
// the thinking settings too. Neither is an effort refusal, so nothing is
// recorded; refused blocks are left out of later requests.
func (a *Anthropic) retryThinking(ctx context.Context, req Request, origin string, err error) (*http.Response, error) {
	if carriesThinking(req) {
		a.refuseThinking(origin)
		req = withoutThinking(req)
		resp, rerr := a.postOnce(ctx, req)
		var herr *HTTPError
		if rerr == nil || !errors.As(rerr, &herr) || !antBadThinking(herr) {
			return resp, rerr
		}
		err = rerr
	}
	if req.ReasoningEffort == "" {
		return nil, err
	}
	req.ReasoningEffort = ""
	return a.postOnce(ctx, req)
}

func (a *Anthropic) thinkingRefused(origin string) bool {
	a.badMu.Lock()
	defer a.badMu.Unlock()
	return a.badThinking[origin]
}

func (a *Anthropic) refuseThinking(origin string) {
	a.badMu.Lock()
	defer a.badMu.Unlock()
	if a.badThinking == nil {
		a.badThinking = map[string]bool{}
	}
	a.badThinking[origin] = true
}

func carriesThinking(req Request) bool {
	for _, m := range req.Messages {
		for _, b := range m.Content {
			if b.Type == BlockThinking {
				return true
			}
		}
	}
	return false
}

func (a *Anthropic) postOnce(ctx context.Context, req Request) (*http.Response, error) {
	enc, _ := encodeAnthropic(req, a.PromptCache)
	body, err := json.Marshal(enc)
	if err != nil {
		return nil, fmt.Errorf("encode request: %w", err)
	}
	r := retrier{HTTP: a.HTTP, Retries: a.Retries, Sleep: a.Sleep, APIKey: a.APIKey}
	return r.do(ctx, func(ctx context.Context) (*http.Request, error) {
		return a.newRequest(ctx, body, enc.Thinking != nil)
	}, antContextLength)
}

func (a *Anthropic) newRequest(ctx context.Context, body []byte, thinkingSettings bool) (*http.Request, error) {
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
	if thinkingSettings { // block_binding rides in the thinking settings and needs the beta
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

// antBadThinking: a 400 about the thinking blocks themselves (a bad
// signature, an edited block, a turn that must start with one). It is
// checked after antEffortRejected.
func antBadThinking(e *HTTPError) bool {
	return e.Status == http.StatusBadRequest && strings.Contains(strings.ToLower(e.Body), "thinking")
}

// antEffortRejected: a 400 that names the effort field jas sent.
func antEffortRejected(e *HTTPError) bool {
	if e.Status != http.StatusBadRequest {
		return false
	}
	b := strings.ToLower(e.Body)
	return strings.Contains(b, "effort") || strings.Contains(b, "output_config")
}
