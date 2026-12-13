package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/internal/assert"
	"github.com/jasonli0226/jas-agent/providers"
	"github.com/jasonli0226/jas-agent/providers/fake"
)

// A run shows the loader line above the input: a spinner frame, what the
// run is doing, and how long it has been running. Ticks advance the frame
// and re-arm; the run ending hides the line again.
func TestChat_LoaderSpinsWhileRunning(t *testing.T) {
	release := make(chan struct{})
	b := newTestBackend(t,
		fake.Turn{Calls: []fake.Call{{Name: "ls", Args: `{}`}}, OnEmit: func() { <-release }},
		fake.Turn{Text: "done"})
	c := newTestChat(t, b)
	c.submit("hi")

	view := c.view()
	assert.Contains(t, view, "⠋ working… 0s")
	assert.Eq(t, loaderAboveInput(c.view()), true)

	c.update(tickMsg{}) // frame 1
	assert.Contains(t, c.view(), "⠙ working… 0s")
	assert.NotContains(t, c.view(), "⠋ working…")
	assert.Eq(t, c.m.tickPend, true) // the tick re-armed the next frame

	close(release)
	c.pump()
	assert.NotContains(t, c.view(), "working…")
	assert.Eq(t, c.m.tickPend, true) // still armed: the next tick disarms it

	c.update(tickMsg{})
	assert.Eq(t, c.m.tickPend, false)
}

// Advancing Options.Now updates the loader's elapsed suffix.
func TestChat_LoaderElapsedAdvances(t *testing.T) {
	release := make(chan struct{})
	b := newTestBackend(t,
		fake.Turn{Text: "done", OnEmit: func() { <-release }})
	c := newTestChat(t, b)
	c.submit("hi")
	assert.Contains(t, c.view(), "⠋ working… 0s")

	c.now = c.now.Add(3 * time.Second)
	assert.Contains(t, c.view(), "⠋ working… 3s")

	c.now = c.now.Add(62 * time.Second) // 65s total
	assert.Contains(t, c.view(), "⠋ working… 1m 05s")

	close(release)
	c.pump()
}

// Ticks from a run that already ended stop the spinner and do not re-arm.
func TestChat_TickAfterRunStaysIdle(t *testing.T) {
	c := newTestChat(t, newTestBackend(t, fake.Turn{Text: "ok"}))
	c.submit("hi")
	c.pump()
	assert.NotContains(t, c.view(), "working…")

	c.update(tickMsg{})
	assert.NotContains(t, c.view(), "working…")
	assert.Eq(t, c.m.tickPend, false)
}

// While the model reasons, the loader says so instead of working.
func TestChat_LoaderThinking(t *testing.T) {
	release := make(chan struct{})
	b := newTestBackend(t,
		fake.Turn{Text: "done", Reasoning: "hm", OnEmit: func() { <-release }})
	c := newTestChat(t, b)
	c.submit("hi")
	assert.Contains(t, c.view(), "⠋ working… 0s")
	c.pumpUntil(func(msg tea.Msg) bool { return c.m.tr.thinking })
	assert.Contains(t, c.view(), "⠋ thinking… 0s")
	close(release)
	c.pump()
}

func TestFormatElapsed(t *testing.T) {
	assert.Eq(t, formatElapsed(0), "0s")
	assert.Eq(t, formatElapsed(500*time.Millisecond), "0s")
	assert.Eq(t, formatElapsed(3*time.Second), "3s")
	assert.Eq(t, formatElapsed(59*time.Second), "59s")
	assert.Eq(t, formatElapsed(60*time.Second), "1m 00s")
	assert.Eq(t, formatElapsed(65*time.Second), "1m 05s")
	assert.Eq(t, formatElapsed(125*time.Second), "2m 05s")
	assert.Eq(t, formatElapsed(-time.Second), "0s")
}

// The loader line sits directly above the input's top rule.
func loaderAboveInput(view string) bool {
	rule := strings.Repeat("─", defaultWidth)
	lines := strings.Split(view, "\n")
	for i, l := range lines {
		if strings.HasPrefix(l, "⠋ working…") && i+1 < len(lines) && lines[i+1] == rule {
			return true
		}
	}
	return false
}

// Once a request of this message has reported usage, the loader shows the
// prompt tokens sent since the message started, so a ballooning turn is
// visible before it ends (#336).
func TestChat_LoaderShowsMessageTokens(t *testing.T) {
	release := make(chan struct{})
	b := newTestBackend(t,
		fake.Turn{Text: "a", Usage: providers.Usage{PromptTokens: 5000}},
		fake.Turn{Calls: []fake.Call{{Name: "ls", Args: `{}`}}, Usage: providers.Usage{PromptTokens: 12000}},
		fake.Turn{Text: "done", OnEmit: func() { <-release }})
	c := newTestChat(t, b)
	c.submit("first")
	c.pump()
	c.submit("second")
	assert.Contains(t, c.view(), "⠋ working… 0s")
	assert.NotContains(t, c.view(), "0s · ↑")
	c.pumpUntil(func(tea.Msg) bool { return c.m.usage.in == 17000 })
	assert.Contains(t, c.view(), "⠋ working… 0s · ↑12.0k")
	close(release)
	c.pump()
}

// The loader names the oldest running tool call, with a count of the rest,
// and falls back to working… once none runs (#389).
func TestChat_LoaderShowsRunningCall(t *testing.T) {
	release := make(chan struct{})
	b := newTestBackend(t, fake.Turn{Text: "done", OnEmit: func() { <-release }})
	c := newTestChat(t, b)
	c.submit("hi")
	started := func(id, command string) {
		c.update(eventMsg{gen: c.m.gen, typ: core.EvToolStarted, data: map[string]any{
			"call_id": id, "tool": "shell", "args": map[string]any{"command": command}}})
	}
	started("a", "go test ./...")
	assert.Contains(t, c.view(), "⠋ shell go test ./... · 0s")
	started("b", "ls")
	assert.Contains(t, c.view(), "⠋ shell go test ./... +1 · 0s")
	for _, id := range []string{"a", "b"} {
		c.update(eventMsg{gen: c.m.gen, typ: core.EvToolResult, data: map[string]any{
			"call_id": id, "tool": "shell", "status": "ok", "output": "ok"}})
	}
	assert.Contains(t, c.view(), "⠋ working… 0s")
	close(release)
	c.pump()
}

// A git switch during a run reaches the status line on the next loader
// tick after branchRefresh, not only when the run ends (#395).
func TestChat_BranchRefreshesMidRun(t *testing.T) {
	release := make(chan struct{})
	b := newTestBackend(t, fake.Turn{Text: "done", OnEmit: func() { <-release }})
	head := filepath.Join(b.root, ".git", "HEAD")
	assert.NoErr(t, os.MkdirAll(filepath.Dir(head), 0o755))
	assert.NoErr(t, os.WriteFile(head, []byte("ref: refs/heads/main\n"), 0o644))
	c := newTestChat(t, b)
	c.submit("hi")
	c.update(tickMsg{})
	assert.Contains(t, c.view(), "(main)")
	assert.NoErr(t, os.WriteFile(head, []byte("ref: refs/heads/feat\n"), 0o644))
	c.update(tickMsg{})
	assert.Contains(t, c.view(), "(main)") // throttled
	c.now = c.now.Add(branchRefresh)
	c.update(tickMsg{})
	assert.Contains(t, c.view(), "(feat)")
	close(release)
	c.pump()
}
