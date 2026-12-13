package providers

import (
	"context"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	defaultRetries   = 3
	maxErrBodyBytes  = 4096
	baseRetryBackoff = time.Second
	maxRetryWait     = 60 * time.Second
)

// retrier is the HTTP retry policy every adapter shares.
type retrier struct {
	HTTP    *http.Client                               // nil = http.DefaultClient
	Retries int                                        // retries after the first attempt; <=0 = defaultRetries
	Sleep   func(context.Context, time.Duration) error // nil = a timer
	APIKey  string                                     // redacted from error bodies
}

// do sends newReq's request until it succeeds, fails with a non-retryable
// status, or runs out of retries. classify sees every non-2xx HTTPError
// first; a non-nil result ends the loop with that error.
func (r retrier) do(ctx context.Context, newReq func(context.Context) (*http.Request, error), classify func(*HTTPError) error) (*http.Response, error) {
	retries := r.Retries
	if retries <= 0 {
		retries = defaultRetries
	}
	client := r.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	sleep := r.Sleep
	if sleep == nil {
		sleep = sleepCtx
	}
	backoff := baseRetryBackoff
	for attempt := 0; ; attempt++ {
		var resp *http.Response
		hr, err := newReq(ctx)
		if err != nil {
			return nil, err
		}
		resp, err = client.Do(hr)
		wait := backoff
		switch {
		case err != nil:
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			// Transport errors before any body byte are retryable.
		case resp.StatusCode/100 == 2:
			return resp, nil
		default:
			herr := readHTTPError(resp, r.APIKey)
			if classify != nil {
				if cerr := classify(herr); cerr != nil {
					return nil, cerr
				}
			}
			if !retryableStatus(herr.Status) {
				return nil, herr
			}
			err = herr
			if ra := parseRetryAfter(resp.Header.Get("Retry-After")); ra > 0 {
				wait = ra
			}
		}
		if attempt >= retries {
			return nil, err
		}
		if wait > maxRetryWait {
			wait = maxRetryWait
		}
		if err := sleep(ctx, wait); err != nil {
			return nil, err
		}
		backoff *= 2
	}
}

func readHTTPError(resp *http.Response, apiKey string) *HTTPError {
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrBodyBytes))
	body := string(b)
	if apiKey != "" {
		body = strings.ReplaceAll(body, apiKey, "[REDACTED]")
	}
	return &HTTPError{Status: resp.StatusCode, Body: body}
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func retryableStatus(s int) bool {
	return s == http.StatusRequestTimeout || s == http.StatusTooManyRequests || s >= 500
}

func parseRetryAfter(v string) time.Duration {
	if secs, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && secs > 0 {
		return time.Duration(secs) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil {
		if d := time.Until(t); d > 0 {
			return d
		}
	}
	return 0
}
