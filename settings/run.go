package settings

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Build's errors for a run with no model or no endpoint; the Run it returns
// with them is otherwise complete.
var (
	ErrNoModel   = errors.New("missing model: run `jas config set model z-ai/glm-5.3`, set JAS_MODEL, or pass --model")
	ErrNoBaseURL = errors.New("missing base_url: run `jas config set base_url https://host/v1`, set JAS_BASE_URL, pass --base-url, or choose a provider with `jas config set provider openrouter`")
)

// Run is the typed view of Effective that `jas run` consumes.
type Run struct {
	Provider           string // never empty: "custom" when unset
	API                string // the provider's wire protocol
	Model, BaseURL     string
	Approve            string
	Sandbox            string   // off|auto|required|strict
	SandboxWritable    []string // raw entries; ~/ and symlinks resolve when the sandbox spec is built
	MaxTurns           int
	MaxToolOutput      int
	ElideAt            float64
	ContextMaxTokens   int // the window elision and compaction see; 0 = the model's window
	KeepToolResults    int
	RedactSkipPaths    []string
	RedactEnv          []string // env var names, every layer's merged
	CompactReserve     int
	CompactKeep        int
	CompactModel       string // "" = the session's model
	MaxOutputTokens    int    // sent as max_tokens on every model request
	GuardModel         string // "" = off; raw ref, e.g. openrouter/typesafe/jev-1.13
	GuardAPI           string // auto|decisions|chat; buildGuard resolves auto
	GuardFallbackModel string // "" = none
	GuardDenyAt        float64
	GuardAllowBelow    float64
	GuardTimeout       time.Duration
	GuardActions       bool     // score unasked risky actions after untrusted content
	ReasoningEffort    string   // "" = omit; off|low|medium|high caps a reasoning model's thinking
	Hints              bool     // one-time chat tips that teach a command when it would help
	PromptCache        string   // auto|on|off: when requests carry prompt cache markers
	ScenarioCheck      string   // off|turn: the chat runs the scenario check after a turn that changed files
	AutoContinue       string   // ask|auto|never: the chat's move when a background task finishes while it is idle
	WebTools           bool     // enable web_fetch + web_search
	SearchBaseURL      string   // optional SearXNG root for web_search
	Warnings           []string // resolution notes the caller prints (e.g. a vendor-shadowing provider)
}

// providersFile rebuilds the stored provider map from the keys Resolve
// injected, as a File whose ResolveModel resolves model refs.
func (e Effective) providersFile() File {
	f := File{Providers: map[string]ProviderEntry{}}
	for k, v := range e {
		if name, field, ok := providerKey(k); ok {
			p := f.Providers[name]
			if field == "api" {
				p.API = v.Raw
			} else {
				p.BaseURL = v.Raw // an empty URL still counts as configured: ResolveModel fails loudly
			}
			f.Providers[name] = p
		}
	}
	return f
}

// Build validates e and returns typed settings. Missing model or base_url
// yields an error naming the setting and how to set it. A qualified model
// reference ("openrouter/z-ai/glm-5.3") picks its provider, which supplies
// the base URL and the auth name.
func (e Effective) Build() (Run, error) {
	if err := e.Validate(); err != nil {
		return Run{}, err
	}
	r := Run{
		Provider: e["provider"].Raw, Model: e["model"].Raw, BaseURL: e["base_url"].Raw,
		Approve: e.SessionApprove(), CompactModel: e["compact_model"].Raw,
		WebTools: e["web_tools"].Raw == "true", SearchBaseURL: strings.TrimSpace(e["search_base_url"].Raw),
	}
	if r.Provider == "" {
		r.Provider = ProviderCustom
	}
	r.BaseURL = e["base_url"].Raw
	var rerr error
	pf := e.providersFile()
	if !pf.knownProvider(r.Provider) {
		return r, fmt.Errorf("unknown provider %q: use a preset (%s) or add it with `jas config set providers.%s.base_url <url>`", r.Provider, strings.Join(PresetNames(), ", "), r.Provider)
	}
	if w := pf.VendorShadowWarning(r.Model, r.Provider); w != "" {
		r.Warnings = append(r.Warnings, w)
	}
	r.Provider, r.BaseURL, r.Model, rerr = pf.ResolveModel(r.Model, r.Provider, r.BaseURL)
	if rerr != nil {
		return r, rerr
	}
	r.API = pf.ProviderAPI(r.Provider)
	if p, ok := presets[r.Provider]; ok && !p.Legacy && e["base_url"].Raw != "" && r.BaseURL == e["base_url"].Raw && r.BaseURL != p.BaseURL {
		r.Warnings = append(r.Warnings, fmt.Sprintf("base_url %s overrides the %s preset (%s), so its key goes there; unset base_url to use the preset", r.BaseURL, r.Provider, p.BaseURL))
	}
	r.MaxTurns, _ = strconv.Atoi(e["max_turns"].Raw)
	r.MaxToolOutput, _ = strconv.Atoi(e["max_tool_output"].Raw)
	r.KeepToolResults, _ = strconv.Atoi(e["keep_tool_results"].Raw)
	r.ElideAt, _ = strconv.ParseFloat(e["elide_at"].Raw, 64)
	r.ContextMaxTokens, _ = strconv.Atoi(e["context_max_tokens"].Raw)
	r.CompactReserve, _ = strconv.Atoi(e["compact_reserve_tokens"].Raw)
	r.CompactKeep, _ = strconv.Atoi(e["compact_keep_tokens"].Raw)
	r.MaxOutputTokens, _ = strconv.Atoi(e["max_output_tokens"].Raw)
	r.ReasoningEffort = e["reasoning_effort"].Raw
	r.GuardModel = strings.TrimSpace(e["guard_model"].Raw)
	r.GuardAPI = e["guard_api"].Raw
	r.GuardFallbackModel = strings.TrimSpace(e["guard_fallback_model"].Raw)
	r.GuardDenyAt, _ = strconv.ParseFloat(e["guard_deny_at"].Raw, 64)
	r.GuardAllowBelow, _ = strconv.ParseFloat(e["guard_allow_below"].Raw, 64)
	r.GuardTimeout, _ = time.ParseDuration(e["guard_timeout"].Raw)
	r.GuardActions = e["guard_actions"].Raw == "true"
	r.Hints = e["hints"].Raw != "false"
	r.PromptCache = cmp.Or(e["prompt_cache"].Raw, "auto")
	r.ScenarioCheck = e["scenario_check"].Raw
	sb, _ := e.SandboxRun() // validated above
	r.Sandbox, r.SandboxWritable = sb.Sandbox, sb.SandboxWritable
	r.AutoContinue = cmp.Or(e["auto_continue_tasks"].Raw, "ask")
	for _, p := range strings.Split(e["redact_skip_paths"].Raw, ",") {
		if p = strings.TrimSpace(p); p != "" {
			r.RedactSkipPaths = append(r.RedactSkipPaths, p)
		}
	}
	r.RedactEnv = e.RedactEnv()
	if r.Model == "" {
		return r, ErrNoModel
	}
	if r.BaseURL == "" {
		return r, ErrNoBaseURL
	}
	return r, nil
}

// RedactEnv is the redact_env names without blanks or repeats. It needs no
// model or endpoint, so commands outside a session can use it.
func (e Effective) RedactEnv() []string { return UnionNames(e["redact_env"].Raw) }

// UnionNames splits a union key's comma-separated value into its names,
// without blanks or repeats.
func UnionNames(raw string) []string {
	var names []string
	for _, n := range strings.Split(raw, ",") {
		if n = strings.TrimSpace(n); n != "" && !slices.Contains(names, n) {
			names = append(names, n)
		}
	}
	return names
}

// sandboxKeys alone are validated by SandboxRun, so a broken model or
// provider setting never stops jas sandbox check.
var sandboxKeys = []string{"sandbox", "sandbox_writable"}

// SandboxRun is a Run holding only the validated sandbox settings, for a
// command that needs no model or provider (jas sandbox check).
func (e Effective) SandboxRun() (Run, error) {
	for _, k := range Keys {
		if slices.Contains(sandboxKeys, k.Name) {
			if err := e.validateKey(k); err != nil {
				return Run{}, err
			}
		}
	}
	return Run{Sandbox: cmp.Or(e["sandbox"].Raw, "off"), SandboxWritable: splitWritable(e["sandbox_writable"].Raw)}, nil
}
