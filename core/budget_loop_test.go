package core_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/internal/assert"
	"github.com/jasonli0226/jas-agent/providers"
	"github.com/jasonli0226/jas-agent/providers/fake"
)

func TestRun_ContextFullStops(t *testing.T) {
	r := newRig(t, []fake.Turn{
		{Calls: []fake.Call{{Name: "read", Args: `{"path":"big.txt"}`}}},
		{Text: "never"},
	})
	assert.NoErr(t, os.WriteFile(filepath.Join(r.root, "big.txt"), []byte(strings.Repeat("0123456789\n", 5000)), 0o644))
	r.cfg.Budget = &core.Budget{Window: 1000, ElideAt: core.DefaultElideAt, Keep: core.DefaultKeepToolResults}
	_, err := core.Run(context.Background(), r.cfg)
	assert.Eq(t, exitCode(t, err), core.ExitContextFull)
	assert.Eq(t, len(r.prov.Requests), 1)
	end := lastEnded(t, r.events(t))
	assert.Eq(t, end["status"].(string), "context_full")
}

func TestRun_ElidesAndLogsEvent(t *testing.T) {
	var turns []fake.Turn
	for i := 0; i < 3; i++ {
		turns = append(turns, fake.Turn{Calls: []fake.Call{{Name: "read", Args: `{"path":"big.txt"}`}}, Usage: providers.Usage{PromptTokens: 1}})
	}
	turns = append(turns, fake.Turn{Text: "done"})
	r := newRig(t, turns)
	assert.NoErr(t, os.WriteFile(filepath.Join(r.root, "big.txt"), []byte(strings.Repeat("0123456789\n", 100)), 0o644))
	r.cfg.Budget = &core.Budget{Window: 700, ElideAt: 0.35, Keep: 1} // trigger 245 tokens
	_, err := core.Run(context.Background(), r.cfg)
	assert.NoErr(t, err)
	var ev map[string]any
	for _, e := range r.events(t) {
		if e["type"] == "elided" {
			ev = e
		}
	}
	if ev == nil {
		t.Fatal("no elided event")
	}
	for _, k := range []string{"count", "tokens_before", "tokens_after"} {
		if _, ok := ev[k]; !ok {
			t.Fatalf("missing %s: %v", k, ev)
		}
	}
	last := r.prov.Requests[len(r.prov.Requests)-1].Messages
	var stubs int
	for _, s := range results(last) {
		if strings.HasPrefix(s, "[elided: read big.txt") {
			stubs++
		}
	}
	if stubs == 0 {
		t.Fatal("no stubs sent to provider")
	}
}

func TestRun_HugeSystemPromptStopsBeforeFirstRequest(t *testing.T) {
	r := newRig(t, []fake.Turn{{Text: "never"}})
	r.cfg.System = core.BuildSystem(core.BasePrompt, strings.Repeat("rule\n", 4000))
	r.cfg.Budget = &core.Budget{Window: 2000, ElideAt: core.DefaultElideAt, Keep: core.DefaultKeepToolResults}
	_, err := core.Run(context.Background(), r.cfg)
	assert.Eq(t, exitCode(t, err), core.ExitContextFull)
	assert.Eq(t, len(r.prov.Requests), 0)
}

func TestRun_MaxTokensStopsBeforeRequest(t *testing.T) {
	r := newRig(t, []fake.Turn{
		{Calls: []fake.Call{{Name: "read", Args: `{"path":"a.txt"}`}}, Usage: providers.Usage{PromptTokens: 900, CompletionTokens: 50}},
		{Text: "never"},
	})
	assert.NoErr(t, os.WriteFile(filepath.Join(r.root, "a.txt"), []byte("hello\n"), 0o644))
	r.cfg.MaxOutput = 100
	r.cfg.Tokens = core.NewTokenPool("run", 1000, nil)
	_, err := core.Run(context.Background(), r.cfg)
	assert.Eq(t, exitCode(t, err), core.ExitBudget)
	assert.Eq(t, len(r.prov.Requests), 1)
	evs := r.events(t)
	assert.Eq(t, count(evs, "tool_result"), 1)
	var stop map[string]any
	for _, e := range evs {
		if e["type"] == "budget_stop" {
			stop = e
		}
	}
	if stop == nil {
		t.Fatal("no budget_stop event")
	}
	assert.Eq(t, stop["reason"], any("tokens"))
	end := lastEnded(t, evs)
	assert.Eq(t, end["status"], any("budget_exceeded"))
	assert.Eq(t, end["reason"], any("tokens"))
	assert.Eq(t, end["exit_code"], any(float64(core.ExitBudget)))
}

// elideRig reads big.txt on every turn but the last, under a budget that
// elides after each read once one result is old enough.
func elideRig(t *testing.T, reads int) *rig {
	t.Helper()
	var turns []fake.Turn
	for i := 0; i < reads; i++ {
		turns = append(turns, fake.Turn{Calls: []fake.Call{{Name: "read", Args: `{"path":"big.txt"}`}}, Usage: providers.Usage{PromptTokens: 1}})
	}
	turns = append(turns, fake.Turn{Text: "done"})
	r := newRig(t, turns)
	assert.NoErr(t, os.WriteFile(filepath.Join(r.root, "big.txt"), []byte(strings.Repeat("0123456789\n", 100)), 0o644))
	r.cfg.Budget = &core.Budget{Window: 4000, ElideAt: 0.05, Keep: 1}
	return r
}

// typeBefore is the type of the last "elided" or "usage" event before the
// first event of type typ.
func typeBefore(evs []map[string]any, typ string) string {
	prev := ""
	for _, e := range evs {
		switch e["type"] {
		case typ:
			return prev
		case "elided", "usage":
			prev = e["type"].(string)
		}
	}
	return ""
}

// An elision pass rewrites the cached prompt prefix, so one right before a
// wrap-up made that last request miss the cache (#335).
func TestRun_NoElisionBeforeTurnCapWrapUp(t *testing.T) {
	r := elideRig(t, 3)
	r.cfg.MaxTurns, r.cfg.WrapUp = 4, true
	_, err := core.Run(context.Background(), r.cfg)
	assert.NoErr(t, err)
	evs := r.events(t)
	assert.Eq(t, len(eventsOf(evs, "wrap_up")), 1)
	assert.Eq(t, typeBefore(evs, "wrap_up"), "usage")
}

// Without a wrap-up next, the same history elides before the last request.
func TestRun_ElidesBeforeLastOrdinaryRequest(t *testing.T) {
	r := elideRig(t, 3)
	_, err := core.Run(context.Background(), r.cfg)
	assert.NoErr(t, err)
	usages, elidedAfter := 0, -1
	for _, e := range r.events(t) {
		switch e["type"] {
		case "usage":
			usages++
		case "elided":
			elidedAfter = usages
		}
	}
	assert.Eq(t, usages, 4)
	assert.Eq(t, elidedAfter, 3)
}

// Past half the window the elision still runs before a wrap-up, so the
// wrap-up never trips compaction or the context-full stop.
func TestRun_ElidesBeforeWrapUpWhenFull(t *testing.T) {
	r := elideRig(t, 3)
	r.cfg.Budget.Window = 800
	r.cfg.MaxTurns, r.cfg.WrapUp = 4, true
	_, err := core.Run(context.Background(), r.cfg)
	assert.NoErr(t, err)
	assert.Eq(t, typeBefore(r.events(t), "wrap_up"), "elided")
}

// Reading the same files over and over while each pass elides them gets
// the re-read note once ten reads have returned an elided result (#487).
func TestRun_RereadOfElidedResultsNoted(t *testing.T) {
	const files, rounds = 4, 4
	var turns []fake.Turn
	for i := 0; i < files*rounds; i++ {
		args := fmt.Sprintf(`{"path":"f%d.txt"}`, i%files)
		turns = append(turns, fake.Turn{Calls: []fake.Call{{Name: "read", Args: args}}, Usage: providers.Usage{PromptTokens: 1}})
	}
	turns = append(turns, fake.Turn{Text: "done"})
	r := newRig(t, turns)
	for i := 0; i < files; i++ {
		body := strings.Repeat(fmt.Sprintf("file %d\n", i), 150)
		assert.NoErr(t, os.WriteFile(filepath.Join(r.root, fmt.Sprintf("f%d.txt", i)), []byte(body), 0o644))
	}
	r.cfg.Budget = &core.Budget{Window: 700, ElideAt: 0.35, Keep: 1}
	r.cfg.LoopStop, r.cfg.MaxTurns = true, 2*files*rounds
	_, err := core.Run(context.Background(), r.cfg)
	assert.NoErr(t, err)
	notes := eventsOf(r.events(t), "loop_note")
	if len(notes) != 1 {
		t.Fatalf("loop_note events = %v, want one", notes)
	}
	assert.Eq(t, notes[0]["kind"], "reread")
	assert.Eq(t, notes[0]["count"].(float64), 10)
}
