package settings

import (
	"strings"
	"testing"
)

func TestPresets_Table(t *testing.T) {
	p, ok := LookupPreset("deepseek")
	want := Preset{BaseURL: "https://api.deepseek.com", API: APIOpenAICompletions, KeyEnv: "DEEPSEEK_API_KEY", KeyRequired: true}
	if !ok || p != want {
		t.Fatalf("deepseek = %+v, %v; want %+v", p, ok, want)
	}
	if p, _ := LookupPreset("minimax"); p.API != APIAnthropicMessages {
		t.Errorf("minimax api = %q", p.API)
	}
	if p, _ := LookupPreset("huggingface"); p.KeyEnv != "HF_TOKEN" {
		t.Errorf("huggingface key env = %q", p.KeyEnv)
	}
	if p, _ := LookupPreset("openrouter"); !p.Legacy || !p.KeyRequired || p.KeyEnv != "OPENROUTER_API_KEY" {
		t.Errorf("openrouter = %+v", p)
	}
	if p, _ := LookupPreset("ollama"); !p.Legacy || p.KeyRequired {
		t.Errorf("ollama = %+v", p)
	}
	if p, _ := LookupPreset("custom"); !p.Legacy || p.KeyRequired || p.BaseURL != "" {
		t.Errorf("custom = %+v", p)
	}
	if n := len(PresetNames()); n != 18 {
		t.Errorf("%d presets, want 18", n)
	}
	if _, ok := LookupPreset("nope"); ok {
		t.Error("nope is not a preset")
	}
}

func TestFile_SetProviderAPI(t *testing.T) {
	f, err := File{}.Set("providers.kimi.base_url", "https://api.kimi.com/coding")
	if err != nil {
		t.Fatal(err)
	}
	f, err = f.Set("providers.kimi.api", "anthropic-messages")
	if err != nil {
		t.Fatal(err)
	}
	if got := f.Providers["kimi"]; got != (ProviderEntry{BaseURL: "https://api.kimi.com/coding", API: "anthropic-messages"}) {
		t.Fatalf("entry = %+v", got)
	}
	if _, err := f.Set("providers.kimi.api", "grpc"); err == nil || !strings.Contains(err.Error(), APIOpenAICompletions) || !strings.Contains(err.Error(), APIAnthropicMessages) {
		t.Fatalf("bad api err = %v", err)
	}
	if v, ok, _ := f.Stored("providers.kimi.api"); !ok || v != "anthropic-messages" {
		t.Fatalf("Stored api = %q, %v", v, ok)
	}
	f, _ = f.Unset("providers.kimi.api")
	if got := f.Providers["kimi"]; got != (ProviderEntry{BaseURL: "https://api.kimi.com/coding"}) {
		t.Fatalf("after unset api: %+v", got)
	}
	f, _ = f.Unset("providers.kimi.base_url")
	if _, ok := f.Providers["kimi"]; ok {
		t.Fatal("entry with no fields left should be deleted")
	}
}

func TestFile_ProviderAPI(t *testing.T) {
	f := File{Providers: map[string]ProviderEntry{"kimi": {API: APIAnthropicMessages}, "openai": {API: APIAnthropicMessages}}}
	for name, want := range map[string]string{
		"kimi": APIAnthropicMessages, "openai": APIAnthropicMessages,
		"anthropic": APIAnthropicMessages, "my-vllm": APIOpenAICompletions, "deepseek": APIOpenAICompletions,
	} {
		if got := f.ProviderAPI(name); got != want {
			t.Errorf("ProviderAPI(%s) = %q, want %q", name, got, want)
		}
	}
}

func TestUserOnly_ProviderAPI(t *testing.T) {
	if !UserOnly("providers.x.api") {
		t.Fatal("providers.x.api must be user-only")
	}
}

func TestResolve_ProviderAPIOnlyEntry(t *testing.T) {
	g := File{Providers: map[string]ProviderEntry{"kimi": {API: APIAnthropicMessages}}}
	pf := Resolve(nil, func(string) string { return "" }, Layers{Global: g}).providersFile()
	if got, ok := pf.Providers["kimi"]; !ok || got.API != APIAnthropicMessages {
		t.Fatalf("providersFile kimi = %+v, %v", got, ok)
	}
}
