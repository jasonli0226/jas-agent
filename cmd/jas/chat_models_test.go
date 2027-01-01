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
	"github.com/jasonli0226/jas-agent/tui"
)

// modelsBackend is a chat on defaultProvider with a named provider "er" at
// erURL and, with openRouterKey, a stored OpenRouter key.
func modelsBackend(t *testing.T, defaultProvider, erURL string, openRouterKey bool) *chatBackend {
	t.Helper()
	t.Setenv("OPENROUTER_API_KEY", "")
	t.Setenv(settings.EnvAPIKey, "")
	e := testEnv(t)
	e.setFile(settings.ScopeGlobal, settings.File{
		Values:    map[string]string{"provider": defaultProvider, "model": "er/a"},
		Providers: map[string]settings.ProviderEntry{"er": {BaseURL: erURL}},
	})
	if openRouterKey {
		e.auth = map[string]settings.AuthEntry{settings.ProviderOpenRouter: {Key: "or-key"}}
	}
	b := &chatBackend{e: e}
	assert.NoErr(t, b.reconfigure())
	return b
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
	if b.CheckModel("custom/x") == nil {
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
			b.e.layers.Global.Values["model"] = defModel
			assert.NoErr(t, b.reconfigure())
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

// configuredBackend is a chat whose settings come from a global config file,
// resolved the way jas resolves them at start.
func configuredBackend(t *testing.T, raw map[string]string, entries map[string]settings.ProviderEntry) *chatBackend {
	t.Helper()
	for _, k := range []string{"OPENROUTER_API_KEY", "GROQ_API_KEY", "DEEPSEEK_API_KEY"} {
		t.Setenv(k, "k")
	}
	t.Setenv(settings.EnvAPIKey, "")
	b := &chatBackend{e: testEnv(t)}
	f := settings.File{Providers: entries}
	for k, v := range raw {
		var err error
		f, err = f.Set(k, v)
		assert.NoErr(t, err)
	}
	b.e.setFile(settings.ScopeGlobal, f)
	assert.NoErr(t, b.reconfigure())
	return b
}

func savedSession(t *testing.T, b *chatBackend, model string) *tui.Live {
	t.Helper()
	live, err := b.NewSession(model, core.NewQuietUI(), core.AllowAll{})
	assert.NoErr(t, err)
	assert.NoErr(t, live.Close("ok", 0))
	return live
}

func assertResumesOn(t *testing.T, b *chatBackend, path, provider, baseURL, wireModel string) {
	t.Helper()
	live, _, err := b.Resume(path, core.NewQuietUI(), core.AllowAll{})
	assert.NoErr(t, err)
	assert.NoErr(t, live.Close("ok", 0))
	var resumed map[string]any
	for _, ev := range testutil.ReadEvents(t, path) {
		if ev["type"] == core.EvSessionResumed {
			resumed = ev
		}
	}
	assert.Eq(t, resumed["provider"].(string), provider)
	assert.Eq(t, resumed["base_url"].(string), baseURL)
	assert.Eq(t, resumed["model"].(string), wireModel)
	assert.Eq(t, b.ProviderOf(live.Model), provider) // what the next /new opens on
	assert.Eq(t, b.BareModel(live.Model), wireModel)
}

// Saving a default on another provider changes only the default: the chat's
// provider stays listed, addressable and resumable, also after a restart and
// when both providers serve the same model id.
func TestChatBackend_SavedDefaultKeepsOriginalProvider(t *testing.T) {
	for _, tc := range []struct {
		name, provider, baseURL, model, wantURL string
	}{
		{"custom", "custom", "http://local/v1", "m", "http://local/v1"},
		{"preset", "groq", "", "openai/gpt-oss-120b", "https://api.groq.com/openai/v1"},
		{"proxy", "openrouter", "http://proxy/v1", "z/m", "http://proxy/v1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := map[string]string{"provider": tc.provider, "model": tc.model}
			if tc.baseURL != "" {
				raw["base_url"] = tc.baseURL
			}
			b := configuredBackend(t, raw, map[string]settings.ProviderEntry{"er": {BaseURL: "http://er/v1"}})
			saved := savedSession(t, b, tc.model)
			assert.NoErr(t, b.SetDefaultModel("er/"+tc.model))
			assert.Eq(t, b.ProviderOf("er/"+tc.model), "er")
			assert.Eq(t, slices.Contains(sourceNames(b), tc.provider), true)
			if tc.provider != settings.ProviderCustom {
				assert.Eq(t, b.ProviderOf(tc.provider+"/other"), tc.provider)
			}
			assertResumesOn(t, b, saved.Path, tc.provider, tc.wantURL, tc.model)
			assert.NoErr(t, b.reconfigure()) // what a restart resolves
			assertResumesOn(t, b, saved.Path, tc.provider, tc.wantURL, tc.model)
			assert.Eq(t, b.ProviderOf(b.startModel()), "er")
			assert.Eq(t, b.BareModel(b.startModel()), tc.model)
		})
	}
}

// A provider named like an OpenRouter vendor must not capture OpenRouter ids
// that lost their prefix.
func TestChatBackend_VendorNamedProviderDoesNotCaptureOpenRouter(t *testing.T) {
	b := configuredBackend(t, map[string]string{"provider": "openrouter", "model": "openrouter/deepseek/chat"},
		map[string]settings.ProviderEntry{"deepseek": {BaseURL: "http://ds/v1"}})
	const orURL = "https://openrouter.ai/api/v1"
	assert.Eq(t, b.startModel(), "openrouter/deepseek/chat")
	assert.Eq(t, slices.Contains(b.Models(), "openrouter/deepseek/chat"), true)
	assert.Eq(t, slices.Contains(b.Models(), "deepseek/chat"), false)
	saved := savedSession(t, b, b.startModel())
	assertResumesOn(t, b, saved.Path, "openrouter", orURL, "deepseek/chat")
}

// History never falls back to another vendor: without its provider a
// session does not resume.
func TestChatBackend_ResumeRefusesUnconfiguredProvider(t *testing.T) {
	entries := map[string]settings.ProviderEntry{"er": {BaseURL: "http://er/v1"}, "old": {BaseURL: "http://old/v1"}}
	b := configuredBackend(t, map[string]string{"provider": "er", "model": "m"}, entries)
	saved := savedSession(t, b, "old/m")
	b = configuredBackend(t, map[string]string{"provider": "er", "model": "m"}, map[string]settings.ProviderEntry{"er": {BaseURL: "http://er/v1"}})
	_, _, err := b.Resume(saved.Path, core.NewQuietUI(), core.AllowAll{})
	if err == nil {
		t.Fatal("resumed on another provider")
	}
	assert.Contains(t, err.Error(), "old (http://old/v1)")
	// The same endpoint under a new name is the same vendor.
	b = configuredBackend(t, map[string]string{"provider": "er", "model": "m"}, map[string]settings.ProviderEntry{"er": {BaseURL: "http://er/v1"}, "renamed": {BaseURL: "http://old/v1/"}})
	assertResumesOn(t, b, saved.Path, "renamed", "http://old/v1/", "m")
}

// With only named providers set up, a bare id goes to the default model's
// provider, not to custom, which has no URL.
func TestChatBackend_BareModelWithoutFlatProvider(t *testing.T) {
	b := configuredBackend(t, map[string]string{"model": "openrouter/z-ai/glm-5.3"}, nil)
	assert.Eq(t, b.ProviderOf("z-ai/glm-5.2"), "openrouter")
	assert.Eq(t, b.startModel(), "z-ai/glm-5.3")
}
