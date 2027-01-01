package main

import (
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
	"github.com/jasonli0226/jas-agent/settings"
	"github.com/jasonli0226/jas-agent/tui"
)

const typedKey = "typed-key-0123456789"

// providersBackend is modelsBackend with no preset key in the environment and
// its auth entries on disk, as SaveProvider reads them.
func providersBackend(t *testing.T, defaultProvider string, auth map[string]settings.AuthEntry) *chatBackend {
	t.Helper()
	for _, n := range settings.PresetNames() {
		if p, _ := settings.LookupPreset(n); p.KeyEnv != "" {
			t.Setenv(p.KeyEnv, "")
		}
	}
	t.Setenv(settings.EnvNoPlaintext, "")
	b := modelsBackend(t, defaultProvider, "https://er.example/v1", false)
	if auth != nil {
		assert.NoErr(t, settings.SaveAuth(authPath(b), auth))
		b.e.auth = auth
	}
	return b
}

func authPath(b *chatBackend) string { return filepath.Join(b.e.home, authFile) }

func readAuth(t *testing.T, b *chatBackend) string {
	t.Helper()
	raw, err := os.ReadFile(authPath(b))
	if os.IsNotExist(err) {
		return ""
	}
	assert.NoErr(t, err)
	return string(raw)
}

func providerLine(t *testing.T, b *chatBackend, name string) tui.ProviderLine {
	t.Helper()
	lines := b.Providers()
	i := slices.IndexFunc(lines, func(l tui.ProviderLine) bool { return l.Name == name })
	if i < 0 {
		t.Fatalf("no %s in %v", name, lines)
	}
	return lines[i]
}

func TestProviders_KeyStates(t *testing.T) {
	b := providersBackend(t, settings.ProviderOpenRouter, map[string]settings.AuthEntry{
		"er": {Key: "k"}, "groq": {Env: "MY_GROQ"}, "xai": {Env: "MY_UNSET"},
	})
	t.Setenv("MY_GROQ", "g")
	t.Setenv("MY_UNSET", "")
	t.Setenv("DEEPSEEK_API_KEY", "d")
	t.Setenv(settings.EnvAPIKey, "someone-elses")
	type row struct {
		state           string
		ask, keep, need bool
	}
	for name, want := range map[string]row{
		"er":         {"key stored", true, true, false},
		"groq":       {"$MY_GROQ", true, true, true},
		"xai":        {"$MY_UNSET not set", true, true, true},
		"deepseek":   {"$DEEPSEEK_API_KEY", true, true, true},
		"ollama":     {"no key needed", false, true, false},
		"openrouter": {"no key", true, false, true},
	} {
		l := providerLine(t, b, name)
		assert.Eq(t, row{l.KeyState, l.AskKey, l.KeepKey, l.NeedKey}, want)
	}
	for _, l := range b.Providers() {
		assert.Eq(t, l.Name == settings.ProviderCustom, false) // it has no URL here
	}
	l, err := b.NewProviderLine("er2", "https://er2.example/v1")
	assert.NoErr(t, err)
	assert.Eq(t, l, tui.ProviderLine{Name: "er2", URL: "https://er2.example/v1", KeyState: "no key", AskKey: true, KeepKey: true, SharedKey: true})
}

func TestProviders_DefaultShowsItsEffectiveURL(t *testing.T) {
	b := providersBackend(t, "openai", nil)
	f := b.e.files.File(settings.ScopeGlobal)
	f, err := f.Set("base_url", "https://proxy.example/v1")
	assert.NoErr(t, err)
	b.e.setFile(settings.ScopeGlobal, f)
	assert.NoErr(t, b.reconfigure())
	assert.Eq(t, providerLine(t, b, "openai").URL, "https://proxy.example/v1")
}

func TestNewProviderLine_Refuses(t *testing.T) {
	b := providersBackend(t, settings.ProviderOpenRouter, nil)
	for _, c := range [][2]string{{"deepseek", ""}, {"er", ""}, {"er2", "http://api.example.com/v1"}} {
		if _, err := b.NewProviderLine(c[0], c[1]); err == nil {
			t.Errorf("NewProviderLine(%q, %q) accepted it", c[0], c[1])
		}
	}
}

func TestSaveProvider_Custom(t *testing.T) {
	b := providersBackend(t, settings.ProviderOpenRouter, nil)
	assert.NoErr(t, b.SaveProvider(tui.ProviderSetup{Name: "er2", URL: "https://er2.example/v1", Key: typedKey}))
	stored, err := settings.LoadFile(settings.GlobalConfigPath(b.e.home))
	assert.NoErr(t, err)
	assert.Eq(t, stored.Providers["er2"].BaseURL, "https://er2.example/v1")
	assert.Contains(t, readAuth(t, b), typedKey)
	if runtime.GOOS != "windows" {
		info, err := os.Stat(authPath(b))
		assert.NoErr(t, err)
		assert.Eq(t, info.Mode().Perm(), os.FileMode(0o600))
	}
	assert.NoErr(t, b.CheckModel("er2/x"))
	assert.Eq(t, providerLine(t, b, "er2").KeyState, "key stored")
}

func TestSaveProvider_EmptyKeyKeepsStored(t *testing.T) {
	t.Setenv("MY_ER", "v")
	for _, entry := range []settings.AuthEntry{{Key: "old"}, {Env: "MY_ER"}} {
		b := providersBackend(t, settings.ProviderOpenRouter, map[string]settings.AuthEntry{"er": entry, "deepseek": entry})
		before := readAuth(t, b)
		assert.NoErr(t, b.SaveProvider(tui.ProviderSetup{Name: "er"}))
		assert.NoErr(t, b.SaveProvider(tui.ProviderSetup{Name: "deepseek"}))
		assert.Eq(t, readAuth(t, b), before)
	}
}

func TestSaveProvider_TypedKeyReplacesReference(t *testing.T) {
	t.Setenv("MY_ER", "v")
	b := providersBackend(t, settings.ProviderOpenRouter, map[string]settings.AuthEntry{"er": {Env: "MY_ER"}})
	assert.NoErr(t, b.SaveProvider(tui.ProviderSetup{Name: "er", Key: typedKey}))
	assert.Eq(t, b.e.auth["er"], settings.AuthEntry{Key: typedKey})
}

func TestSaveProvider_PresetFromEnvStoresNoKey(t *testing.T) {
	b := providersBackend(t, settings.ProviderOpenRouter, nil)
	t.Setenv("DEEPSEEK_API_KEY", "from-env")
	assert.NoErr(t, b.SaveProvider(tui.ProviderSetup{Name: "deepseek"}))
	assert.Eq(t, b.e.layers.Merged().Providers["deepseek"].BaseURL, "https://api.deepseek.com")
	assert.Eq(t, readAuth(t, b), "")
	assert.Eq(t, b.ProviderOf("deepseek/x"), "deepseek")
}

func TestSaveProvider_EnvReference(t *testing.T) {
	b := providersBackend(t, settings.ProviderOpenRouter, nil)
	t.Setenv("MY_ER", "")
	if b.SaveProvider(tui.ProviderSetup{Name: "er", Key: "$MY_ER"}) == nil {
		t.Fatal("an unset variable was accepted")
	}
	assert.Eq(t, readAuth(t, b), "")
	t.Setenv("MY_ER", "value-of-my-er")
	assert.NoErr(t, b.SaveProvider(tui.ProviderSetup{Name: "er", Key: "$MY_ER"}))
	assert.Eq(t, b.e.auth["er"], settings.AuthEntry{Env: "MY_ER"})
	assert.Eq(t, b.e.red.Redact("value-of-my-er"), "[REDACTED:exact]")
}

func TestSaveProvider_RefusesMalformedKey(t *testing.T) {
	b := providersBackend(t, settings.ProviderOpenRouter, nil)
	for _, k := range []string{"two words", "a\nb", "a\x1bb", "$not a name", "$"} {
		err := b.SaveProvider(tui.ProviderSetup{Name: "er", Key: k})
		if err == nil || strings.Contains(err.Error(), k) && k != "$" {
			t.Errorf("SaveProvider with key %q: %v", k, err)
		}
	}
	assert.Eq(t, readAuth(t, b), "")
}

func TestSaveProvider_KeyRedacted(t *testing.T) {
	b := providersBackend(t, settings.ProviderOpenRouter, nil)
	assert.NoErr(t, b.SaveProvider(tui.ProviderSetup{Name: "er", Key: typedKey}))
	assert.NoErr(t, b.SaveProvider(tui.ProviderSetup{Name: "er", Key: "second-key-987654"}))
	assert.Eq(t, b.e.red.Redact(typedKey+" second-key-987654"), "[REDACTED:exact] [REDACTED:exact]")
}

// deepseek is an OpenRouter vendor too: adding it must not move a default
// that runs on OpenRouter.
func TestSaveProvider_KeepsDefaultModelProvider(t *testing.T) {
	b := providersBackend(t, settings.ProviderOpenRouter, map[string]settings.AuthEntry{"openrouter": {Key: "or"}})
	assert.NoErr(t, b.SetDefaultModel("deepseek/deepseek-chat"))
	assert.NoErr(t, b.SaveProvider(tui.ProviderSetup{Name: "deepseek", Key: typedKey}))
	assert.Eq(t, b.e.cfg.Provider, settings.ProviderOpenRouter)
	assert.Eq(t, b.e.cfg.Model, "deepseek/deepseek-chat")
	assert.Eq(t, b.ProviderOf(b.startModel()), settings.ProviderOpenRouter)
}

func TestSaveProvider_ConfigFailureRestoresKey(t *testing.T) {
	for name, auth := range map[string]map[string]settings.AuthEntry{
		"none": nil, "stored": {"er2": {Key: "old"}},
	} {
		t.Run(name, func(t *testing.T) {
			b := providersBackend(t, settings.ProviderOpenRouter, auth)
			path := settings.GlobalConfigPath(b.e.home)
			_ = os.Remove(path)
			assert.NoErr(t, os.MkdirAll(filepath.Join(path, "in-the-way"), 0o700))
			err := b.SaveProvider(tui.ProviderSetup{Name: "er2", URL: "https://er2.example/v1", Key: typedKey})
			if err == nil || strings.Contains(err.Error(), typedKey) {
				t.Fatalf("err = %v", err)
			}
			stored, err := settings.LoadAuth(authPath(b))
			assert.NoErr(t, err)
			assert.Eq(t, maps.Equal(stored, auth), true)
			assert.Eq(t, maps.Equal(b.e.auth, auth), true)
		})
	}
}

func TestSaveProvider_PlaintextRefused(t *testing.T) {
	b := providersBackend(t, settings.ProviderOpenRouter, nil)
	t.Setenv(settings.EnvNoPlaintext, "1")
	if b.SaveProvider(tui.ProviderSetup{Name: "deepseek", Key: typedKey}) == nil {
		t.Fatal("a literal key was stored")
	}
	assert.Eq(t, readAuth(t, b), "")
	assert.Eq(t, b.ProviderOf("deepseek/x"), settings.ProviderOpenRouter)
}

// Subagent snapshots keep the map they were given.
func TestSaveProvider_SnapshotAuthUnchanged(t *testing.T) {
	b := providersBackend(t, settings.ProviderOpenRouter, map[string]settings.AuthEntry{"er": {Key: "old"}})
	snap := b.e.auth
	assert.NoErr(t, b.SaveProvider(tui.ProviderSetup{Name: "er", Key: typedKey}))
	assert.Eq(t, snap["er"].Key, "old")
}

func TestProviderWarning(t *testing.T) {
	b := providersBackend(t, settings.ProviderOpenRouter, nil)
	assert.Contains(t, b.ProviderWarning("deepseek"), "not OpenRouter")
	assert.Eq(t, b.ProviderWarning("er"), "")
	assert.NoErr(t, b.SaveProvider(tui.ProviderSetup{Name: "deepseek", Key: typedKey}))
	assert.Eq(t, b.ProviderWarning("deepseek"), "")
	assert.Eq(t, providersBackend(t, "er", nil).ProviderWarning("deepseek"), "")
}

// setGlobal stores keys in the backend's global config.
func setGlobal(t *testing.T, b *chatBackend, kv map[string]string) {
	t.Helper()
	f := b.e.files.File(settings.ScopeGlobal)
	var err error
	for k, v := range kv {
		f, err = f.Set(k, v)
		assert.NoErr(t, err)
	}
	b.e.setFile(settings.ScopeGlobal, f)
	assert.NoErr(t, f.Save(settings.GlobalConfigPath(b.e.home)))
	assert.NoErr(t, b.reconfigure())
}

// The write can succeed and the settings still not build; the entry must not
// stay behind, or the next start fails on it.
func TestSaveProvider_RebuildFailureRestoresBoth(t *testing.T) {
	b := providersBackend(t, settings.ProviderOpenRouter, nil)
	setGlobal(t, b, map[string]string{"model": "deepseek/x"})
	before, err := os.ReadFile(settings.GlobalConfigPath(b.e.home))
	assert.NoErr(t, err)
	t.Setenv("JAS_APPROVE", "bogus") // any setting that stops Build
	err = b.SaveProvider(tui.ProviderSetup{Name: "deepseek", Key: typedKey})
	if err == nil || strings.Contains(err.Error(), typedKey) {
		t.Fatalf("err = %v", err)
	}
	after, err := os.ReadFile(settings.GlobalConfigPath(b.e.home))
	assert.NoErr(t, err)
	assert.Eq(t, string(after), string(before))
	stored, err := settings.LoadAuth(authPath(b))
	assert.NoErr(t, err)
	assert.Eq(t, len(stored), 0)
	assert.Eq(t, b.ProviderOf("deepseek/x"), settings.ProviderOpenRouter)
}

// The global file is read by every session, so its models stay on its own
// default provider, whatever this session runs on.
func TestSaveProvider_PinsGlobalModels(t *testing.T) {
	b := providersBackend(t, settings.ProviderOpenRouter, map[string]settings.AuthEntry{"openrouter": {Key: "or"}})
	setGlobal(t, b, map[string]string{
		"model": "deepseek/x", "guard_model": "deepseek/g", "guard_fallback_model": "deepseek/f",
	})
	t.Setenv("JAS_PROVIDER", "groq")
	t.Setenv("GROQ_API_KEY", "g")
	assert.NoErr(t, b.SaveProvider(tui.ProviderSetup{Name: "deepseek", Key: typedKey}))
	got := b.e.files.File(settings.ScopeGlobal).Values
	assert.Eq(t, got["model"], "openrouter/deepseek/x")
	assert.Eq(t, got["guard_model"], "openrouter/deepseek/g")
	assert.Eq(t, got["guard_fallback_model"], "openrouter/deepseek/f")
}

// A model set outside the global file cannot be pinned there, so the owner is
// told before saving.
func TestProviderWarning_ModelFromAnotherLayer(t *testing.T) {
	b := providersBackend(t, "er", nil)
	t.Setenv("JAS_MODEL", "deepseek/x")
	w := b.ProviderWarning("deepseek")
	assert.Contains(t, w, "model deepseek/x")
	assert.Contains(t, w, "JAS_MODEL")
}

func TestProviderWarning_GlobalDefaultIsOpenRouter(t *testing.T) {
	b := providersBackend(t, settings.ProviderOpenRouter, nil)
	t.Setenv("JAS_PROVIDER", "er")
	assert.Contains(t, b.ProviderWarning("deepseek"), "not OpenRouter")
}

func TestProviders_SharedKey(t *testing.T) {
	b := providersBackend(t, settings.ProviderOpenRouter, map[string]settings.AuthEntry{"er": {Key: "k"}})
	l, err := b.NewProviderLine("er2", "https://er2.example/v1")
	assert.NoErr(t, err)
	assert.Eq(t, l.SharedKey, false)
	t.Setenv(settings.EnvAPIKey, "someone-elses")
	l, err = b.NewProviderLine("er2", "https://er2.example/v1")
	assert.NoErr(t, err)
	assert.Eq(t, l.SharedKey, true)
	assert.Eq(t, providerLine(t, b, "er").SharedKey, false)
	assert.Eq(t, providerLine(t, b, "groq").SharedKey, false) // needs its own key anyway
}
