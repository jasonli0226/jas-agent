package tools

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/internal/assert"
)

func countingServer(t *testing.T, status int) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/old", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/page", http.StatusFound)
	})
	mux.HandleFunc("/page", func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		w.Header().Set("Content-Type", "text/plain")
		w.WriteHeader(status)
		fmt.Fprintf(w, "body %d", n)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, &hits
}

func TestWebFetchCache_HitSkipsNetwork(t *testing.T) {
	srv, hits := countingServer(t, http.StatusOK)
	tl := WebFetch{Client: srv.Client(), Cache: NewFetchCache(time.Minute, 8)}
	first := call(t, tl, core.ExecPolicy{}, `{"url":`+mustJSON(srv.URL+"/page")+`}`)
	second := call(t, tl, core.ExecPolicy{}, `{"url":`+mustJSON(srv.URL+"/page#section")+`}`)
	assert.Eq(t, hits.Load(), int32(1))
	assert.Eq(t, second.Output, first.Output)
	assert.Eq(t, second.Origin, srv.URL+"/page")
}

func TestWebFetchCache_RedirectStoresBothURLs(t *testing.T) {
	srv, hits := countingServer(t, http.StatusOK)
	tl := WebFetch{Client: srv.Client(), Cache: NewFetchCache(time.Minute, 8)}
	call(t, tl, core.ExecPolicy{}, `{"url":`+mustJSON(srv.URL+"/old")+`}`)
	again := call(t, tl, core.ExecPolicy{}, `{"url":`+mustJSON(srv.URL+"/old")+`}`)
	final := call(t, tl, core.ExecPolicy{}, `{"url":`+mustJSON(srv.URL+"/page")+`}`)
	assert.Eq(t, hits.Load(), int32(1))
	assert.Eq(t, again.Origin, srv.URL+"/page")
	assert.Eq(t, final.Output, "body 1")
}

func TestWebFetchCache_Expires(t *testing.T) {
	srv, hits := countingServer(t, http.StatusOK)
	c := NewFetchCache(time.Minute, 8)
	now := time.Unix(1000, 0)
	c.now = func() time.Time { return now }
	tl := WebFetch{Client: srv.Client(), Cache: c}
	call(t, tl, core.ExecPolicy{}, `{"url":`+mustJSON(srv.URL+"/page")+`}`)
	now = now.Add(time.Minute)
	r := call(t, tl, core.ExecPolicy{}, `{"url":`+mustJSON(srv.URL+"/page")+`}`)
	assert.Eq(t, hits.Load(), int32(2))
	assert.Eq(t, r.Output, "body 2")
}

func TestWebFetchCache_ErrorsNotCached(t *testing.T) {
	srv, hits := countingServer(t, http.StatusServiceUnavailable)
	tl := WebFetch{Client: srv.Client(), Cache: NewFetchCache(time.Minute, 8)}
	call(t, tl, core.ExecPolicy{}, `{"url":`+mustJSON(srv.URL+"/page")+`}`)
	r := call(t, tl, core.ExecPolicy{}, `{"url":`+mustJSON(srv.URL+"/page")+`}`)
	assert.Eq(t, hits.Load(), int32(2))
	assert.Eq(t, r.IsError, true)
}

func TestWebFetchCache_HitHonorsOutputLimit(t *testing.T) {
	srv, _ := countingServer(t, http.StatusOK)
	tl := WebFetch{Client: srv.Client(), Cache: NewFetchCache(time.Minute, 8)}
	call(t, tl, core.ExecPolicy{}, `{"url":`+mustJSON(srv.URL+"/page")+`}`)
	r := call(t, tl, core.ExecPolicy{MaxOutput: 3}, `{"url":`+mustJSON(srv.URL+"/page")+`}`)
	if r.Output == "body 1" {
		t.Fatalf("hit ignored the output limit: %q", r.Output)
	}
}

func TestFetchCache_EvictsAtCapacity(t *testing.T) {
	c := NewFetchCache(time.Minute, 2)
	now := time.Unix(1000, 0)
	c.now = func() time.Time { return now }
	c.put("a", "a", "a")
	now = now.Add(time.Second)
	c.put("b", "b", "b")
	now = now.Add(time.Second)
	c.put("c", "c", "c")
	_, okA := c.get("a")
	_, okC := c.get("c")
	assert.Eq(t, okA, false)
	assert.Eq(t, okC, true)
	assert.Eq(t, len(c.entries), 2)
}

func TestWeb_FetchUsesSharedCache(t *testing.T) {
	assert.Eq(t, Web("")[0].(WebFetch).Cache, sharedFetchCache)
}
