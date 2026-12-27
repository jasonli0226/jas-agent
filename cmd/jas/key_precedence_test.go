package main

import (
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
	"github.com/jasonli0226/jas-agent/internal/testutil"
	"github.com/jasonli0226/jas-agent/providers/fake"
)

// authSpy proxies to a fake backend and records the Authorization header.
func authSpy(t *testing.T) (string, *string) {
	t.Helper()
	backend, _ := testutil.FakeOpenAI(t, []fake.Turn{{Text: "ok"}})
	target, _ := url.Parse(backend)
	proxy := httputil.NewSingleHostReverseProxy(target)
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("Authorization")
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, &got
}

func TestCLI_StoredKeyBeatsJasAPIKey(t *testing.T) {
	srvURL, got := authSpy(t)
	home := testutil.TempHome(t)
	assert.NoErr(t, os.WriteFile(filepath.Join(home, "auth.json"), []byte(`{"vllm":{"key":"stored-secret"}}`), 0o600))
	assert.NoErr(t, os.WriteFile(filepath.Join(home, "config.json"), []byte(`{"provider":"vllm","model":"m","providers":{"vllm":{"base_url":"`+srvURL+`"}}}`), 0o600))
	_, errOut, code := runJas(t, []string{"JAS_HOME=" + home, "JAS_API_KEY=jas-env-key"}, "run", "task")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	assert.Eq(t, *got, "Bearer stored-secret")
}

func TestSessionRedactor_CoversEveryUsableKey(t *testing.T) {
	t.Setenv("JAS_API_KEY", "jas-env-key-XYZ123456")
	t.Setenv("OPENAI_API_KEY", "sk-openai-ABC987654")
	r := sessionRedactor("sk-openai-ABC987654", nil, nil)
	out := r.Redact("leak jas-env-key-XYZ123456 and sk-openai-ABC987654")
	if strings.Contains(out, "jas-env-key") || strings.Contains(out, "sk-openai") {
		t.Fatalf("unredacted: %q", out)
	}
}
