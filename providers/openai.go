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

// ErrContextLength is returned when the provider rejects the request because
// the prompt exceeds the model's context window.
var ErrContextLength = errors.New("context_length_exceeded")

// ErrStreamTruncated is returned when the stream ends without a finish_reason,
// e.g. because the connection dropped mid-answer.
var ErrStreamTruncated = errors.New("stream ended without finish_reason")

// HTTPError is a non-2xx response. It never includes request headers (and so
// never the API key).
type HTTPError struct {
	Status int
	Body   string
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("provider returned HTTP %d: %s", e.Status, e.Body)
}

// OpenAI talks to any OpenAI-compatible /chat/completions endpoint.
type OpenAI struct {
	BaseURL, APIKey string
	HTTP            *http.Client
	IdleTimeout     time.Duration
	Retries         int // retries after the first attempt; 0 means the default (3)
	// Sleep waits d or returns ctx.Err() if ctx ends first; nil uses a timer.
	Sleep func(ctx context.Context, d time.Duration) error
	// OnReject, when set, hears when the endpoint refuses the model id or
	// the reasoning effort with HTTP 400; reason is the provider's message.
	OnReject func(kind RejectKind, model, effort, reason string)
	// PromptCache says when requests carry prompt cache markers.
	PromptCache CacheMode

	mu       sync.Mutex
	noEffort map[[2]string]bool // model, effort pairs sent without the effort
}

var _ Provider = (*OpenAI)(nil)

// Stream implements Provider.
func (o *OpenAI) Stream(ctx context.Context, req Request) (<-chan StreamEvent, <-chan error) {
	out := make(chan StreamEvent)
	errc := make(chan error, 1)
	go func() {
		defer close(out)
		defer close(errc)
		if err := o.run(ctx, req, out); err != nil {
			errc <- err
		}
	}()
	return out, errc
}

func (o *OpenAI) run(ctx context.Context, req Request, out chan<- StreamEvent) error {
	// Cancelling on every return path releases the ReadSSE goroutines.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	resp, err := o.post(ctx, req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	payloads, sseErr := ReadSSE(ctx, resp.Body, o.IdleTimeout)
	finished := false
	for p := range payloads {
		evs, err := parseChunk(p)
		if err != nil {
			return err
		}
		for _, ev := range evs {
			if ev.FinishReason != "" {
				finished = true
			}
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
	if !finished {
		return ErrStreamTruncated
	}
	return nil
}

// post sends req. A model that refuses the reasoning effort gets the request
// once more without it, and no such effort for the rest of the process.
func (o *OpenAI) post(ctx context.Context, req Request) (*http.Response, error) {
	if req.ReasoningEffort != "" && o.effortSkipped(req.Model, req.ReasoningEffort) {
		req.ReasoningEffort = ""
	}
	resp, err := o.postOnce(ctx, req)
	var herr *HTTPError
	if !errors.As(err, &herr) {
		return resp, err
	}
	switch {
	case modelRejected(herr):
		o.reject(RejectModel, req, herr)
	case req.ReasoningEffort != "" && effortRejected(herr):
		o.reject(RejectEffort, req, herr)
		o.SkipEffort(req.Model, req.ReasoningEffort)
		req.ReasoningEffort = ""
		return o.postOnce(ctx, req)
	case herr.Status == http.StatusBadRequest && strings.Contains(strings.ToLower(herr.Body), "cache") &&
		cacheWanted(req.Model, strings.Contains(o.BaseURL, "openrouter.ai"), o.PromptCache):
		// An endpoint that refuses the markers fails every request; say
		// which setting turns them off. Only when the refusal names the
		// cache, so an unrelated 400 does not send users to the setting.
		return resp, fmt.Errorf("%w (the request carried prompt cache markers; set prompt_cache: off if this endpoint refuses them)", err)
	}
	return resp, err
}

func (o *OpenAI) postOnce(ctx context.Context, req Request) (*http.Response, error) {
	body, err := json.Marshal(encodeRequest(req, strings.Contains(o.BaseURL, "openrouter.ai"), o.PromptCache))
	if err != nil {
		return nil, fmt.Errorf("encode request: %w", err)
	}
	r := retrier{HTTP: o.HTTP, Retries: o.Retries, Sleep: o.Sleep, APIKey: o.APIKey}
	return r.do(ctx, func(ctx context.Context) (*http.Request, error) { return o.newRequest(ctx, body) }, contextLengthOpenAI)
}

func (o *OpenAI) newRequest(ctx context.Context, body []byte) (*http.Request, error) {
	url := strings.TrimRight(o.BaseURL, "/") + "/chat/completions"
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	hr.Header.Set("Content-Type", "application/json")
	hr.Header.Set("Accept", "text/event-stream")
	if o.APIKey != "" {
		hr.Header.Set("Authorization", "Bearer "+o.APIKey)
	}
	return hr, nil
}

func contextLengthOpenAI(herr *HTTPError) error {
	if herr.Status == http.StatusBadRequest && strings.Contains(herr.Body, "context_length_exceeded") {
		return fmt.Errorf("%w: %s", ErrContextLength, herr.Body)
	}
	return nil
}
