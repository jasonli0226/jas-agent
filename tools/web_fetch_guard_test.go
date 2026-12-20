package tools

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"testing"
	"time"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/internal/assert"
)

func TestBlockedFetchAddr(t *testing.T) {
	for _, tc := range []struct {
		ip      string
		blocked bool
	}{
		{"127.0.0.1", true},
		{"127.8.9.10", true},
		{"::1", true},
		{"10.1.2.3", true},
		{"172.16.0.1", true},
		{"192.168.1.1", true},
		{"169.254.169.254", true},
		{"100.64.0.1", true},
		{"0.0.0.0", true},
		{"0.1.2.3", true},
		{"::", true},
		{"fe80::1", true},
		{"fc00::1", true},
		{"fd00:ec2::254", true},
		{"::ffff:127.0.0.1", true},
		{"::ffff:169.254.169.254", true},
		{"224.0.0.1", true},
		{"ff02::1", true},
		{"93.184.215.14", false},
		{"8.8.8.8", false},
		{"2606:4700::1111", false},
	} {
		got := blockedFetchAddr(netip.MustParseAddr(tc.ip))
		if got != tc.blocked {
			t.Errorf("blockedFetchAddr(%s) = %v, want %v", tc.ip, got, tc.blocked)
		}
	}
}

func TestWebFetch_DefaultClientRefusesLoopback(t *testing.T) {
	hit := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hit = true
		_, _ = w.Write([]byte("secret"))
	}))
	defer srv.Close()

	u, _ := url.Parse(srv.URL)
	for _, target := range []string{srv.URL, "http://localhost:" + u.Port() + "/"} {
		r := call(t, WebFetch{}, core.ExecPolicy{}, `{"url":`+mustJSON(target)+`}`)
		assert.Eq(t, r.IsError, true)
		assert.Contains(t, r.Output, "private or local address")
	}
	assert.Eq(t, hit, false)
}

// A redirect from an allowed host to a blocked one is refused at the dial,
// so DNS answers and Location headers cannot route around the guard.
func TestWebFetch_RefusesRedirectToBlockedAddr(t *testing.T) {
	hitB := false
	b := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hitB = true
		_, _ = w.Write([]byte("metadata"))
	}))
	defer b.Close()
	a := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, b.URL, http.StatusFound)
	}))
	defer a.Close()

	bAddr := netip.MustParseAddrPort(b.Listener.Addr().String())
	client := newFetchClient(5*time.Second, nil, func(ap netip.AddrPort) bool { return ap == bAddr })
	r := call(t, WebFetch{Client: client}, core.ExecPolicy{}, `{"url":`+mustJSON(a.URL)+`}`)
	assert.Eq(t, r.IsError, true)
	assert.Contains(t, r.Output, "private or local address")
	assert.Eq(t, hitB, false)
}

// A configured proxy on a private address stays reachable; the target is
// still checked before the request goes to the proxy.
func TestWebFetch_ProxyOnPrivateAddr(t *testing.T) {
	var got string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.URL.String()
		_, _ = w.Write([]byte("via proxy"))
	}))
	defer proxy.Close()
	proxyURL, _ := url.Parse(proxy.URL)

	client := newFetchClient(5*time.Second, func(*url.URL) (*url.URL, error) { return proxyURL, nil }, blockedFetchAddrPort)
	r := call(t, WebFetch{Client: client}, core.ExecPolicy{}, `{"url":"http://93.184.215.14/page"}`)
	assert.Eq(t, r.IsError, false)
	assert.Contains(t, r.Output, "via proxy")
	assert.Eq(t, got, "http://93.184.215.14/page")

	got = ""
	r = call(t, WebFetch{Client: client}, core.ExecPolicy{}, `{"url":"http://169.254.169.254/latest/meta-data/"}`)
	assert.Eq(t, r.IsError, true)
	assert.Contains(t, r.Output, "private or local address")
	assert.Eq(t, got, "")
}
