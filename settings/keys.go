package settings

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Defaults (design §3 "Tool execution policy").
const (
	DefaultMaxTurns          = 50
	DefaultMaxToolOutput     = 32768
	DefaultElideAt           = "0.6"
	DefaultCachedTokenWeight = "0.1"  // share of a cached prompt token charged against token budgets
	DefaultCacheWriteWeight  = "1.25" // charge per cache-write prompt token (Anthropic's write premium)
	DefaultKeepToolResults   = 6
	DefaultApprove           = "never"
	DefaultCompactReserve    = 16384 // matches core.DefaultCompactReserve
	DefaultCompactKeep       = 20000 // matches core.DefaultCompactKeep
	DefaultMaxOutputTokens   = 16000
	DefaultContextMaxTokens  = 256000 // the window elision and compaction see on bigger models (#333)

	homeDirName = ".jas"
)

// Home returns $JAS_HOME, else ~/.jas. It returns "" if neither can be found.
func Home() string {
	if h := os.Getenv("JAS_HOME"); h != "" {
		return h
	}
	uh, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(uh, homeDirName)
}

// KeySpec describes one setting.
type KeySpec struct {
	Name     string
	Default  string
	Options  []string // closed set for /settings picker; empty = free-text
	Validate func(string) error
	Flag     bool   // a per-run --<name> flag exists
	Group    string // one of Groups
	Basic    bool   // shown first by jas config list, /settings and the manual
	Live     bool   // a /settings change applies to the running chat session
	Summary  string // one line, at most 80 characters
}

// Setting groups, in the order the manual, jas config list and /settings use.
const (
	GroupModel   = "model"
	GroupSafety  = "safety"
	GroupTools   = "tools"
	GroupChat    = "chat"
	GroupLimits  = "limits"
	GroupContext = "context"
	GroupGuard   = "guard"
)

var Groups = []string{GroupModel, GroupSafety, GroupTools, GroupChat, GroupLimits, GroupContext, GroupGuard}

var groupTitles = map[string]string{
	GroupModel:   "Model & provider",
	GroupSafety:  "Safety",
	GroupTools:   "Tools & web",
	GroupChat:    "Chat & memory",
	GroupLimits:  "Limits",
	GroupContext: "Context & compaction",
	GroupGuard:   "Guard settings",
}

// GroupTitle is the group's heading in docs/manual.md, or "" for an unknown
// group.
func GroupTitle(group string) string {
	return groupTitles[group]
}

// KeysBasicFirst returns Keys with the basic keys first, then the rest in
// Groups order (Keys order within each).
func KeysBasicFirst() []KeySpec {
	var out []KeySpec
	for _, k := range Keys {
		if k.Basic {
			out = append(out, k)
		}
	}
	for _, g := range Groups {
		for _, k := range Keys {
			if !k.Basic && k.Group == g {
				out = append(out, k)
			}
		}
	}
	return out
}

// LiveKeys names the keys with Live, in Keys order.
func LiveKeys() []string {
	var out []string
	for _, k := range Keys {
		if k.Live {
			out = append(out, k.Name)
		}
	}
	return out
}

// EnvName is the JAS_<K> variable for the key.
func (k KeySpec) EnvName() string {
	return "JAS_" + strings.ToUpper(k.Name)
}

// Keys lists every plain setting. models.<name>.context_window is a pattern
// handled by File.Set.
var Keys = []KeySpec{
	{Name: "profile", Default: DefaultProfile, Validate: ValidProfileName, Flag: true, Group: GroupModel, Basic: true,
		Summary: "named bundle of skills, instructions and settings; switch with /profile"},
	{Name: "provider", Options: PresetNames(), Validate: ValidProviderName, Flag: true, Group: GroupModel, Basic: true,
		Summary: "default provider: a preset name or a providers.<name> entry"},
	{Name: "model", Validate: nonEmpty, Flag: true, Group: GroupModel, Basic: true, Live: true,
		Summary: "model id, plain or provider/model"},
	{Name: "base_url", Validate: validURL, Flag: true, Group: GroupModel,
		Summary: "endpoint of the default provider; set by the provider preset"},
	{Name: "approve", Default: DefaultApprove, Options: []string{"never", "shell", "mutating"}, Validate: oneOf("never", "shell", "mutating"), Flag: true, Group: GroupSafety, Basic: true, Live: true,
		Summary: "ask before shell commands (shell) or also before edits (mutating)"},
	{Name: "sandbox", Default: "off", Options: []string{"off", "auto", "required", "strict"}, Validate: oneOf("off", "auto", "required", "strict"), Flag: true, Group: GroupSafety, Basic: true,
		Summary: "confine the model's shell commands with the OS sandbox"},
	{Name: "sandbox_writable", Validate: validWritableList, Group: GroupSafety,
		Summary: "extra writable paths for sandboxed shell commands"},
	{Name: "max_turns", Default: strconv.Itoa(DefaultMaxTurns), Validate: positiveInt, Flag: true, Group: GroupLimits,
		Summary: "model requests per user message before exit 4"},
	{Name: "max_tool_output", Default: strconv.Itoa(DefaultMaxToolOutput), Validate: positiveInt, Group: GroupTools,
		Summary: "bytes of tool output kept per call"},
	{Name: "elide_at", Default: DefaultElideAt, Validate: fractionOpen, Group: GroupContext,
		Summary: "fraction of the window at which old tool results are elided"},
	{Name: "context_max_tokens", Default: strconv.Itoa(DefaultContextMaxTokens), Validate: nonNegativeInt, Group: GroupContext,
		Summary: "window cap for elision and compaction on big models; 0 = the model's window"},
	{Name: "cached_token_weight", Default: DefaultCachedTokenWeight, Validate: fractionOpen, Group: GroupLimits,
		Summary: "share of a cached prompt token charged against token caps"},
	{Name: "cache_write_weight", Default: DefaultCacheWriteWeight, Validate: cacheWriteWeight, Group: GroupLimits,
		Summary: "charge per cache-write prompt token against token caps"},
	{Name: "keep_tool_results", Default: strconv.Itoa(DefaultKeepToolResults), Validate: nonNegativeInt, Group: GroupContext,
		Summary: "most recent tool results never elided"},
	{Name: "redact_skip_paths", Validate: anyValue, Group: GroupSafety,
		Summary: "comma-separated paths whose content is not redacted"},
	{Name: "compact_reserve_tokens", Default: strconv.Itoa(DefaultCompactReserve), Validate: positiveInt, Group: GroupContext,
		Summary: "compact when the prompt passes the window minus this"},
	{Name: "compact_keep_tokens", Default: strconv.Itoa(DefaultCompactKeep), Validate: positiveInt, Group: GroupContext,
		Summary: "recent tokens kept verbatim when compacting"},
	{Name: "compact_model", Validate: anyValue, Group: GroupModel,
		Summary: "model that writes the compaction summary; unset = the session's model"},
	{Name: "max_output_tokens", Default: strconv.Itoa(DefaultMaxOutputTokens), Validate: nonNegativeInt, Flag: true, Group: GroupModel,
		Summary: "max_tokens sent on every request; 0 omits it"},
	// A reasoning model left uncontrolled can burn tens of thousands of hidden
	// thinking tokens per request.
	{Name: "reasoning_effort", Options: []string{"off", "low", "medium", "high"}, Validate: emptyOrOneOf("off", "low", "medium", "high"), Group: GroupModel, Basic: true,
		Summary: "cap a reasoning model's thinking; unset lets the model decide"},
	{Name: "prompt_cache", Default: "auto", Options: []string{"auto", "on", "off"}, Validate: oneOf("auto", "on", "off"), Group: GroupModel,
		Summary: "cache_control markers: auto = Claude, or Gemini on OpenRouter"},
	{Name: "web_tools", Default: "false", Options: []string{"true", "false"}, Validate: oneOf("true", "false"), Group: GroupTools, Basic: true,
		Summary: "offer web_fetch and web_search; raises a default approve to shell"},
	{Name: "search_base_url", Validate: emptyOrURL, Group: GroupTools,
		Summary: "SearXNG root for web_search; otherwise DuckDuckGo lite"},
	{Name: "guard_model", Validate: anyValue, Group: GroupGuard,
		Summary: "provider/model of the prompt-injection classifier; unset = guard off"},
	{Name: "guard_api", Default: "decisions", Options: []string{"decisions", "chat"}, Validate: oneOf("decisions", "chat"), Group: GroupGuard,
		Summary: "classifier API: decisions (OpenRouter) or chat (any chat model)"},
	{Name: "guard_fallback_model", Validate: anyValue, Group: GroupGuard,
		Summary: "second classifier, consulted on unsure or when the first fails"},
	{Name: "guard_deny_at", Default: "0.9", Validate: fractionOpen, Group: GroupGuard,
		Summary: "calibration: scores at or above this are flagged"},
	{Name: "guard_allow_below", Default: "0.6", Validate: fractionOpen, Group: GroupGuard,
		Summary: "calibration: scores below this are clean"},
	{Name: "guard_timeout", Default: "10s", Validate: positiveDuration, Group: GroupGuard,
		Summary: "calibration: timeout for each guard call"},
	{Name: "guard_actions", Default: "false", Options: []string{"true", "false"}, Validate: oneOf("true", "false"), Group: GroupGuard,
		Summary: "also score unasked risky actions after untrusted content"},
	{Name: "hints", Default: "true", Options: []string{"true", "false"}, Validate: oneOf("true", "false"), Group: GroupChat, Live: true,
		Summary: "one-time chat tips"},
	{Name: "memory", Default: "on", Options: []string{"on", "read", "off"}, Validate: oneOf("on", "read", "off"), Group: GroupChat, // memory.ResolveMode
		Summary: "profile memory: on, read-only, or off"},
	{Name: "scenario_check", Default: "off", Options: []string{"off", "turn"}, Validate: oneOf("off", "turn"), Group: GroupChat, Live: true,
		Summary: "turn: the chat runs the scenario check after a turn that changed files"},
	{Name: "auto_continue_tasks", Default: "ask", Options: []string{"ask", "auto", "never"}, Validate: oneOf("ask", "auto", "never"), Group: GroupChat, Live: true,
		Summary: "what the chat does when a background task finishes while idle"},
}

// LookupKey finds a plain key spec by name.
func LookupKey(name string) (KeySpec, bool) {
	for _, k := range Keys {
		if k.Name == name {
			return k, true
		}
	}
	return KeySpec{}, false
}
