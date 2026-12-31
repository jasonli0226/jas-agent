//go:build unix

package tasks

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/internal/assert"
	"github.com/jasonli0226/jas-agent/providers/fake"
)

func TestActivityFeed_RingCapRedactionAndInPlaceUpdate(t *testing.T) {
	t0 := time.Unix(100, 0)
	cur := t0
	redact := func(s string) string { return strings.ReplaceAll(s, "SECRET", "[REDACTED]") }
	feed := NewActivityFeed(t0, func() time.Time { return cur }, redact)
	inner := &memLog{}
	log := feed.WrapEventLog(inner)

	cur = t0.Add(2 * time.Second)
	assert.NoErr(t, log.Append(core.EvToolStarted, map[string]any{
		"call_id": "c1", "tool": "grep",
		"args": json.RawMessage(`{"pattern":"SECRET","path":"core/"}`),
	}))
	snap := feed.Snapshot()
	assert.Eq(t, len(snap.Entries), 1)
	assert.Contains(t, snap.Entries[0].Text, `grep "[REDACTED]" core/ (running…)`)
	assert.NotContains(t, snap.Entries[0].Text, "SECRET")
	assert.Eq(t, snap.Phase, `grep "[REDACTED]" core/`)

	cur = t0.Add(5 * time.Second)
	assert.NoErr(t, log.Append(core.EvToolResult, map[string]any{
		"call_id": "c1", "tool": "grep", "status": "ok", "output": "a\nb\nc\nd\n",
	}))
	snap = feed.Snapshot()
	assert.Eq(t, len(snap.Entries), 1) // updated in place
	assert.Eq(t, snap.Entries[0].Text, `grep "[REDACTED]" core/ → 4 matches`)
	assert.Eq(t, snap.Phase, "thinking…")

	assert.NoErr(t, log.Append(core.EvUsage, map[string]any{"prompt_tokens": 1200, "completion_tokens": 300}))
	feed.SetWaiting(true)
	assert.Eq(t, feed.Snapshot().Phase, "waiting approval")
	feed.SetWaiting(false)
	assert.Eq(t, feed.Snapshot().Phase, "thinking…")

	assert.NoErr(t, log.Append(core.EvUserMessage, map[string]any{
		"steer":   true,
		"content": []map[string]any{{"type": "text", "text": "focus on core/\x1b[31m"}},
	}))
	assert.NoErr(t, log.Append(core.EvWrapUp, map[string]any{"reason": "turn_cap"}))

	snap = feed.Snapshot()
	assert.Eq(t, snap.InTokens, 1200)
	assert.Eq(t, snap.OutTokens, 300)
	assert.Eq(t, snap.Phase, "wrapping up…")
	formatted := FormatActivity(t0, snap)
	assert.Contains(t, strings.Join(formatted, "\n"), "[00:05] grep \"[REDACTED]\" core/ → 4 matches")
	assert.Contains(t, strings.Join(formatted, "\n"), "steered: focus on core/\\x1b[31m")
	assert.NotContains(t, strings.Join(formatted, "\n"), "\x1b")

	// Overflow past ActivityCap keeps the newest ActivityCap entries.
	for i := range ActivityCap + 25 {
		assert.NoErr(t, log.Append(core.EvToolStarted, map[string]any{
			"call_id": fmt.Sprintf("k%d", i), "tool": "read",
			"args": json.RawMessage(fmt.Sprintf(`{"path":"f%d.go"}`, i)),
		}))
	}
	snap = feed.Snapshot()
	assert.Eq(t, len(snap.Entries), ActivityCap)
	assert.Contains(t, snap.Entries[len(snap.Entries)-1].Text, fmt.Sprintf("f%d.go", ActivityCap+24))
}

func TestActivityFeed_ConcurrentRaceFree(t *testing.T) {
	feed := NewActivityFeed(time.Now(), nil, nil)
	log := feed.WrapEventLog(&memLog{})
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := range 100 {
			_ = log.Append(core.EvToolStarted, map[string]any{"call_id": fmt.Sprintf("c%d", i), "tool": "ls", "args": json.RawMessage(`{"path":"."}`)})
			_ = log.Append(core.EvToolResult, map[string]any{"call_id": fmt.Sprintf("c%d", i), "tool": "ls", "status": "ok", "output": "a\n"})
			_ = log.Append(core.EvUsage, map[string]any{"prompt_tokens": 10, "completion_tokens": 5})
		}
	}()
	go func() {
		defer wg.Done()
		for range 100 {
			_ = feed.Snapshot()
		}
	}()
	wg.Wait()
	assert.Eq(t, feed.Snapshot().InTokens, 1000)
	assert.Eq(t, feed.Snapshot().OutTokens, 500)
}

func TestManager_OutputShowsLiveActivityWhileRunning(t *testing.T) {
	released := make(chan struct{})
	f := &factory{
		prov: &fake.Provider{Turns: []fake.Turn{
			{Calls: []fake.Call{{Name: "ls", Args: `{"path":"."}`}}},
			{Text: "final markdown report", OnEmit: func() { <-released }},
		}},
		opts: func(c *core.SessionConfig) {},
	}
	var feed *ActivityFeed
	m, _ := newManager(t, func(c *Config) {
		c.Subagent = func(spec SubagentSpec) (Subagent, error) {
			feed = spec.Activity
			sub, err := f.build(spec)
			if err != nil {
				return sub, err
			}
			// Wrap the test factory's executor log into spec.Activity too.
			ex := sub.Session.Executor()
			ex.Log = spec.Activity.WrapEventLog(ex.Log)
			return sub, nil
		}
	})
	_, err := m.StartBackground(SubagentRequest{Prompt: "inspect repo", Background: true, By: "owner"})
	assert.NoErr(t, err)

	deadline := time.Now().Add(5 * time.Second)
	for {
		if snap, ok := m.Activity(1); ok && len(snap.Entries) > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("activity feed received no entries while subagent ran")
		}
		time.Sleep(10 * time.Millisecond)
	}
	assert.Eq(t, feed != nil, true)
	out, err := m.Output(1, 0, 4096)
	assert.NoErr(t, err)
	assert.Contains(t, out, "ls .")

	close(released)
	waitIdle(t, m, 5*time.Second)

	// Once finished, Output returns the final report file unchanged.
	out, err = m.Output(1, 0, 4096)
	assert.NoErr(t, err)
	assert.Eq(t, out, "final markdown report")
}

func TestManager_ActiveForegroundListsLiveForegroundOnly(t *testing.T) {
	f := &factory{prov: &fake.Provider{Turns: []fake.Turn{{Block: true}, {Block: true}}}}
	m, _ := subagentManager(t, f)
	_, err := m.StartBackground(SubagentRequest{Prompt: "bg", Background: true, By: "owner"})
	assert.NoErr(t, err)
	assert.Eq(t, len(m.ActiveForeground()), 0)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = m.StartForeground(ctx, SubagentRequest{Prompt: "fg", Mode: ModeEdit, Profile: "go-dev", By: "agent"})
	}()
	deadline := time.Now().Add(5 * time.Second)
	for len(m.ActiveForeground()) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("foreground subagent did not appear in ActiveForeground")
		}
		time.Sleep(5 * time.Millisecond)
	}
	fg := m.ActiveForeground()
	assert.Eq(t, len(fg), 1)
	assert.Eq(t, fg[0].ID, 2)
	assert.Eq(t, fg[0].Mode, ModeEdit)
	assert.Eq(t, fg[0].Profile, "go-dev")
	cancel()
	<-done
	assert.Eq(t, len(m.ActiveForeground()), 0)
}
