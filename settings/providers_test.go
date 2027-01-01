package settings

import (
	"slices"
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
)

func noEnv(string) string { return "" }

func build(t *testing.T, flags map[string]string, g File) (Run, error) {
	t.Helper()
	return Resolve(flags, noEnv, Layers{Global: g}).Build()
}

func TestResolveModel_PresetNotOptedIn(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "sk-ant-x")
	r, err := build(t, map[string]string{"provider": "openrouter", "model": "anthropic/claude-sonnet-5"}, File{})
	if err != nil {
		t.Fatal(err)
	}
	if r.Provider != "openrouter" || r.Model != "anthropic/claude-sonnet-5" {
		t.Fatalf("got %s %s, want openrouter anthropic/claude-sonnet-5", r.Provider, r.Model)
	}
}

func TestResolveModel_DefaultPresetOptsIn(t *testing.T) {
	for _, ref := range []string{"openai/gpt-5", "gpt-5"} {
		r, err := build(t, map[string]string{"provider": "openai", "model": ref}, File{})
		if err != nil {
			t.Fatal(err)
		}
		if r.Provider != "openai" || r.Model != "gpt-5" || r.BaseURL != "https://api.openai.com/v1" {
			t.Fatalf("%s: got %s %s %s", ref, r.Provider, r.Model, r.BaseURL)
		}
	}
}

func TestResolveModel_EntryOptsIn(t *testing.T) {
	g := File{Providers: map[string]ProviderEntry{"deepseek": {API: APIOpenAICompletions}}}
	r, err := build(t, map[string]string{"provider": "openrouter", "model": "deepseek/deepseek-chat"}, g)
	if err != nil {
		t.Fatal(err)
	}
	if r.Provider != "deepseek" || r.Model != "deepseek-chat" || r.BaseURL != "https://api.deepseek.com" {
		t.Fatalf("got %s %s %s", r.Provider, r.Model, r.BaseURL)
	}
}

func TestProviderNames_IncludesDefaultPreset(t *testing.T) {
	got := File{}.ProviderNames("groq")
	for _, n := range []string{"groq", "openrouter", "ollama", "custom"} {
		if !slices.Contains(got, n) {
			t.Errorf("%v missing %s", got, n)
		}
	}
	if slices.Contains(got, "openai") {
		t.Errorf("%v lists openai, which is not opted in", got)
	}
}

func TestProviderKey_AcceptsAnyValidName(t *testing.T) {
	for _, v := range []string{"openai", "my-vllm"} {
		if _, err := (File{}).Set("provider", v); err != nil {
			t.Errorf("provider %s: %v", v, err)
		}
	}
	if _, err := (File{}).Set("provider", "a/b"); err == nil {
		t.Error("provider a/b should fail")
	}
}

func TestBuild_UnknownProvider(t *testing.T) {
	_, err := build(t, map[string]string{"provider": "nosuch", "model": "m"}, File{})
	if err == nil {
		t.Fatal("want an error")
	}
	for _, s := range []string{"nosuch", "openrouter", "deepseek", "providers.nosuch.base_url"} {
		if !strings.Contains(err.Error(), s) {
			t.Errorf("error %q missing %q", err, s)
		}
	}
}

func TestBuild_SetsAPI(t *testing.T) {
	r, err := build(t, map[string]string{"provider": "anthropic", "model": "claude-opus-5-5"}, File{})
	if err != nil {
		t.Fatal(err)
	}
	if r.API != APIAnthropicMessages {
		t.Errorf("anthropic api = %q", r.API)
	}
	r, _ = build(t, map[string]string{"provider": "openrouter", "model": "m"}, File{})
	if r.API != APIOpenAICompletions {
		t.Errorf("openrouter api = %q", r.API)
	}
}

func TestBuild_WarnsFlatBaseURLOverPreset(t *testing.T) {
	r, err := build(t, map[string]string{"provider": "openai", "model": "gpt-5", "base_url": "http://old-proxy:8000/v1"}, File{})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Warnings) != 1 || !strings.Contains(r.Warnings[0], "http://old-proxy:8000/v1") || !strings.Contains(r.Warnings[0], "openai") {
		t.Fatalf("warnings = %q", r.Warnings)
	}
	r, _ = build(t, map[string]string{"provider": "custom", "model": "m", "base_url": "http://local/v1"}, File{})
	if len(r.Warnings) != 0 {
		t.Fatalf("custom + base_url is the normal setup, got %q", r.Warnings)
	}
}

func TestValidEndpointURL(t *testing.T) {
	for _, u := range []string{
		"https://api.eastrouter.com/v1", "http://localhost:8000/v1", "http://127.0.0.1:1234/v1",
		"http://[::1]:80/v1", "http://192.168.1.5/v1", "http://10.0.0.2/v1",
	} {
		assert.NoErr(t, ValidEndpointURL(u))
	}
	for _, u := range []string{
		"http://api.example.com/v1", "http://8.8.8.8/v1", "http://localhost.evil.com/v1", "http://gpu-box/v1",
		"ftp://localhost/v1", "https://u:p@host/v1", "", "host/v1",
	} {
		if ValidEndpointURL(u) == nil {
			t.Errorf("ValidEndpointURL(%q) accepted it", u)
		}
	}
}

func TestValidNewProvider(t *testing.T) {
	f := File{Providers: map[string]ProviderEntry{"er": {BaseURL: "https://er/v1"}}}
	assert.NoErr(t, f.ValidNewProvider("er2"))
	for _, n := range []string{"deepseek", "openrouter", "custom", "default", "er", "a/b", "a.b", "A b", "-a", ""} {
		if f.ValidNewProvider(n) == nil {
			t.Errorf("ValidNewProvider(%q) accepted it", n)
		}
	}
}
