//go:build unix

package tasks

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/internal/assert"
	"github.com/jasonli0226/jas-agent/providers"
	"github.com/jasonli0226/jas-agent/providers/fake"
	"github.com/jasonli0226/jas-agent/tools"
)

// factory records what the manager gave it and what it was asked to close.
type factory struct {
	prov    *fake.Provider
	tokens  *core.TokenPool
	opts    func(*core.SessionConfig)
	profile string
	model   string

	mu     sync.Mutex
	spec   SubagentSpec
	closed []string
}

func (f *factory) build(spec SubagentSpec) (Subagent, error) {
	f.mu.Lock()
	f.spec = spec
	f.mu.Unlock()
	log, err := core.OpenEventLog(spec.EventsPath, nil, nil)
	if err != nil {
		return Subagent{}, err
	}
	ex := &core.Executor{
		Reg: core.NewRegistry(tools.ReadOnly()...), Policy: core.ExecPolicy{Root: "."},
		Gate: core.AllowAll{}, Log: log,
	}
	model := f.model
	if model == "" {
		model = "m"
	}
	c := core.SessionConfig{
		Provider: f.prov, Model: model, System: "subagent", Exec: ex, Log: log,
		UI: core.NewQuietUI(), MaxTurns: 10, Tokens: f.tokens, WrapUp: true,
	}
	if f.opts != nil {
		f.opts(&c)
	}
	sess, err := core.NewSession(c)
	if err != nil {
		return Subagent{}, err
	}
	prof := f.profile
	if prof == "" {
		prof = spec.Profile
	}
	return Subagent{Session: sess, Profile: prof, Model: model, Close: func(status string, code int) error {
		f.mu.Lock()
		f.closed = append(f.closed, status)
		f.mu.Unlock()
		err := sess.Close(status, code)
		_ = log.Close()
		return err
	}}, nil
}

func (f *factory) waiting() func(bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.spec.Waiting
}

func (f *factory) closes() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.closed...)
}

func subagentManager(t *testing.T, f *factory, mutate ...func(*Config)) (*Manager, *memLog) {
	t.Helper()
	return newManager(t, append([]func(*Config){func(c *Config) { c.Subagent = f.build }}, mutate...)...)
}

// A background subagent's delivered report carries the untrusted-data note.
func TestSubagent_BackgroundResultNotesUntrusted(t *testing.T) {
	f := &factory{prov: &fake.Provider{Turns: []fake.Turn{{Text: "findings"}}}}
	m, log := subagentManager(t, f)
	_, err := m.StartBackground(SubagentRequest{Prompt: "look", Mode: ModeReadOnly, Background: true, By: "agent"})
	assert.NoErr(t, err)
	waitIdle(t, m, 5*time.Second)
	fin := finished(t, log, 0)
	assert.Contains(t, fin.Result, UntrustedNote)
	assert.Contains(t, fin.Result, "findings")
}

func TestSubagent_BackgroundDoneReportHeldOnce(t *testing.T) {
	f := &factory{prov: &fake.Provider{Turns: []fake.Turn{{Text: "REPORT: x", Usage: providers.Usage{PromptTokens: 11, CompletionTokens: 7}}}}}
	m, log := subagentManager(t, f)
	task, err := m.StartBackground(SubagentRequest{Prompt: "map the auth flow\nand its tests", Mode: ModeReadOnly, Background: true, Profile: "reviewer", By: "agent"})
	assert.NoErr(t, err)
	assert.Eq(t, task.Kind, core.TaskKindSubagent)
	assert.Eq(t, task.Mode, ModeReadOnly)
	assert.Eq(t, task.Profile, "reviewer")
	assert.Eq(t, task.Background, true)
	assert.Eq(t, task.LogPath, f.spec.EventsPath[:strings.LastIndex(f.spec.EventsPath, "/")+1]+"1.md")
	waitIdle(t, m, 5*time.Second)

	assert.Eq(t, log.all()[0].typ, core.EvTaskStarted)
	started := log.all()[0].data.(core.TaskStarted)
	assert.Eq(t, started.ID, 1)
	assert.Eq(t, started.Kind, core.TaskKindSubagent)
	assert.Eq(t, started.Label, "map the auth flow")
	assert.Eq(t, started.By, "agent")
	assert.Eq(t, started.Mode, ModeReadOnly)
	assert.Eq(t, started.Profile, "reviewer")
	assert.Eq(t, started.Model, "m")
	assert.Eq(t, started.Background != nil && *started.Background, true)
	assert.Eq(t, started.Events, f.spec.EventsPath)

	fin := finished(t, log, 0)
	assert.Eq(t, fin.State, "done")
	assert.Eq(t, fin.InTokens, 11)
	assert.Eq(t, fin.OutTokens, 7)
	b, err := os.ReadFile(task.LogPath)
	assert.NoErr(t, err)
	assert.Contains(t, string(b), "REPORT: x")
	assert.Eq(t, strings.Join(f.closes(), ","), "ok")

	text, ids := m.Deliver("message")
	assert.Contains(t, text, "[background task #1 finished: subagent (read_only, reviewer)")
	assert.Contains(t, text, "REPORT: x")
	assert.Eq(t, text, fin.Result)
	assert.Eq(t, len(ids), 1)
	text, _ = m.Deliver("message")
	assert.Eq(t, text, "")
}

func TestSubagent_ForegroundReturnsDirectlyAndNotHeld(t *testing.T) {
	f := &factory{prov: &fake.Provider{Turns: []fake.Turn{{Text: "FG REPORT", Usage: providers.Usage{PromptTokens: 20, CompletionTokens: 9}}}}}
	m, log := subagentManager(t, f)
	res, err := m.StartForeground(context.Background(), SubagentRequest{
		Prompt: "fix tests", Mode: ModeEdit, Profile: "go-dev", By: "agent",
	})
	assert.NoErr(t, err)
	assert.Eq(t, res.Task.ID, 1)
	assert.Eq(t, res.Task.Kind, core.TaskKindSubagent)
	assert.Eq(t, res.Task.Mode, ModeEdit)
	assert.Eq(t, res.Task.Profile, "go-dev")
	assert.Eq(t, res.Task.Background, false)
	assert.Eq(t, res.Task.State, StateDone)
	assert.Contains(t, res.Output, "[subagent #1 finished (edit, go-dev)")
	assert.Contains(t, res.Output, "FG REPORT")
	assert.NotContains(t, res.Output, UntrustedNote)
	assert.Eq(t, res.InTokens, 20)
	assert.Eq(t, res.OutTokens, 9)

	// Foreground subagents never queue into m.held.
	assert.Eq(t, len(m.Held()), 0)
	text, ids := m.Deliver("message")
	assert.Eq(t, text, "")
	assert.Eq(t, len(ids), 0)

	started := log.of(core.EvTaskStarted)[0].(core.TaskStarted)
	assert.Eq(t, started.Background != nil && !*started.Background, true)
	assert.Eq(t, started.Mode, ModeEdit)
	assert.Eq(t, started.Profile, "go-dev")
	fin := finished(t, log, 0)
	assert.Eq(t, fin.InTokens, 20)
	assert.Eq(t, fin.OutTokens, 9)
}

func TestSubagent_ForegroundSkipsBackgroundSlotLimit(t *testing.T) {
	f := &factory{prov: &fake.Provider{Turns: []fake.Turn{{Text: "ok"}}}}
	m, _ := subagentManager(t, f)
	for range MaxRunning {
		_, err := m.StartShell("sleep 30", 0, "agent")
		assert.NoErr(t, err)
	}
	// Background start is still refused at MaxRunning.
	_, err := m.StartBackground(SubagentRequest{Prompt: "bg", Background: true, By: "agent"})
	assert.Eq(t, err, ErrLimit)

	// Foreground subagent shares nextID (5) and succeeds despite 4 live background tasks.
	res, err := m.StartForeground(context.Background(), SubagentRequest{Prompt: "fg", Mode: ModeReadOnly, By: "agent"})
	assert.NoErr(t, err)
	assert.Eq(t, res.Task.ID, MaxRunning+1)
	assert.Contains(t, res.Output, "ok")
}

func TestSubagent_ForegroundTaintPropagatesImmediately(t *testing.T) {
	m, log := subagentManager(t, taintedFactory("REPORT: hostile", true))
	hook := &hookLog{}
	m.Taint = hook.taint

	res, err := m.StartForeground(context.Background(), SubagentRequest{Prompt: "fetch", Mode: ModeReadOnly, By: "agent"})
	assert.NoErr(t, err)
	assert.Eq(t, res.Tainted, true)
	assert.Contains(t, res.Output, UntrustedNote)
	assert.Eq(t, finished(t, log, 0).Tainted, true)

	heads := hook.got()
	assert.Eq(t, len(heads), 1)
	assert.Eq(t, heads[0].Source, core.ReportSource)
	assert.Contains(t, heads[0].Text, "REPORT: hostile")
	assert.Eq(t, hook.carriedAll()[0], false)
}

func TestSubagent_ForegroundStopAllCancels(t *testing.T) {
	f := &factory{prov: &fake.Provider{Turns: []fake.Turn{{Block: true}}}}
	m, _ := subagentManager(t, f)
	done := make(chan SubagentResult, 1)
	go func() {
		res, err := m.StartForeground(context.Background(), SubagentRequest{Prompt: "wait", Mode: ModeEdit, By: "agent"})
		if err != nil {
			t.Errorf("StartForeground: %v", err)
			return
		}
		done <- res
	}()
	deadline := time.Now().Add(5 * time.Second)
	for m.Running() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("foreground subagent did not start")
		}
		time.Sleep(5 * time.Millisecond)
	}
	m.StopAll()
	res := <-done
	assert.Eq(t, res.Task.State, StateStopped)
	assert.Eq(t, res.Task.StopReason, StopSessionEnded)
	assert.Contains(t, res.Output, "partial edits or commands may have been applied")
}

func TestSubagent_LabelFirstLineRedacted(t *testing.T) {
	f := &factory{prov: &fake.Provider{Turns: []fake.Turn{{Text: "ok"}}}}
	m, log := subagentManager(t, f, func(c *Config) {
		c.Redact = func(s string) string { return strings.ReplaceAll(s, "hunter2-label", "[REDACTED:exact]") }
	})
	task, err := m.StartBackground(SubagentRequest{Prompt: "\n  find hunter2-label usage\nmore", Background: true, By: "owner"})
	assert.NoErr(t, err)
	assert.Eq(t, task.Label, "find [REDACTED:exact] usage")
	waitIdle(t, m, 5*time.Second)
	assert.Eq(t, log.of(core.EvTaskStarted)[0].(core.TaskStarted).Label, "find [REDACTED:exact] usage")
}

func TestSubagent_TokensFailedKeepsLastText(t *testing.T) {
	f := &factory{
		prov: &fake.Provider{Turns: []fake.Turn{{
			Text: "partial findings", Calls: []fake.Call{{Name: "nope", Args: "{}"}},
			Usage: providers.Usage{PromptTokens: 400, CompletionTokens: 10},
		}}},
		tokens: core.NewTokenPool("subagent", 600, nil),
	}
	m, log := subagentManager(t, f)
	_, err := m.StartBackground(SubagentRequest{Prompt: "look around", Background: true, By: "agent"})
	assert.NoErr(t, err)
	waitIdle(t, m, 5*time.Second)
	fin := finished(t, log, 0)
	assert.Eq(t, fin.State, "failed")
	assert.Eq(t, fin.Reason, "tokens")
	assert.Contains(t, fin.Result, "partial findings")
	text, ids := m.Deliver("inject")
	assert.Contains(t, text, "partial findings")
	assert.Eq(t, len(ids), 1)
	text, _ = m.Deliver("inject")
	assert.Eq(t, text, "")
}

func TestSubagent_StopWhileRunning(t *testing.T) {
	f := &factory{prov: &fake.Provider{Turns: []fake.Turn{{Block: true}}}}
	m, log := subagentManager(t, f)
	_, err := m.StartBackground(SubagentRequest{Prompt: "wait", Background: true, By: "owner"})
	assert.NoErr(t, err)
	assert.NoErr(t, m.Stop(1))
	waitIdle(t, m, 5*time.Second)
	got, _ := m.Get(1)
	assert.Eq(t, got.State, StateStopped)
	assert.Eq(t, finished(t, log, 0).State, "stopped")
	assert.Eq(t, strings.Join(f.closes(), ","), "interrupted")
}

func TestSubagent_WaitingCountsAsRunning(t *testing.T) {
	f := &factory{prov: &fake.Provider{Turns: []fake.Turn{{Block: true}}}}
	m, _ := subagentManager(t, f)
	_, err := m.StartBackground(SubagentRequest{Prompt: "wait", Background: true, By: "owner"})
	assert.NoErr(t, err)
	f.waiting()(true)
	got, _ := m.Get(1)
	assert.Eq(t, got.State, StateWaiting)
	assert.Eq(t, m.Running(), 1)
	assert.Contains(t, StatusLine(got), "waiting")
	f.waiting()(false)
	got, _ = m.Get(1)
	assert.Eq(t, got.State, StateRunning)
	f.waiting()(true)
	assert.NoErr(t, m.Stop(1))
	waitIdle(t, m, 5*time.Second)
	got, _ = m.Get(1)
	assert.Eq(t, got.State, StateStopped)
	f.waiting()(false) // after the end: no effect
	got, _ = m.Get(1)
	assert.Eq(t, got.State, StateStopped)
}

func TestSubagent_NoFactory(t *testing.T) {
	m, _ := newManager(t)
	_, err := m.StartBackground(SubagentRequest{Prompt: "x", Background: true, By: "agent"})
	assert.Eq(t, err, ErrNoSubagents)
	_, err = m.StartForeground(context.Background(), SubagentRequest{Prompt: "x", By: "agent"})
	assert.Eq(t, err, ErrNoSubagents)
}

func TestSubagent_OutputWhileRunning(t *testing.T) {
	f := &factory{prov: &fake.Provider{Turns: []fake.Turn{{Block: true}}}}
	m, _ := subagentManager(t, f)
	_, err := m.StartBackground(SubagentRequest{Prompt: "wait", Background: true, By: "owner"})
	assert.NoErr(t, err)
	out, err := m.Output(1, -1, 0)
	assert.NoErr(t, err)
	assert.Eq(t, out, "task #1 is still running")
}

func TestSubagent_Steer(t *testing.T) {
	released := make(chan struct{})
	f := &factory{prov: &fake.Provider{Turns: []fake.Turn{
		{Text: "working", Calls: []fake.Call{{Name: "nope", Args: "{}"}}, OnEmit: func() { <-released }},
		{Text: "REPORT"},
	}}}
	m, _ := subagentManager(t, f)
	_, err := m.StartBackground(SubagentRequest{Prompt: "go", Background: true, By: "owner"})
	assert.NoErr(t, err)
	assert.NoErr(t, m.Steer(1, "focus on X"))
	close(released)
	waitIdle(t, m, 5*time.Second)
	var found bool
	for _, msg := range f.prov.Requests[len(f.prov.Requests)-1].Messages {
		for _, b := range msg.Content {
			found = found || strings.Contains(b.Text, "focus on X")
		}
	}
	assert.Eq(t, found, true)

	assert.Eq(t, m.Steer(9, "x"), ErrUnknown)
	_, err = m.StartShell("sleep 30", 0, "agent")
	assert.NoErr(t, err)
	err = m.Steer(2, "x")
	if err == nil || !strings.Contains(err.Error(), "not a running subagent") {
		t.Fatalf("Steer on a shell task: %v", err)
	}
}

func TestSubagent_CutResultNamesOffset(t *testing.T) {
	const limit = 100
	report := "\n\n" + strings.Repeat("a", limit) + "REST"
	f := &factory{prov: &fake.Provider{Turns: []fake.Turn{{Text: report}}}}
	m, log := subagentManager(t, f, func(c *Config) { c.Policy.MaxOutput = limit })
	_, err := m.StartBackground(SubagentRequest{Prompt: "long", Background: true, By: "agent"})
	assert.NoErr(t, err)
	waitIdle(t, m, 5*time.Second)
	fin := finished(t, log, 0)
	assert.Contains(t, fin.Result, "[… rest in task_output 1 from offset 102]")
	assert.Contains(t, fin.Result, strings.Repeat("a", limit))
	assert.NotContains(t, fin.Result, "REST")
	rest, err := m.Output(1, 102, limit)
	assert.NoErr(t, err)
	assert.Eq(t, rest, "REST")
}

func TestSubagent_HeaderNamesGuardDenials(t *testing.T) {
	task := Task{ID: 1, Kind: core.TaskKindSubagent, Mode: ModeReadOnly, Background: true, Label: "x", Started: time.Unix(0, 0), Ended: time.Unix(1, 0)}
	redact := func(s string) string { return s }
	got := subagentResultText(task, "", "report", 2, nil, false, 1000, redact)
	assert.Contains(t, got, "]\n[guard denied 2 call(s) in this subagent]\n"+UntrustedNote)
	got = subagentResultText(task, "", "report", 0, nil, false, 1000, redact)
	assert.NotContains(t, got, "guard denied")
}

type flagGuard struct{}

func (flagGuard) Check(context.Context, core.UntrustedResult) (core.Verdict, error) {
	return core.Verdict{Class: core.VerdictClean, Model: "g"}, nil
}

func (flagGuard) CheckAction(context.Context, core.UntrustedAction) (core.Verdict, error) {
	return core.Verdict{Class: core.VerdictFlagged, Model: "g"}, nil
}

// A tainted subagent whose write the guard denies, with nobody to ask,
// says so in its finished result.
func TestSubagent_FinishedResultNamesGuardDenials(t *testing.T) {
	root := t.TempDir()
	f := &factory{
		prov: &fake.Provider{Turns: []fake.Turn{
			{Calls: []fake.Call{{Name: "write", Args: `{"path":"x.txt","content":"hi"}`}}},
			{Text: "REPORT"},
		}},
		opts: func(c *core.SessionConfig) {
			c.TaintSticky = true
			c.Exec.Reg = core.NewRegistry(tools.Write{})
			c.Exec.Policy = core.ExecPolicy{Root: root}
			c.Exec.Guard, c.Exec.GuardActions = flagGuard{}, true
			c.Exec.Taint(core.UntrustedHead{Source: "web_fetch", Host: "example.com", Text: "page"})
		},
	}
	m, log := subagentManager(t, f)
	_, err := m.StartBackground(SubagentRequest{Prompt: "look", Background: true, By: "agent"})
	assert.NoErr(t, err)
	waitIdle(t, m, 5*time.Second)
	fin := finished(t, log, 0)
	assert.Contains(t, fin.Result, "[guard denied 1 call(s) in this subagent]")
	assert.Contains(t, fin.Result, "REPORT")
	if _, err := os.Stat(filepath.Join(root, "x.txt")); err == nil {
		t.Fatal("the denied write ran")
	}
}

func TestSubagent_ReplayHistoricalResearchKind(t *testing.T) {
	dir := t.TempDir()
	reportPath := filepath.Join(dir, "1.md")
	assert.NoErr(t, os.WriteFile(reportPath, []byte("legacy report"), 0o600))
	m, _ := newManager(t, func(c *Config) {
		c.Known = []core.TaskEvent{
			{Type: core.EvTaskStarted, ID: 1, Kind: core.TaskKindResearch, Label: "old research", By: "agent", Log: reportPath},
			{Type: core.EvTaskFinished, ID: 1, Kind: core.TaskKindResearch, State: "done", Outcome: core.OutcomeDone},
		}
	})
	got, ok := m.Get(1)
	assert.Eq(t, ok, true)
	assert.Eq(t, got.Kind, core.TaskKindResearch)
	assert.Eq(t, got.Background, true)
	out, err := m.Output(1, 0, 100)
	assert.NoErr(t, err)
	assert.Eq(t, out, "legacy report")
}

func TestSubagentTool_SerialAndPolicy(t *testing.T) {
	f := &factory{prov: &fake.Provider{Turns: []fake.Turn{{Text: "ok"}}}}
	m, _ := subagentManager(t, f, func(c *Config) {
		c.SubagentPolicy = SubagentPolicy{
			Check: func(mode string, background bool, profile string) string {
				if profile == "blocked" {
					return `profile "blocked" disallows subagent delegation`
				}
				return ""
			},
			ProfileAsk: func(mode, profile string) (core.ProfileAsk, bool) {
				if profile == "reviewer" {
					return core.ProfileAsk{Profile: "reviewer", Summary: "openai/gpt-5-mini, " + mode}, true
				}
				return core.ProfileAsk{}, false
			},
			Profiles: func() []ProfileSummary {
				return []ProfileSummary{
					{Name: "default"},
					{Name: "reviewer", Description: "Read-only PR reviewer", ReadOnly: true},
				}
			},
		}
	})
	tl := SubagentTool(m)
	st := tl.(core.SerialTool)
	assert.Eq(t, st.Serial(json.RawMessage(`{"prompt":"a"}`)), false)
	assert.Eq(t, st.Serial(json.RawMessage(`{"prompt":"a","mode":"read_only"}`)), false)
	assert.Eq(t, st.Serial(json.RawMessage(`{"prompt":"a","mode":"edit"}`)), true)

	ref := tl.(core.Refuser)
	assert.Contains(t, ref.Refuse(m.policy, json.RawMessage(`{"prompt":"a","mode":"edit","background":true}`)), "read_only")
	assert.Contains(t, ref.Refuse(m.policy, json.RawMessage(`{"prompt":"a","profile":"blocked"}`)), "blocked")
	assert.Eq(t, ref.Refuse(m.policy, json.RawMessage(`{"prompt":"a","profile":"reviewer"}`)), "")

	pa := tl.(core.ProfileAsker)
	ask, ok := pa.ProfileAsk(m.policy, json.RawMessage(`{"prompt":"a","profile":"reviewer"}`))
	assert.Eq(t, ok, true)
	assert.Eq(t, ask.Profile, "reviewer")
	assert.Contains(t, ask.Summary, "gpt-5-mini")
	_, ok = pa.ProfileAsk(m.policy, json.RawMessage(`{"prompt":"a"}`))
	assert.Eq(t, ok, false)

	desc := tl.Description()
	assert.Contains(t, desc, "Available profiles:")
	assert.Contains(t, desc, "- reviewer (read-only): Read-only PR reviewer")
}

func TestSubagent_ForegroundTimeoutReportsTimedOut(t *testing.T) {
	f := &factory{prov: &fake.Provider{Turns: []fake.Turn{{Block: true}}}}
	m, log := subagentManager(t, f)
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	res, err := m.StartForeground(ctx, SubagentRequest{Prompt: "slow", Mode: ModeReadOnly, By: "agent"})
	assert.NoErr(t, err)
	assert.Eq(t, res.Task.State, StateTimedOut)
	assert.Eq(t, res.Task.StopReason, StopTimeout)
	assert.Eq(t, res.Task.Outcome, core.OutcomeFailed)
	fin := finished(t, log, 0)
	assert.Eq(t, fin.State, string(StateTimedOut))
	assert.Eq(t, fin.StopReason, StopTimeout)
	assert.Eq(t, fin.Outcome, core.OutcomeFailed)
}
