package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/internal/assert"
	"github.com/jasonli0226/jas-agent/internal/testutil"
	"github.com/jasonli0226/jas-agent/settings"
)

// modelsBackend is a chat on defaultProvider with a named provider "er" at
// erURL and, with openRouterKey, a stored OpenRouter key.
func modelsBackend(t *testing.T, defaultProvider, erURL string, openRouterKey bool) *chatBackend {
	t.Helper()
	t.Setenv("OPENROUTER_API_KEY", "")
	t.Setenv(settings.EnvAPIKey, "")
	e := testEnv(t)
	e.cfg.Provider, e.cfg.Model, e.cfg.BaseURL = defaultProvider, "er/a", ""
	e.layers = settings.Layers{Global: settings.File{Providers: map[string]settings.ProviderEntry{"er": {BaseURL: erURL}}}}
	if openRouterKey {
		e.auth = map[string]settings.AuthEntry{settings.ProviderOpenRouter: {Key: "or-key"}}
	}
	return &chatBackend{e: e}
}

func sourceNames(b *chatBackend) []string {
	var names []string
	for _, s := range b.ModelSources() {
		names = append(names, s.Provider)
	}
	return names
}

func TestModels_ListsOpenRouterBesideNamedProvider(t *testing.T) {
	for _, def := range []string{settings.ProviderCustom, settings.ProviderOpenRouter, "er"} {
		t.Run(def, func(t *testing.T) {
			b := modelsBackend(t, def, "http://er/v1", true)
			got := b.Models()
			assert.Eq(t, slices.Contains(got, "er/a"), true)
			assert.Eq(t, slices.Contains(got, "openrouter/z-ai/glm-5.3"), true)
			assert.Eq(t, strings.Join(sourceNames(b), ","), "er,openrouter")
		})
	}
}

func TestModels_NoOpenRouterKeyHidesCatalog(t *testing.T) {
	b := modelsBackend(t, settings.ProviderCustom, "http://er/v1", false)
	assert.Eq(t, strings.Join(b.Models(), ","), "er/a")
	assert.Eq(t, strings.Join(sourceNames(b), ","), "er")
}

func TestModels_IncludesStaleCache(t *testing.T) {
	b := modelsBackend(t, settings.ProviderCustom, "http://er/v1", false)
	fill := func(at time.Time) {
		t.Helper()
		assert.NoErr(t, saveModelsCache(b.e.home, "http://er/v1", modelsCache{At: at, IDs: []string{"cached/x"}}))
	}
	fill(time.Now().Add(-modelsTTL - time.Hour))
	assert.Eq(t, strings.Join(b.Models(), ","), "er/a,er/cached/x")
	assert.Eq(t, strings.Join(sourceNames(b), ","), "er")
	fill(time.Now())
	assert.Eq(t, strings.Join(b.Models(), ","), "er/a,er/cached/x")
	assert.Eq(t, len(b.ModelSources()), 0)
}

func TestModelSources_NeverSendsJASAPIKey(t *testing.T) {
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{"data":[{"id":"v/m"}]}`))
	}))
	defer srv.Close()
	b := modelsBackend(t, settings.ProviderCustom, srv.URL, false)
	t.Setenv(settings.EnvAPIKey, "other-vendor-key")
	srcs := b.ModelSources()
	assert.Eq(t, len(srcs), 1)
	ids, err := srcs[0].Fetch(context.Background())
	assert.NoErr(t, err)
	assert.Eq(t, strings.Join(ids, ","), "er/v/m")
	assert.Eq(t, auth, "")
}

// A preset that needs a key is not asked without its own: the request could
// only fail.
func TestModelSources_SkipsKeylessPresetAndAnthropic(t *testing.T) {
	b := modelsBackend(t, settings.ProviderCustom, "http://er/v1", false)
	t.Setenv("GROQ_API_KEY", "")
	b.e.layers.Global.Providers["groq"] = settings.ProviderEntry{API: settings.APIOpenAICompletions}
	b.e.layers.Global.Providers["kimi"] = settings.ProviderEntry{BaseURL: "http://k", API: settings.APIAnthropicMessages}
	assert.Eq(t, strings.Join(sourceNames(b), ","), "er")
}

func TestChatBackend_CheckModel(t *testing.T) {
	b := modelsBackend(t, settings.ProviderCustom, "http://er/v1", false)
	assert.NoErr(t, b.CheckModel("er/x"))
	err := b.CheckModel("openrouter/x")
	if err == nil {
		t.Fatal("want an error without an OpenRouter key")
	}
	assert.Contains(t, err.Error(), "no API key for openrouter")
	if b.CheckModel("x") == nil {
		t.Fatal("want an error for custom without a base_url")
	}
}

// A conversation goes back to the provider it was held on, also when the
// default provider serves a model of the same id: its history must not move
// to another vendor.
func TestChatBackend_ResumeStaysOnRecordedProvider(t *testing.T) {
	for _, defModel := range []string{"other", "z/m"} {
		t.Run(defModel, func(t *testing.T) {
			b := modelsBackend(t, "er", "http://er/v1", true)
			b.e.cfg.Model, b.e.cfg.BaseURL = defModel, "http://er/v1"
			saved, err := b.NewSession("openrouter/z/m", core.NewQuietUI(), core.AllowAll{})
			assert.NoErr(t, err)
			assert.NoErr(t, saved.Close("ok", 0))
			live, notices, err := b.Resume(saved.Path, core.NewQuietUI(), core.AllowAll{})
			assert.NoErr(t, err)
			assert.NoErr(t, live.Close("ok", 0))
			assert.Eq(t, live.Provider, settings.ProviderOpenRouter)
			assert.Eq(t, live.Model, "openrouter/z/m")
			assert.NotContains(t, strings.Join(notices, "\n"), "another provider")
			var resumed map[string]any
			for _, ev := range testutil.ReadEvents(t, saved.Path) {
				if ev["type"] == core.EvSessionResumed {
					resumed = ev
				}
			}
			assert.Eq(t, resumed["base_url"].(string), "https://openrouter.ai/api/v1")
			assert.Eq(t, resumed["model"].(string), "z/m")
		})
	}
}
