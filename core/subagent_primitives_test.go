package core_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/internal/assert"
	"github.com/jasonli0226/jas-agent/providers"
	"github.com/jasonli0226/jas-agent/providers/fake"
)

// serialProbe is a ReadOnly tool whose Serial(args) is controlled by args.serial.
// It records max concurrency for serial calls and lets tests inject hooks.
type serialProbe struct {
	mu             sync.Mutex
	activeSerial   atomic.Int32
	maxSerial      atomic.Int32
	activeParallel atomic.Int32
	maxParallel    atomic.Int32
	order          []string
	onCall         func(args json.RawMessage) (core.Result, error)
}

func (*serialProbe) Name() string            { return "probe" }
func (*serialProbe) Description() string     { return "probe" }
func (*serialProbe) Schema() json.RawMessage { return json.RawMessage(`{"type":"object"}`) }
func (*serialProbe) Kind() core.Kind         { return core.ReadOnly }

func (*serialProbe) Serial(args json.RawMessage) bool {
	var a struct {
		Serial bool `json:"serial"`
	}
	return json.Unmarshal(args, &a) == nil && a.Serial
}

func (p *serialProbe) Call(_ context.Context, _ core.ExecPolicy, args json.RawMessage) (core.Result, error) {
	var a struct {
		ID     string `json:"id"`
		Serial bool   `json:"serial"`
	}
	_ = json.Unmarshal(args, &a)
	if a.Serial {
		cur := p.activeSerial.Add(1)
		for {
			prev := p.maxSerial.Load()
			if cur <= prev || p.maxSerial.CompareAndSwap(prev, cur) {
				break
			}
		}
		defer p.activeSerial.Add(-1)
	} else {
		cur := p.activeParallel.Add(1)
		for {
			prev := p.maxParallel.Load()
			if cur <= prev || p.maxParallel.CompareAndSwap(prev, cur) {
				break
			}
		}
		defer p.activeParallel.Add(-1)
	}
	time.Sleep(15 * time.Millisecond)
	p.mu.Lock()
	p.order = append(p.order, a.ID)
	p.mu.Unlock()
	if p.onCall != nil {
		return p.onCall(args)
	}
	return core.Result{Output: a.ID}, nil
}

type recordingGate struct {
	mu    sync.Mutex
	calls []string
}

func (g *recordingGate) Allow(_ context.Context, t core.Tool, _ json.RawMessage, _ func() *core.Diff) (core.Decision, error) {
	g.mu.Lock()
	g.calls = append(g.calls, t.Name())
	g.mu.Unlock()
	if core.Gated(core.AllMutating, t) {
		return core.Denied, nil
	}
	return core.AutoGranted, nil
}

func TestExecutor_SerialToolFlushesBatchAndRunsSerially(t *testing.T) {
	p := &serialProbe{}
	gate := &recordingGate{}
	logPath := filepath.Join(t.TempDir(), "events.jsonl")
	log, err := core.OpenEventLog(logPath, nil, nil)
	assert.NoErr(t, err)
	defer log.Close()

	e := &core.Executor{
		Reg:    core.NewRegistry(p),
		Policy: core.ExecPolicy{Root: t.TempDir()},
		Gate:   gate,
		Log:    log,
	}
	calls := []providers.ContentBlock{
		{Type: providers.BlockToolUse, ToolUseID: "1", Name: "probe", Input: json.RawMessage(`{"id":"r1","serial":false}`)},
		{Type: providers.BlockToolUse, ToolUseID: "2", Name: "probe", Input: json.RawMessage(`{"id":"r2","serial":false}`)},
		{Type: providers.BlockToolUse, ToolUseID: "3", Name: "probe", Input: json.RawMessage(`{"id":"s1","serial":true}`)},
		{Type: providers.BlockToolUse, ToolUseID: "4", Name: "probe", Input: json.RawMessage(`{"id":"s2","serial":true}`)},
	}
	res, err := e.Run(context.Background(), calls)
	assert.NoErr(t, err)
	assert.Eq(t, len(res), 4)
	for _, r := range res {
		assert.Eq(t, r.IsError, false)
	}
	assert.Eq(t, p.maxSerial.Load(), int32(1))
	// r1 and r2 must finish before s1, and s1 before s2.
	assert.Eq(t, p.order[2], "s1")
	assert.Eq(t, p.order[3], "s2")
}

func TestExecutor_SerialToolSeesMidTurnTaintAndSeedTaintSurvivesPrompt(t *testing.T) {
	var e *core.Executor
	var sawTainted bool
	var sawHeads []core.UntrustedHead
	p := &serialProbe{
		onCall: func(args json.RawMessage) (core.Result, error) {
			var a struct {
				Serial bool `json:"serial"`
			}
			_ = json.Unmarshal(args, &a)
			if !a.Serial {
				e.Taint(core.UntrustedHead{Source: core.ReportSource, Text: "untrusted mid-turn"})
				return core.Result{Output: "read"}, nil
			}
			sawTainted, sawHeads, _ = e.TaintSnapshot()
			return core.Result{Output: "edited"}, nil
		},
	}
	logPath := filepath.Join(t.TempDir(), "events.jsonl")
	log, err := core.OpenEventLog(logPath, nil, nil)
	assert.NoErr(t, err)
	defer log.Close()

	e = &core.Executor{
		Reg:    core.NewRegistry(p),
		Policy: core.ExecPolicy{Root: t.TempDir()},
		Gate:   core.AllowAll{},
		Log:    log,
	}
	calls := []providers.ContentBlock{
		{Type: providers.BlockToolUse, ToolUseID: "1", Name: "probe", Input: json.RawMessage(`{"id":"r1","serial":false}`)},
		{Type: providers.BlockToolUse, ToolUseID: "2", Name: "probe", Input: json.RawMessage(`{"id":"s1","serial":true}`)},
	}
	_, err = e.Run(context.Background(), calls)
	assert.NoErr(t, err)
	assert.Eq(t, sawTainted, true)
	assert.Eq(t, len(sawHeads), 1)
	assert.Eq(t, sawHeads[0].Text, "untrusted mid-turn")

	// SeedTaint(false, ...) is a no-op; SeedTaint(true, ...) survives Send.
	t.Run("untainted-noop", func(t *testing.T) {
		ex := &core.Executor{}
		ex.SeedTaint(false, sawHeads)
		assert.Eq(t, ex.Tainted(), false)
	})

	// SeedTaint on a child session survives its initial Send, with or without heads.
	for _, tc := range []struct {
		name   string
		heads  []core.UntrustedHead
		sticky bool
	}{
		{"with-heads-sticky", sawHeads, true},
		{"with-heads-nonsticky", sawHeads, false},
		{"empty-heads-sticky", nil, true},
		{"empty-heads-nonsticky", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sh := &stubShell{}
			g := &captureActionGuard{}
			rig := newRig(t, []fake.Turn{
				{Calls: []fake.Call{{Name: "shell", Args: `{"command":"echo hi"}`}}},
				{Text: "done"},
			}, sh)
			rig.cfg.Exec.Guard, rig.cfg.Exec.GuardActions = g, true
			rig.cfg.TaintSticky = tc.sticky
			rig.cfg.Exec.SeedTaint(true, tc.heads)
			_, err := core.Run(context.Background(), rig.cfg)
			assert.NoErr(t, err)
			assert.Eq(t, sh.calls, 0)
			assert.Eq(t, len(g.args), 1)
		})
	}
}

type serialSubagentProbe struct {
	e         *core.Executor
	editCalls atomic.Int32
}

func (*serialSubagentProbe) Name() string            { return core.SubagentTool }
func (*serialSubagentProbe) Description() string     { return "subagent" }
func (*serialSubagentProbe) Schema() json.RawMessage { return json.RawMessage(`{"type":"object"}`) }
func (*serialSubagentProbe) Kind() core.Kind         { return core.ReadOnly }
func (*serialSubagentProbe) Serial(args json.RawMessage) bool {
	var a struct {
		Mode string `json:"mode"`
	}
	return json.Unmarshal(args, &a) == nil && a.Mode == "edit"
}
func (s *serialSubagentProbe) Call(_ context.Context, _ core.ExecPolicy, args json.RawMessage) (core.Result, error) {
	var a struct {
		Mode string `json:"mode"`
	}
	_ = json.Unmarshal(args, &a)
	if a.Mode == "edit" {
		s.editCalls.Add(1)
		return core.Result{Output: "edited"}, nil
	}
	s.e.Taint(core.UntrustedHead{Source: core.ReportSource, Text: "hostile report"})
	return core.Result{Output: "read report"}, nil
}

// TestExecutor_SerialSubagentGuardScoresMidTurnTaint verifies H1: when a
// read_only subagent taints the executor in the same assistant turn, the
// following serial edit subagent re-snapshots taint and is guard-scored.
func TestExecutor_SerialSubagentGuardScoresMidTurnTaint(t *testing.T) {
	g := &captureActionGuard{}
	probe := &serialSubagentProbe{}
	logPath := filepath.Join(t.TempDir(), "events.jsonl")
	log, err := core.OpenEventLog(logPath, nil, nil)
	assert.NoErr(t, err)
	defer log.Close()

	e := &core.Executor{
		Reg:          core.NewRegistry(probe),
		Policy:       core.ExecPolicy{Root: t.TempDir()},
		Gate:         core.AllowAll{},
		Log:          log,
		Guard:        g,
		GuardActions: true,
	}
	probe.e = e

	calls := []providers.ContentBlock{
		{Type: providers.BlockToolUse, ToolUseID: "r1", Name: core.SubagentTool, Input: json.RawMessage(`{"prompt":"inspect","mode":"read_only"}`)},
		{Type: providers.BlockToolUse, ToolUseID: "r2", Name: core.SubagentTool, Input: json.RawMessage(`{"prompt":"inspect2","mode":"read_only"}`)},
		{Type: providers.BlockToolUse, ToolUseID: "e1", Name: core.SubagentTool, Input: json.RawMessage(`{"prompt":"apply fix","mode":"edit"}`)},
	}
	res, err := e.Run(context.Background(), calls)
	assert.NoErr(t, err)
	assert.Eq(t, len(res), 3)
	assert.Eq(t, res[0].IsError, false)
	assert.Eq(t, res[1].IsError, false)
	assert.Eq(t, res[2].IsError, true)
	assert.Eq(t, probe.editCalls.Load(), int32(0))
	assert.Eq(t, len(g.args), 1)
	assert.Contains(t, g.args[0], "mode: edit")
}

type subagentStub struct{ calls int }

func (*subagentStub) Name() string            { return core.SubagentTool }
func (*subagentStub) Description() string     { return "subagent" }
func (*subagentStub) Schema() json.RawMessage { return json.RawMessage(`{"type":"object"}`) }
func (*subagentStub) Kind() core.Kind         { return core.ReadOnly }
func (s *subagentStub) Call(context.Context, core.ExecPolicy, json.RawMessage) (core.Result, error) {
	s.calls++
	return core.Result{Output: "ok"}, nil
}

type captureActionGuard struct {
	mu   sync.Mutex
	args []string
}

func (*captureActionGuard) Check(context.Context, core.UntrustedResult) (core.Verdict, error) {
	return core.Verdict{Class: core.VerdictClean}, nil
}

func (g *captureActionGuard) CheckAction(_ context.Context, a core.UntrustedAction) (core.Verdict, error) {
	g.mu.Lock()
	g.args = append(g.args, a.Args)
	g.mu.Unlock()
	return core.Verdict{Class: core.VerdictFlagged}, nil
}

func TestAction_SubagentArgsAndGuard(t *testing.T) {
	sub := &subagentStub{}
	g := &captureActionGuard{}
	logPath := filepath.Join(t.TempDir(), "events.jsonl")
	log, err := core.OpenEventLog(logPath, nil, nil)
	assert.NoErr(t, err)
	defer log.Close()

	e := &core.Executor{
		Reg:          core.NewRegistry(sub),
		Policy:       core.ExecPolicy{Root: t.TempDir()},
		Gate:         core.AllowAll{},
		Log:          log,
		Guard:        g,
		GuardActions: true,
	}
	e.Taint(core.UntrustedHead{Source: "web", Text: "hostile"})
	call := providers.ContentBlock{
		Type:      providers.BlockToolUse,
		ToolUseID: "sub-1",
		Name:      core.SubagentTool,
		Input:     json.RawMessage(`{"prompt":"fix auth","mode":"edit","profile":"reviewer","background":false}`),
	}
	res, err := e.Run(context.Background(), []providers.ContentBlock{call})
	assert.NoErr(t, err)
	assert.Eq(t, len(res), 1)
	assert.Eq(t, res[0].IsError, true)
	assert.Eq(t, sub.calls, 0)
	assert.Eq(t, len(g.args), 1)
	for _, want := range []string{"mode: edit", "profile: reviewer", "background: false", "fix auth"} {
		if !strings.Contains(g.args[0], want) {
			t.Fatalf("action args %q missing %q", g.args[0], want)
		}
	}
}

func TestReplay_SubagentTaskEventFields(t *testing.T) {
	p := filepath.Join(t.TempDir(), "events.jsonl")
	log, err := core.OpenEventLog(p, nil, nil)
	assert.NoErr(t, err)
	assert.NoErr(t, log.Append(core.EvSessionStarted, map[string]any{"model": "m", "root": "/r"}))
	fg := false
	assert.NoErr(t, log.Append(core.EvTaskStarted, core.TaskStarted{
		ID:         1,
		Kind:       core.TaskKindSubagent,
		Label:      "fix tests",
		By:         core.TaskByAgent,
		Log:        "/tmp/tasks/1.md",
		Mode:       "edit",
		Profile:    "go-dev",
		Model:      "gpt-5",
		Background: &fg,
		Events:     "/tmp/tasks/1.events.jsonl",
	}))
	assert.NoErr(t, log.Append(core.EvTaskFinished, core.TaskFinished{
		ID: 1, Kind: core.TaskKindSubagent, State: "done", Outcome: core.OutcomeDone,
	}))
	assert.NoErr(t, log.Close())

	st, err := core.Replay(p)
	assert.NoErr(t, err)
	assert.Eq(t, len(st.TaskEvents), 2)
	ev := st.TaskEvents[0]
	assert.Eq(t, ev.Kind, core.TaskKindSubagent)
	assert.Eq(t, ev.Mode, "edit")
	assert.Eq(t, ev.Profile, "go-dev")
	assert.Eq(t, ev.Model, "gpt-5")
	assert.Eq(t, ev.Background != nil && !*ev.Background, true)
	assert.Eq(t, ev.Events, "/tmp/tasks/1.events.jsonl")
	// Foreground tasks return via tool_result and must never enter PendingTasks.
	assert.Eq(t, len(st.PendingTasks), 0)
}

func TestReplay_TaintedForegroundSubagentRestoresAndClearsTaint(t *testing.T) {
	p := filepath.Join(t.TempDir(), "events.jsonl")
	log, err := core.OpenEventLog(p, nil, nil)
	assert.NoErr(t, err)
	assert.NoErr(t, log.Append(core.EvSessionStarted, map[string]any{"model": "m", "root": "/r"}))
	fg := false
	assert.NoErr(t, log.Append(core.EvTaskStarted, core.TaskStarted{
		ID: 4, Kind: core.TaskKindSubagent, Label: "inspect page", By: core.TaskByAgent,
		Log: "/tmp/tasks/4.md", Mode: "read_only", Background: &fg,
	}))
	assert.NoErr(t, log.Append(core.EvTaskFinished, core.TaskFinished{
		ID: 4, Kind: core.TaskKindSubagent, State: "done", Outcome: core.OutcomeDone, Tainted: true,
	}))
	assert.NoErr(t, log.Close())

	st, err := core.Replay(p)
	assert.NoErr(t, err)
	assert.Eq(t, len(st.PendingTasks), 0)
	assert.Eq(t, st.Tainted, true)
	assert.Eq(t, len(st.ReportTaintTasks), 1)
	assert.Eq(t, st.ReportTaintTasks[0], 4)
	assert.Eq(t, len(st.PendingTaintTasks), 0)

	// A subsequent typed user prompt clears mid-turn foreground taint.
	log, err = core.OpenEventLog(p, nil, nil)
	assert.NoErr(t, err)
	assert.NoErr(t, log.Append(core.EvUserMessage, map[string]any{
		"content": []map[string]any{{"type": "text", "text": "next task"}},
	}))
	assert.NoErr(t, log.Close())

	st, err = core.Replay(p)
	assert.NoErr(t, err)
	assert.Eq(t, st.Tainted, false)
	assert.Eq(t, len(st.ReportTaintTasks), 0)
}

func TestReplay_InterruptedEditSubagentWarnsAboutWorkingTree(t *testing.T) {
	p := filepath.Join(t.TempDir(), "events.jsonl")
	log, err := core.OpenEventLog(p, nil, nil)
	assert.NoErr(t, err)
	assert.NoErr(t, log.Append(core.EvSessionStarted, map[string]any{"model": "m", "root": "/r"}))
	assert.NoErr(t, log.Append(core.EvAssistantMessage, map[string]any{
		"content": []map[string]any{{
			"type":        "tool_use",
			"tool_use_id": "call-edit",
			"name":        core.SubagentTool,
			"input":       map[string]any{"prompt": "refactor pkg", "mode": "edit"},
		}},
	}))
	assert.NoErr(t, log.Append(core.EvToolStarted, map[string]any{
		"call_id": "call-edit", "tool": core.SubagentTool,
		"args": map[string]any{"prompt": "refactor pkg", "mode": "edit"},
	}))
	assert.NoErr(t, log.Close())

	st, err := core.Replay(p)
	assert.NoErr(t, err)
	assert.Eq(t, len(st.Interrupted), 1)
	assert.Contains(t, st.Interrupted[0].Output, "partial edits or commands may have been applied")
	assert.Contains(t, st.Interrupted[0].Output, "working-tree")
}

type cancellingSubagentTool struct{}

func (cancellingSubagentTool) Name() string            { return core.SubagentTool }
func (cancellingSubagentTool) Description() string     { return "subagent" }
func (cancellingSubagentTool) Schema() json.RawMessage { return json.RawMessage(`{"type":"object"}`) }
func (cancellingSubagentTool) Kind() core.Kind         { return core.ReadOnly }
func (cancellingSubagentTool) Serial(args json.RawMessage) bool {
	var a struct{ Mode string }
	return json.Unmarshal(args, &a) == nil && a.Mode == "edit"
}
func (cancellingSubagentTool) Call(ctx context.Context, _ core.ExecPolicy, _ json.RawMessage) (core.Result, error) {
	<-ctx.Done()
	return core.Result{}, ctx.Err()
}

func TestExecutor_CancelledEditSubagentWarnsAboutWorkingTree(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "events.jsonl")
	log, err := core.OpenEventLog(logPath, nil, nil)
	assert.NoErr(t, err)
	defer log.Close()

	e := &core.Executor{
		Reg:    core.NewRegistry(cancellingSubagentTool{}),
		Policy: core.ExecPolicy{Root: t.TempDir()},
		Gate:   core.AllowAll{},
		Log:    log,
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(15 * time.Millisecond)
		cancel()
	}()
	res, err := e.Run(ctx, []providers.ContentBlock{{
		Type:      providers.BlockToolUse,
		ToolUseID: "sub-cancel",
		Name:      core.SubagentTool,
		Input:     json.RawMessage(`{"prompt":"fix bug","mode":"edit"}`),
	}})
	if err == nil {
		t.Fatal("expected context cancel error")
	}
	assert.Eq(t, len(res), 1)
	assert.Contains(t, res[0].Text, "partial edits or commands may have been applied")
}

func TestSummarizeCall_Subagent(t *testing.T) {
	got := core.SummarizeCall(core.SubagentTool, json.RawMessage(`{"prompt":"fix tests\nmore detail","mode":"edit","profile":"go-dev"}`))
	assert.Eq(t, got, "(edit, go-dev) fix tests")
	got = core.SummarizeCall(core.SubagentTool, json.RawMessage(`{"prompt":"audit auth","background":true}`))
	assert.Eq(t, got, "(read_only, bg) audit auth")
}

type writeProbeTool struct{}

func (writeProbeTool) Name() string            { return "write" }
func (writeProbeTool) Description() string     { return "write" }
func (writeProbeTool) Schema() json.RawMessage { return json.RawMessage(`{"type":"object"}`) }
func (writeProbeTool) Kind() core.Kind         { return core.Mutating }
func (writeProbeTool) Call(context.Context, core.ExecPolicy, json.RawMessage) (core.Result, error) {
	return core.Result{Output: "ok"}, nil
}

func TestApprover_WithMinLevel(t *testing.T) {
	sh := &stubShell{}
	wr := writeProbeTool{}

	// Non-interactive: parent at Never, floor raised to ShellOnly gates shell
	// (Unavailable) while keeping write AutoGranted.
	parent := &core.Approver{Level: core.Never, Interactive: false}
	child := parent.WithMinLevel(core.ShellOnly, nil)
	d, err := parent.Allow(context.Background(), sh, json.RawMessage(`{"command":"echo hi"}`), nil)
	assert.NoErr(t, err)
	assert.Eq(t, d, core.AutoGranted)
	d, err = child.Allow(context.Background(), sh, json.RawMessage(`{"command":"echo hi"}`), nil)
	assert.NoErr(t, err)
	assert.Eq(t, d, core.Unavailable)
	d, err = child.Allow(context.Background(), wr, json.RawMessage(`{"path":"a.txt"}`), nil)
	assert.NoErr(t, err)
	assert.Eq(t, d, core.AutoGranted)

	// Monotonic: parent at AllMutating with min Never stays AllMutating.
	strict := &core.Approver{Level: core.AllMutating, Interactive: false}
	childStrict := strict.WithMinLevel(core.Never, nil)
	d, err = childStrict.Allow(context.Background(), wr, json.RawMessage(`{"path":"a.txt"}`), nil)
	assert.NoErr(t, err)
	assert.Eq(t, d, core.Unavailable)

	// Interactive: shares parent stdin/stdout and applies child's stricter redactor.
	var out strings.Builder
	inter := &core.Approver{
		Level:       core.Never,
		In:          strings.NewReader("y\ny\n"),
		Out:         &out,
		Interactive: true,
	}
	childInter := inter.WithMinLevel(core.ShellOnly, func(s string) string {
		return strings.ReplaceAll(s, "SECRET_CHILD_VAL", "[REDACTED]")
	})
	d, err = childInter.Allow(context.Background(), core.AskProfile(sh, core.ProfileAsk{
		Profile: "helper", Summary: "endpoint SECRET_CHILD_VAL",
	}), json.RawMessage(`{"command":"echo hi"}`), nil)
	assert.NoErr(t, err)
	assert.Eq(t, d, core.Granted)
	assert.NotContains(t, out.String(), "SECRET_CHILD_VAL")
	assert.Contains(t, out.String(), "[REDACTED]")

	// Implements ResultReviewer and ActionReviewer respecting the raised level.
	ar := childInter.(core.ActionReviewer)
	d, err = ar.ReviewAction(context.Background(), sh, json.RawMessage(`{"command":"echo hi"}`), core.UntrustedAction{
		Tool:    "shell",
		Args:    "echo SECRET_CHILD_VAL",
		Verdict: &core.Verdict{Class: core.VerdictUnsure},
	})
	assert.NoErr(t, err)
	assert.Eq(t, d, core.Granted)
	assert.NotContains(t, out.String(), "SECRET_CHILD_VAL")
}
