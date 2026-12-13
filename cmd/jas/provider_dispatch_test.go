package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/internal/assert"
	"github.com/jasonli0226/jas-agent/internal/testutil"
	"github.com/jasonli0226/jas-agent/providers"
	"github.com/jasonli0226/jas-agent/providers/fake"
	"github.com/jasonli0226/jas-agent/settings"
)

func TestNewProvider_Dispatch(t *testing.T) {
	home := t.TempDir()
	assert.NoErr(t, recordReject(home, providers.RejectEffort, "http://h", "m", "off", "mandatory", time.Now()))
	p, err := newProvider(home, settings.APIOpenAICompletions, "http://h", "", providers.CacheAuto, func(s string) string { return s }, nil)
	assert.NoErr(t, err)
	if _, ok := p.(*providers.OpenAI); !ok {
		t.Fatalf("openai-completions built %T", p)
	}

	var body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		body = string(b)
		w.Header().Set("Content-Type", "text/event-stream")
		w.Write(antFixture(t))
	}))
	defer srv.Close()
	assert.NoErr(t, recordReject(home, providers.RejectEffort, srv.URL, "m", "low", "no effort", time.Now()))
	p, err = newProvider(home, settings.APIAnthropicMessages, srv.URL, "k", providers.CacheAuto, func(s string) string { return s }, nil)
	assert.NoErr(t, err)
	if _, ok := p.(*providers.Anthropic); !ok {
		t.Fatalf("anthropic-messages built %T", p)
	}
	out, errc := p.Stream(context.Background(), providers.Request{Model: "m", ReasoningEffort: "low",
		Messages: []providers.Message{{Role: providers.RoleUser, Content: []providers.ContentBlock{{Type: providers.BlockText, Text: "hi"}}}}})
	for range out {
	}
	assert.NoErr(t, <-errc)
	if strings.Contains(body, "output_config") {
		t.Fatalf("a remembered effort refusal was not applied: %s", body)
	}

	_, err = newProvider(home, "grpc", "http://h", "", providers.CacheAuto, func(s string) string { return s }, nil)
	var ee *core.ExitError
	if !errors.As(err, &ee) || ee.Code != core.ExitUsage {
		t.Fatalf("unknown api err = %v, want exit 2", err)
	}
}

func antFixture(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "providers", "testdata", "anthropic_text.sse"))
	assert.NoErr(t, err)
	return b
}

func TestCLI_AnthropicRunAgainstFixture(t *testing.T) {
	var path, key string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, key = r.URL.Path, r.Header.Get("x-api-key")
		w.Header().Set("Content-Type", "text/event-stream")
		w.Write(antFixture(t))
	}))
	defer srv.Close()
	home := testutil.TempHome(t)
	assert.NoErr(t, os.WriteFile(filepath.Join(home, "config.json"),
		[]byte(`{"model":"ant/claude-opus-5-5","providers":{"ant":{"base_url":"`+srv.URL+`","api":"anthropic-messages"}}}`), 0o600))
	out, errOut, code := runJas(t, []string{"JAS_HOME=" + home, "JAS_API_KEY=k"}, "run", "--json", "say hi")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	assert.Eq(t, path, "/v1/messages")
	assert.Eq(t, key, "k")
	assert.Contains(t, out, `"api":"anthropic-messages"`)
	assert.Contains(t, out, "Hello world")
}

// streamOnly is a Provider with no Models method.
type streamOnly struct{}

func (streamOnly) Stream(context.Context, providers.Request) (<-chan providers.StreamEvent, <-chan error) {
	return nil, nil
}

func TestCheckModel_SkipsListWithoutModelLister(t *testing.T) {
	e := rejectEnv(t, "not-in-catalog/model-x", "https://openrouter.ai/api/v1", "")
	assert.NoErr(t, e.checkModel(context.Background(), streamOnly{}))
}

func TestQualified_NoDoublePrefix(t *testing.T) {
	cases := []struct{ provider, model, want string }{
		{"openai", "openai/gpt-5", "openai/gpt-5"},
		{"openai", "gpt-5", "openai/gpt-5"},
		{"openrouter", "anthropic/claude-sonnet-5", "openrouter/anthropic/claude-sonnet-5"},
	}
	for _, c := range cases {
		b := &chatBackend{e: &env{cfg: settings.Run{Provider: c.provider}}}
		if got := b.qualified(c.model); got != c.want {
			t.Errorf("provider %s, model %s: got %s, want %s", c.provider, c.model, got, c.want)
		}
	}
}

func TestRun_SessionStartedHasAPI(t *testing.T) {
	url, _ := testutil.FakeOpenAI(t, []fake.Turn{{Text: "hi"}})
	out, errOut, code := runJas(t, []string{"JAS_MODEL=m", "JAS_BASE_URL=" + url, "JAS_API_KEY=test"}, "run", "--json", "say hi")
	assert.Eq(t, code, 0)
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("stdout line is not JSON: %q (stderr %q)", l, errOut)
		}
		if m["type"] == "session_started" {
			assert.Eq(t, m["api"], any(settings.APIOpenAICompletions))
			return
		}
	}
	t.Fatal("no session_started event")
}

// A config from a newer jas may name an api this one does not know; commands
// that call no model must still run.
func TestPrepareKeyless_UnknownAPIDefersError(t *testing.T) {
	home := testutil.TempHome(t)
	t.Setenv("JAS_HOME", home)
	assert.NoErr(t, os.WriteFile(filepath.Join(home, "config.json"),
		[]byte(`{"provider":"future","model":"m","providers":{"future":{"base_url":"http://h","api":"some-future-api"}}}`), 0o600))
	e, err := prepareNoProject(context.Background(), nil, t.TempDir(), true)
	assert.NoErr(t, err)
	_, errc := e.provider.Stream(context.Background(), providers.Request{Model: "m"})
	var ee *core.ExitError
	if serr := <-errc; !errors.As(serr, &ee) || ee.Code != core.ExitUsage {
		t.Fatalf("Stream err = %v, want the deferred exit-2 error", serr)
	}
}
