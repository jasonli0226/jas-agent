//go:build unix

package tasks

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/internal/assert"
	"github.com/jasonli0226/jas-agent/providers/fake"
)

func callTool(t *testing.T, m *Manager, name, args string) core.Result {
	t.Helper()
	for _, tl := range Tools(m) {
		if tl.Name() == name {
			r, err := tl.Call(context.Background(), m.policy, json.RawMessage(args))
			assert.NoErr(t, err)
			return r
		}
	}
	t.Fatalf("no tool %s", name)
	return core.Result{}
}

func TestTaskShell_StartsAndReports(t *testing.T) {
	m, _ := newManager(t)
	r := callTool(t, m, "task_shell", `{"command":"echo hi"}`)
	assert.Eq(t, r.IsError, false)
	if !strings.HasPrefix(r.Output, "started task #1 (shell)") {
		t.Fatalf("output %q", r.Output)
	}
	waitIdle(t, m, 5*time.Second)
	st := callTool(t, m, "task_status", `{}`)
	assert.Contains(t, st.Output, "#1 shell")
	assert.Contains(t, st.Output, "echo hi")
}

func TestTaskStatus_None(t *testing.T) {
	m, _ := newManager(t)
	assert.Eq(t, callTool(t, m, "task_status", `{}`).Output, "no background tasks")
}

func TestStatusLine_UnknownDurationOmitted(t *testing.T) {
	// A pre-resume task has no start time; the line must not print an
	// absurd duration (end.Sub(zero) is ~56 years).
	assert.Eq(t, StatusLine(Task{ID: 1, Kind: "shell", State: StateDone, Label: "make"}),
		"#1 shell done  make")
}

func TestTaskShell_BlockedNeverStarts(t *testing.T) {
	m, log := newManager(t, func(c *Config) { c.Policy.Deny = []string{"/tmp/x"} })
	r := callTool(t, m, "task_shell", `{"command":"rm -rf /tmp/x"}`)
	assert.Eq(t, r.Denied, true)
	assert.Eq(t, r.IsError, true)
	assert.Eq(t, m.Running(), 0)
	assert.Eq(t, len(log.of(core.EvTaskStarted)), 0)
}

func TestTaskShell_EmptyRefused(t *testing.T) {
	m, _ := newManager(t)
	assert.Eq(t, callTool(t, m, "task_shell", `{"command":"  "}`).IsError, true)
}

func TestTaskShell_NegativeTimeoutRefused(t *testing.T) {
	m, log := newManager(t)
	r := callTool(t, m, "task_shell", `{"command":"echo hi","timeout_seconds":-1}`)
	assert.Eq(t, r.IsError, true)
	assert.Eq(t, len(log.of(core.EvTaskStarted)), 0)
}

func TestTaskOutput_TailAndOffset(t *testing.T) {
	m, _ := newManager(t, func(c *Config) { c.Policy.MaxOutput = 1000 })
	callTool(t, m, "task_shell", `{"command":"printf 'a%.0s' $(seq 1 3000)"}`)
	waitIdle(t, m, 5*time.Second)
	r := callTool(t, m, "task_output", `{"id":1}`)
	assert.Eq(t, r.IsError, false)
	if len(r.Output) == 0 || len(r.Output) > 1000 {
		t.Fatalf("len %d", len(r.Output))
	}
	r = callTool(t, m, "task_output", `{"id":1,"offset":0,"limit":10}`)
	assert.Eq(t, r.Output, "aaaaaaaaaa")
	r = callTool(t, m, "task_output", `{"id":1,"offset":0,"limit":999999}`)
	if len(r.Output) > 1000 {
		t.Fatalf("limit not capped: %d", len(r.Output))
	}
}

func TestTaskOutput_UnknownID(t *testing.T) {
	m, _ := newManager(t)
	r := callTool(t, m, "task_output", `{"id":9}`)
	assert.Eq(t, r.IsError, true)
	assert.Contains(t, r.Output, "9")
}

func TestTaskStop_UnknownID(t *testing.T) {
	m, _ := newManager(t)
	r := callTool(t, m, "task_stop", `{"id":7}`)
	assert.Eq(t, r.IsError, true)
	assert.Contains(t, r.Output, "7")
}

func TestTaskStop_RunningThenFinished(t *testing.T) {
	m, _ := newManager(t)
	callTool(t, m, "task_shell", `{"command":"sleep 30"}`)
	r := callTool(t, m, "task_stop", `{"id":1}`)
	assert.Eq(t, r.IsError, false)
	assert.Eq(t, r.Output, "stopping task #1")
	waitIdle(t, m, 5*time.Second)
	assert.Eq(t, callTool(t, m, "task_stop", `{"id":1}`).IsError, true)
}

func TestTools_Kinds(t *testing.T) {
	f := &factory{prov: &fake.Provider{Turns: []fake.Turn{{Block: true}}}}
	m, _ := subagentManager(t, f)
	want := []struct {
		name string
		kind core.Kind
	}{{"task_shell", core.Mutating}, {"subagent", core.ReadOnly}, {"task_status", core.ReadOnly}, {"task_output", core.ReadOnly}, {"task_stop", core.Mutating}}
	got := Tools(m)
	assert.Eq(t, len(got), len(want))
	for i, w := range want {
		assert.Eq(t, got[i].Name(), w.name)
		assert.Eq(t, got[i].Kind(), w.kind)
		if !json.Valid(got[i].Schema()) {
			t.Fatalf("%s schema invalid", w.name)
		}
	}
}

func TestTools_NoSubagentWithoutFactory(t *testing.T) {
	m, _ := newManager(t)
	for _, tl := range Tools(m) {
		if tl.Name() == core.SubagentTool {
			t.Fatal("subagent offered without a factory")
		}
	}
	assert.Eq(t, len(Tools(m)), 4)
}

func TestSubagentTool_EmptyPromptAndInvalidModeError(t *testing.T) {
	f := &factory{prov: &fake.Provider{Turns: []fake.Turn{{Block: true}}}}
	m, _ := subagentManager(t, f)
	assert.Eq(t, callTool(t, m, "subagent", `{"prompt":"  "}`).IsError, true)
	assert.Eq(t, callTool(t, m, "subagent", `{}`).IsError, true)
	assert.Eq(t, callTool(t, m, "subagent", `{"prompt":"x","mode":"bogus"}`).IsError, true)
	assert.Eq(t, callTool(t, m, "subagent", `{"prompt":"x","mode":"edit","background":true}`).IsError, true)
	assert.Eq(t, len(m.List()), 0)
}

func TestSubagentTool_BackgroundAndForeground(t *testing.T) {
	f := &factory{prov: &fake.Provider{Turns: []fake.Turn{{Text: "BG REPORT"}, {Text: "FG REPORT"}}}}
	m, _ := subagentManager(t, f)
	r := callTool(t, m, "subagent", `{"prompt":"how does X work","background":true}`)
	assert.Eq(t, r.IsError, false)
	assert.Eq(t, r.Output, "started background subagent #1; its report arrives on its own")
	task, ok := m.Get(1)
	assert.Eq(t, ok, true)
	assert.Eq(t, task.By, "agent")
	assert.Eq(t, task.Background, true)
	waitIdle(t, m, 5*time.Second)

	r = callTool(t, m, "subagent", `{"prompt":"inspect Y"}`)
	assert.Eq(t, r.IsError, false)
	assert.Contains(t, r.Output, "FG REPORT")
	task2, ok := m.Get(2)
	assert.Eq(t, ok, true)
	assert.Eq(t, task2.Background, false)
}

func TestTaskOutput_TaintedSubagentCallsHook(t *testing.T) {
	m, _ := subagentManager(t, taintedFactory("REPORT: body", true))
	hook := &hookLog{}
	m.Taint = hook.taint
	_, err := m.StartBackground(SubagentRequest{Prompt: "look", Background: true, By: "agent"})
	assert.NoErr(t, err)
	waitIdle(t, m, 5*time.Second)
	m.WaitFinished(1)

	r := callTool(t, m, "task_output", `{"id":1}`)
	assert.Contains(t, r.Output, "REPORT: body")
	heads := hook.got()
	assert.Eq(t, len(heads), 1)
	assert.Eq(t, heads[0].Source, "research report")
	assert.Contains(t, heads[0].Text, "REPORT: body")
	assert.Eq(t, fmt.Sprint(hook.carriedAll()), "[false]")
}

func TestTaskOutput_CleanSubagentNoHook(t *testing.T) {
	m, _ := subagentManager(t, taintedFactory("REPORT: body", false))
	hook := &hookLog{}
	m.Taint = hook.taint
	_, err := m.StartBackground(SubagentRequest{Prompt: "look", Background: true, By: "agent"})
	assert.NoErr(t, err)
	waitIdle(t, m, 5*time.Second)
	m.WaitFinished(1)
	callTool(t, m, "task_output", `{"id":1}`)
	assert.Eq(t, len(hook.got()), 0)
}

func TestTaskOutput_KnownTaintedResearcherCallsHook(t *testing.T) {
	report := "page says hi"
	m, _, hook := heldTaintedManager(t, &report)
	r := callTool(t, m, "task_output", `{"id":2}`)
	assert.Contains(t, r.Output, "page says hi")
	assert.Eq(t, len(hook.got()), 1)
	assert.Eq(t, hook.got()[0].Source, core.ReportSource)
	assert.Eq(t, hook.got()[0].Text, "page says hi")
}
