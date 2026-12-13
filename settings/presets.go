package settings

import (
	"fmt"
	"maps"
	"slices"
)

// Wire protocols a provider can speak.
const (
	APIOpenAICompletions = "openai-completions"
	APIAnthropicMessages = "anthropic-messages"
)

// Preset is a built-in provider: where it lives, how it is spoken to, and
// the vendor's usual key variable. No model list: jas is not a catalog.
type Preset struct {
	BaseURL, API, KeyEnv string
	KeyRequired          bool
	// Legacy presets are always addressable as <name>/model; newer ones
	// only once opted in (see File.Addressable), because their names are
	// also OpenRouter vendor segments.
	Legacy bool
}

// presets follows pi-agent's provider table (names and key variables).
var presets = map[string]Preset{
	ProviderOpenRouter: {BaseURL: "https://openrouter.ai/api/v1", API: APIOpenAICompletions, KeyEnv: "OPENROUTER_API_KEY", KeyRequired: true, Legacy: true},
	ProviderOllama:     {BaseURL: "http://localhost:11434/v1", API: APIOpenAICompletions, Legacy: true},
	ProviderCustom:     {API: APIOpenAICompletions, Legacy: true},
	"openai":           {BaseURL: "https://api.openai.com/v1", API: APIOpenAICompletions, KeyEnv: "OPENAI_API_KEY", KeyRequired: true},
	"anthropic":        {BaseURL: "https://api.anthropic.com", API: APIAnthropicMessages, KeyEnv: "ANTHROPIC_API_KEY", KeyRequired: true},
	"deepseek":         {BaseURL: "https://api.deepseek.com", API: APIOpenAICompletions, KeyEnv: "DEEPSEEK_API_KEY", KeyRequired: true},
	"groq":             {BaseURL: "https://api.groq.com/openai/v1", API: APIOpenAICompletions, KeyEnv: "GROQ_API_KEY", KeyRequired: true},
	"cerebras":         {BaseURL: "https://api.cerebras.ai/v1", API: APIOpenAICompletions, KeyEnv: "CEREBRAS_API_KEY", KeyRequired: true},
	"together":         {BaseURL: "https://api.together.ai/v1", API: APIOpenAICompletions, KeyEnv: "TOGETHER_API_KEY", KeyRequired: true},
	"fireworks":        {BaseURL: "https://api.fireworks.ai/inference/v1", API: APIOpenAICompletions, KeyEnv: "FIREWORKS_API_KEY", KeyRequired: true},
	"xai":              {BaseURL: "https://api.x.ai/v1", API: APIOpenAICompletions, KeyEnv: "XAI_API_KEY", KeyRequired: true},
	"mistral":          {BaseURL: "https://api.mistral.ai/v1", API: APIOpenAICompletions, KeyEnv: "MISTRAL_API_KEY", KeyRequired: true},
	"moonshotai":       {BaseURL: "https://api.moonshot.ai/v1", API: APIOpenAICompletions, KeyEnv: "MOONSHOT_API_KEY", KeyRequired: true},
	"kimi-coding":      {BaseURL: "https://api.kimi.com/coding/v1", API: APIOpenAICompletions, KeyEnv: "KIMI_API_KEY", KeyRequired: true},
	"zai":              {BaseURL: "https://api.z.ai/api/coding/paas/v4", API: APIOpenAICompletions, KeyEnv: "ZAI_API_KEY", KeyRequired: true},
	"nvidia":           {BaseURL: "https://integrate.api.nvidia.com/v1", API: APIOpenAICompletions, KeyEnv: "NVIDIA_API_KEY", KeyRequired: true},
	"huggingface":      {BaseURL: "https://router.huggingface.co/v1", API: APIOpenAICompletions, KeyEnv: "HF_TOKEN", KeyRequired: true},
	"minimax":          {BaseURL: "https://api.minimax.io/anthropic", API: APIAnthropicMessages, KeyEnv: "MINIMAX_API_KEY", KeyRequired: true},
}

// LookupPreset returns the built-in provider called name.
func LookupPreset(name string) (Preset, bool) {
	p, ok := presets[name]
	return p, ok
}

// PresetNames lists the built-in provider names, sorted.
func PresetNames() []string { return slices.Sorted(maps.Keys(presets)) }

// ValidAPI checks a providers.<name>.api value.
func ValidAPI(v string) error {
	if v == APIOpenAICompletions || v == APIAnthropicMessages {
		return nil
	}
	return fmt.Errorf("unknown api %q: want %s or %s", v, APIOpenAICompletions, APIAnthropicMessages)
}

// ProviderAPI is the wire protocol for a named provider: its stored
// providers.<name>.api, else the preset's, else Chat Completions.
func (f File) ProviderAPI(name string) string {
	if p, ok := f.Providers[name]; ok && p.API != "" {
		return p.API
	}
	if p, ok := presets[name]; ok {
		return p.API
	}
	return APIOpenAICompletions
}
