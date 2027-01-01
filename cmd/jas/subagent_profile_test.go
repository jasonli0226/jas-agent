package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/internal/assert"
	"github.com/jasonli0226/jas-agent/sandbox"
	"github.com/jasonli0226/jas-agent/settings"
	"github.com/jasonli0226/jas-agent/tasks"
)

func writeProfileFile(t *testing.T, home, name, rel, body string) {
	t.Helper()
	p := filepath.Join(settings.ProfileDir(home, name), rel)
	assert.NoErr(t, os.MkdirAll(filepath.Dir(p), 0o700))
	assert.NoErr(t, os.WriteFile(p, []byte(body), 0o600))
}

func testParentSnapshot(t *testing.T) subagentParent {
	t.Helper()
	e := testEnv(t)
	e.cfg.Provider = "openai"
	e.cfg.BaseURL = "https://api.openai.com/v1"
	e.cfg.Model = "gpt-5"
	e.cfg.Approve = "shell"
	e.cfg.Sandbox = "auto"
	e.cfg.WebTools = true
	e.cfg.MaxTurns = 20
	e.cfg.MaxOutputTokens = 4096
	e.level = core.ShellOnly
	return subagentParent{
		home:          e.home,
		root:          e.root,
		today:         e.today,
		activeProfile: settings.DefaultProfile,
		prof:          e.prof,
		provName:      "openai",
		baseURL:       "https://api.openai.com/v1",
		model:         "gpt-5",
		api:           "chat",
		cfg:           e.cfg,
		files:         e.files,
		layers:        e.layers,
		trusted:       true,
		level:         core.ShellOnly,
		policy:        e.policy,
		pc:            e.pc,
		auth:          e.auth,
		red:           e.red,
	}
}

func TestListSubagentProfiles_FiltersSubagentFalseAndMarksReadOnly(t *testing.T) {
	home := t.TempDir()
	writeProfileFile(t, home, "default", "AGENTS.md", "default")
	writeProfileFile(t, home, "reviewer", "profile.yaml", "description: Read-only PR reviewer\nread_only: true\n")
	writeProfileFile(t, home, "child-ro", "profile.yaml", "extends: reviewer\ndescription: Inherits read-only\n")
	writeProfileFile(t, home, "private", "profile.yaml", "description: Not delegatable\nsubagent: false\n")
	writeProfileFile(t, home, "plain", "AGENTS.md", "no yaml")

	got := listSubagentProfiles(home)
	names := make([]string, len(got))
	byName := map[string]tasks.ProfileSummary{}
	for i, p := range got {
		names[i] = p.Name
		byName[p.Name] = p
	}
	if slices.Contains(names, "private") {
		t.Fatalf("subagent: false profile listed: %v", names)
	}
	for _, want := range []string{"child-ro", "default", "plain", "reviewer"} {
		if !slices.Contains(names, want) {
			t.Fatalf("missing profile %q in %v", want, names)
		}
	}
	assert.Eq(t, byName["reviewer"].ReadOnly, true)
	assert.Eq(t, byName["reviewer"].Description, "Read-only PR reviewer")
	assert.Eq(t, byName["child-ro"].ReadOnly, true)
	assert.Eq(t, byName["plain"].ReadOnly, false)
	assert.Eq(t, byName["plain"].Description, "")
}

func TestResolveSubagentProfile_InheritsParentAndDetectsCrossProvider(t *testing.T) {
	parent := testParentSnapshot(t)
	// Global config has another provider, but a profile setting neither
	// provider nor model must inherit the parent's live (openai, gpt-5).
	parent.files.Global = settings.File{Values: map[string]string{
		"provider": "openrouter",
		"model":    "anthropic/claude-sonnet-4",
	}}
	writeProfileFile(t, parent.home, "reviewer", "AGENTS.md", "review carefully")
	writeProfileFile(t, parent.home, "fast", "config.json", `{"model":"gpt-5-mini","reasoning_effort":"low"}`)
	writeProfileFile(t, parent.home, "other-prov", "config.json", `{"provider":"openrouter","model":"anthropic/claude-sonnet-4"}`)
	writeProfileFile(t, parent.home, "other-url", "config.json", `{"base_url":"http://127.0.0.1:11434/v1","model":"qwen3"}`)

	r, err := resolveSubagentProfile(parent, tasks.ModeReadOnly, false, "reviewer")
	assert.NoErr(t, err)
	assert.Eq(t, r.sameProfile, false)
	assert.Eq(t, r.provider, "openai")
	assert.Eq(t, r.baseURL, "https://api.openai.com/v1")
	assert.Eq(t, r.model, "gpt-5")
	assert.Eq(t, r.crossProvider, false)

	r, err = resolveSubagentProfile(parent, tasks.ModeReadOnly, false, "fast")
	assert.NoErr(t, err)
	assert.Eq(t, r.provider, "openai")
	assert.Eq(t, r.model, "gpt-5-mini")
	assert.Eq(t, r.reasoningEffort, "low")
	assert.Eq(t, r.crossProvider, false)

	r, err = resolveSubagentProfile(parent, tasks.ModeReadOnly, false, "other-prov")
	assert.NoErr(t, err)
	assert.Eq(t, r.provider, "openrouter")
	assert.Eq(t, r.model, "anthropic/claude-sonnet-4")
	assert.Eq(t, r.crossProvider, true)

	r, err = resolveSubagentProfile(parent, tasks.ModeReadOnly, false, "other-url")
	assert.NoErr(t, err)
	assert.Eq(t, r.baseURL, "http://127.0.0.1:11434/v1")
	assert.Eq(t, r.crossProvider, true)
}

func TestResolveSubagentProfile_MonotonicClamping(t *testing.T) {
	parent := testParentSnapshot(t)
	parent.level = core.ShellOnly
	parent.cfg.Approve = "shell"
	parent.cfg.Sandbox = "auto"
	parent.cfg.WebTools = false
	parent.cfg.MaxTurns = 20
	parent.cfg.MaxOutputTokens = 4096
	parent.guardActions = true

	// Looser profile tries to drop approve, sandbox, guard_actions, enable
	// web_tools, and raise max_turns/max_output_tokens.
	writeProfileFile(t, parent.home, "loose", "config.json", `{
		"approve": "never",
		"sandbox": "off",
		"web_tools": true,
		"guard_actions": false,
		"max_turns": 100,
		"max_output_tokens": 16000
	}`)
	r, err := resolveSubagentProfile(parent, tasks.ModeReadOnly, false, "loose")
	assert.NoErr(t, err)
	assert.Eq(t, r.approve, core.ShellOnly)
	assert.Eq(t, r.sandboxLevel, sandbox.LevelAuto)
	assert.Eq(t, r.tighterSandbox, false)
	assert.Eq(t, r.webTools, false)
	assert.Eq(t, r.guardActions, true)
	assert.Eq(t, r.maxTurns, 20)
	assert.Eq(t, r.maxOutputTokens, 4096)

	// Tighter profile clamps approve, sandbox, max_turns, and max_output_tokens.
	parent.cfg.WebTools = true
	writeProfileFile(t, parent.home, "strict", "config.json", `{
		"approve": "mutating",
		"sandbox": "required",
		"web_tools": false,
		"max_turns": 8,
		"max_output_tokens": 1024
	}`)
	r, err = resolveSubagentProfile(parent, tasks.ModeReadOnly, false, "strict")
	assert.NoErr(t, err)
	assert.Eq(t, r.approve, core.AllMutating)
	assert.Eq(t, r.sandboxLevel, sandbox.LevelRequired)
	assert.Eq(t, r.tighterSandbox, true)
	assert.Eq(t, r.webTools, false)
	assert.Eq(t, r.maxTurns, 8)
	assert.Eq(t, r.maxOutputTokens, 1024)
}

func TestResolveSubagentProfile_Refusals(t *testing.T) {
	parent := testParentSnapshot(t)
	writeProfileFile(t, parent.home, "reviewer", "profile.yaml", "read_only: true\n")
	writeProfileFile(t, parent.home, "child-ro", "profile.yaml", "extends: reviewer\n")
	writeProfileFile(t, parent.home, "blocked", "profile.yaml", "subagent: false\n")

	_, err := resolveSubagentProfile(parent, tasks.ModeEdit, false, "reviewer")
	assert.Contains(t, err.Error(), "read_only")

	_, err = resolveSubagentProfile(parent, tasks.ModeEdit, false, "child-ro")
	assert.Contains(t, err.Error(), "read_only")

	_, err = resolveSubagentProfile(parent, tasks.ModeReadOnly, false, "blocked")
	assert.Contains(t, err.Error(), "subagent: false")

	_, err = resolveSubagentProfile(parent, tasks.ModeReadOnly, false, "nonexistent")
	assert.Contains(t, err.Error(), "unknown profile")

	_, err = resolveSubagentProfile(parent, tasks.ModeEdit, true, "")
	assert.Contains(t, err.Error(), "read_only")
}

func TestBuildSubagentContext_TargetProfileAgentsAndNoHomeLift(t *testing.T) {
	parent := testParentSnapshot(t)
	parent.policy.JasHome = parent.home
	parent.policy.ProfileMemory = filepath.Join(settings.ProfileDir(parent.home, "default"), "memory")
	writeProfileFile(t, parent.home, "reviewer", "AGENTS.md", "You are the strict code reviewer.")
	writeProfileFile(t, parent.home, "reviewer", "skills/review/SKILL.md", "---\nname: review\ndescription: Review diffs\n---\nCheck everything.")

	res, err := resolveSubagentProfile(parent, tasks.ModeReadOnly, false, "reviewer")
	assert.NoErr(t, err)
	sys, policy := buildSubagentContext(parent, res, tasks.ModeReadOnly, false, parent.red.Redact)
	assert.Contains(t, sys, "You are the strict code reviewer.")
	assert.Contains(t, sys, "<name>review</name>")
	assert.Contains(t, sys, "You are a read-only subagent")
	assert.Eq(t, policy.JasHome, "")
	assert.Eq(t, policy.ProfileMemory, "")
	assert.Eq(t, policy.Stamps != nil && policy.Stamps != parent.policy.Stamps, true)
}

// A key replaced mid-chat is gone from auth.json, but the running session may
// still hold it.
func TestSubagentRedactor_KeepsReplacedKey(t *testing.T) {
	snap := testParentSnapshot(t)
	snap.red = newRedactor("parent-key")
	snap.red.Add("old-replaced-key")
	t.Setenv("JAS_TEST_EXTRA", "extra-value")
	red := subagentRedactor(snap, []string{"JAS_TEST_EXTRA"})
	assert.Eq(t, red.Redact("old-replaced-key extra-value"), "[REDACTED:exact] [REDACTED:exact]")
	assert.Eq(t, subagentRedactor(snap, nil) == snap.red, true)
}
