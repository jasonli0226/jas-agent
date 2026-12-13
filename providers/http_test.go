package providers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// statusSeq serves the given statuses in order, then 200.
func statusSeq(t *testing.T, statuses []int, header http.Header, body string) (*httptest.Server, *int) {
	t.Helper()
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() { n++ }()
		if n < len(statuses) {
			for k, v := range header {
				w.Header()[k] = v
			}
			w.WriteHeader(statuses[n])
			fmt.Fprint(w, body)
			return
		}
		fmt.Fprint(w, "ok")
	}))
	t.Cleanup(srv.Close)
	return srv, &n
}

func getReq(url string) func(context.Context) (*http.Request, error) {
	return func(ctx context.Context) (*http.Request, error) {
		return http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader("{}"))
	}
}

func recordSleeps(waits *[]time.Duration) func(context.Context, time.Duration) error {
	return func(_ context.Context, d time.Duration) error { *waits = append(*waits, d); return nil }
}

func TestRetrier_RetriesThenSucceeds(t *testing.T) {
	srv, n := statusSeq(t, []int{503, 503}, nil, "busy")
	var waits []time.Duration
	resp, err := retrier{Sleep: recordSleeps(&waits)}.do(context.Background(), getReq(srv.URL), nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 || *n != 3 {
		t.Fatalf("status %d after %d requests, want 200 after 3", resp.StatusCode, *n)
	}
	if len(waits) != 2 || waits[0] != time.Second || waits[1] != 2*time.Second {
		t.Fatalf("waits %v, want [1s 2s]", waits)
	}
}

func TestRetrier_HonorsRetryAfter(t *testing.T) {
	srv, _ := statusSeq(t, []int{429}, http.Header{"Retry-After": {"7"}}, "slow down")
	var waits []time.Duration
	resp, err := retrier{Sleep: recordSleeps(&waits)}.do(context.Background(), getReq(srv.URL), nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if len(waits) != 1 || waits[0] != 7*time.Second {
		t.Fatalf("waits %v, want [7s]", waits)
	}
}

func TestRetrier_ClassifyStops(t *testing.T) {
	srv, n := statusSeq(t, []int{400}, nil, `{"error":"context_length_exceeded"}`)
	classify := func(h *HTTPError) error {
		if strings.Contains(h.Body, "context_length_exceeded") {
			return fmt.Errorf("%w: %s", ErrContextLength, h.Body)
		}
		return nil
	}
	_, err := retrier{Sleep: recordSleeps(new([]time.Duration))}.do(context.Background(), getReq(srv.URL), classify)
	if !errors.Is(err, ErrContextLength) || *n != 1 {
		t.Fatalf("err %v after %d requests, want ErrContextLength after 1", err, *n)
	}
}

func TestRetrier_RedactsKey(t *testing.T) {
	srv, _ := statusSeq(t, []int{401}, nil, "bad key sk-secret-123")
	_, err := retrier{APIKey: "sk-secret-123"}.do(context.Background(), getReq(srv.URL), nil)
	var herr *HTTPError
	if !errors.As(err, &herr) || strings.Contains(herr.Body, "sk-secret-123") || !strings.Contains(herr.Body, "[REDACTED]") {
		t.Fatalf("err %v, want a redacted HTTPError", err)
	}
}
