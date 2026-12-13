package main

import (
	"context"
	"encoding/json"
	"errors"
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
	_, err = newProvider(home, settings.APIAnthropicMessages, "https://api.anthropic.com", "", providers.CacheAuto, func(s string) string { return s }, nil)
	var ee *core.ExitError
	if !errors.As(err, &ee) || ee.Code != core.ExitUsage {
		t.Fatalf("anthropic-messages err = %v, want exit 2", err)
	}
	assert.Contains(t, ee.Reason, "anthropic-messages, which this jas does not support yet")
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

func TestPrepareKeyless_UnsupportedAPIDefersError(t *testing.T) {
	t.Setenv("JAS_HOME", testutil.TempHome(t))
	e, err := prepareNoProject(context.Background(), map[string]string{"provider": "anthropic", "model": "claude-opus-5-5"}, t.TempDir(), true)
	assert.NoErr(t, err)
	_, errc := e.provider.Stream(context.Background(), providers.Request{Model: "claude-opus-5-5"})
	var ee *core.ExitError
	if serr := <-errc; !errors.As(serr, &ee) || ee.Code != core.ExitUsage {
		t.Fatalf("Stream err = %v, want the deferred exit-2 error", serr)
	}
}
