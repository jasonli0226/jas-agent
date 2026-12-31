package tui

import (
	"context"
	"encoding/json"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/internal/assert"
)

type fakeSubagentTool struct{}

func (fakeSubagentTool) Name() string            { return core.SubagentTool }
func (fakeSubagentTool) Description() string     { return "subagent" }
func (fakeSubagentTool) Schema() json.RawMessage { return json.RawMessage(`{"type":"object"}`) }
func (fakeSubagentTool) Kind() core.Kind         { return core.ReadOnly }
func (fakeSubagentTool) Call(context.Context, core.ExecPolicy, json.RawMessage) (core.Result, error) {
	return core.Result{}, nil
}

func TestGate_ProfileAlwaysGrant(t *testing.T) {
	var prompts []approvalMsg
	var notices []string
	g := NewGate(core.Never, false, nil, func(msg tea.Msg) {
		switch m := msg.(type) {
		case approvalMsg:
			prompts = append(prompts, m)
			m.reply <- "always"
		case noticeMsg:
			notices = append(notices, m.s)
		}
	})

	cross := core.AskProfile(fakeSubagentTool{}, core.ProfileAsk{
		Profile:       "reviewer",
		Summary:       "anthropic/claude-sonnet, read_only",
		CrossProvider: true,
	})
	args := json.RawMessage(`{"prompt":"check","profile":"reviewer"}`)

	// Cross-provider asks even at Never, offers always, and records a profile grant.
	d, err := g.Allow(context.Background(), cross, args, nil)
	assert.NoErr(t, err)
	assert.Eq(t, d, core.Granted)
	assert.Eq(t, len(prompts), 1)
	assert.Eq(t, prompts[0].always, true)
	assert.Contains(t, prompts[0].prompt, `profile "reviewer"`)
	assert.Contains(t, prompts[0].prompt, "cross-provider")
	assert.Eq(t, len(notices), 1)
	assert.Contains(t, notices[0], "profile: reviewer")

	// Second call to the same profile is covered by the standing grant.
	d, err = g.Allow(context.Background(), cross, args, nil)
	assert.NoErr(t, err)
	assert.Eq(t, d, core.AutoGranted)
	assert.Eq(t, len(prompts), 1)

	// A different profile still prompts.
	other := core.AskProfile(fakeSubagentTool{}, core.ProfileAsk{
		Profile:       "fast",
		Summary:       "google/gemini-flash, read_only",
		CrossProvider: true,
	})
	d, err = g.Allow(context.Background(), other, args, nil)
	assert.NoErr(t, err)
	assert.Eq(t, d, core.Granted)
	assert.Eq(t, len(prompts), 2)
}

func TestGate_SameProviderProfileFollowsLevel(t *testing.T) {
	prompts := 0
	g := NewGate(core.Never, false, nil, func(msg tea.Msg) {
		if m, ok := msg.(approvalMsg); ok {
			prompts++
			m.reply <- "y"
		}
	})
	same := core.AskProfile(fakeSubagentTool{}, core.ProfileAsk{
		Profile:       "reviewer",
		Summary:       "openai/gpt-5-mini, read_only",
		CrossProvider: false,
	})
	args := json.RawMessage(`{"prompt":"check","profile":"reviewer"}`)

	// Auto-granted at Never.
	d, err := g.Allow(context.Background(), same, args, nil)
	assert.NoErr(t, err)
	assert.Eq(t, d, core.AutoGranted)
	assert.Eq(t, prompts, 0)

	// Prompts at ShellOnly.
	g.SetLevel(core.ShellOnly)
	d, err = g.Allow(context.Background(), same, args, nil)
	assert.NoErr(t, err)
	assert.Eq(t, d, core.Granted)
	assert.Eq(t, prompts, 1)
}

func TestGate_AskAlwaysSuppressesProfileGrant(t *testing.T) {
	var prompts []approvalMsg
	g := NewGate(core.Never, false, nil, func(msg tea.Msg) {
		if m, ok := msg.(approvalMsg); ok {
			prompts = append(prompts, m)
			m.reply <- "always"
		}
	})
	wrapped := core.AskAlways(core.AskProfile(fakeSubagentTool{}, core.ProfileAsk{
		Profile:       "reviewer",
		Summary:       "anthropic/claude-sonnet, read_only",
		CrossProvider: true,
	}))
	args := json.RawMessage(`{"prompt":"check","profile":"reviewer"}`)
	d, err := g.Allow(context.Background(), wrapped, args, nil)
	assert.NoErr(t, err)
	assert.Eq(t, d, core.Granted)
	assert.Eq(t, len(prompts), 1)
	assert.Eq(t, prompts[0].always, false)
	assert.Contains(t, prompts[0].prompt, `profile "reviewer"`)
	assert.Eq(t, g.Grants().CoversProfile("reviewer"), false)
}
