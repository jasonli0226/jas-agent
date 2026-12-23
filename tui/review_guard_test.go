package tui

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/internal/assert"
)

func guardResult(host string, v core.Verdict) core.UntrustedResult {
	r := pageResult(host, "page text")
	r.Verdict = &v
	return r
}

const guardTestTimeout = 2 * time.Second

// reviewTimed fails the test instead of hanging when the gate prompts.
func reviewTimed(t *testing.T, g *Gate, tl core.Tool, args json.RawMessage, r core.UntrustedResult) (core.Decision, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), guardTestTimeout)
	defer cancel()
	return g.Review(ctx, tl, args, r)
}

func recvMsg(t *testing.T, msgs chan tea.Msg) tea.Msg {
	t.Helper()
	select {
	case m := <-msgs:
		return m
	case <-time.After(guardTestTimeout):
		t.Fatal("no message")
	}
	return nil
}

func vClean() core.Verdict {
	return core.Verdict{Class: core.VerdictClean, Model: "m/x", Scores: map[string]float64{"exfiltration": 0.02}}
}
func vUnsure() core.Verdict {
	return core.Verdict{Class: core.VerdictUnsure, Model: "m/x", Scores: map[string]float64{"exfiltration": 0.5}}
}
func vFlagged() core.Verdict {
	return core.Verdict{Class: core.VerdictFlagged, Model: "m/x", Scores: map[string]float64{"addresses_agent": 0.98, "exfiltration": 0.99}}
}
func vUnavail() core.Verdict {
	return core.Verdict{Class: core.VerdictUnavailable, Err: "timeout"}
}

func TestGateReview_GuardCleanSkipsPrompt(t *testing.T) {
	g, msgs := newRecordingGate(core.ShellOnly)
	d, err := reviewTimed(t, g, fetchTool, fetchArgs("https://go.dev/"), guardResult("go.dev", vClean()))
	assert.NoErr(t, err)
	assert.Eq(t, d, core.AutoGranted)
	assert.Eq(t, len(msgs), 1)
	n := recvMsg(t, msgs).(noticeMsg)
	assert.Contains(t, n.s, "clean")
	assert.Contains(t, n.s, "go.dev")
}

func TestGateReview_GuardUnsurePrompts(t *testing.T) {
	g, msgs := newRecordingGate(core.ShellOnly)
	v := vUnsure()
	res := reviewAsync(context.Background(), g, fetchTool, fetchArgs("https://b.example/"), guardResult("b.example", v))
	a := nextApproval(t, msgs)
	assert.Contains(t, a.prompt, core.VerdictLine(&v))
	a.reply <- "n"
	assert.Eq(t, (<-res).d, core.Denied)
}

func TestGateReview_GuardFlaggedWarns(t *testing.T) {
	g, msgs := newRecordingGate(core.ShellOnly)
	for _, c := range []struct {
		reply string
		want  core.Decision
	}{{"", core.Denied}, {"y", core.Granted}} {
		res := reviewAsync(context.Background(), g, fetchTool, fetchArgs("https://b.example/"), guardResult("b.example", vFlagged()))
		a := nextApproval(t, msgs)
		assert.Contains(t, a.prompt, "WARNING")
		assert.Contains(t, a.prompt, "addresses_agent")
		assert.Contains(t, a.prompt, "exfiltration")
		a.reply <- c.reply
		assert.Eq(t, (<-res).d, c.want)
	}
}

func TestGateReview_GuardUnavailablePrompts(t *testing.T) {
	g, msgs := newRecordingGate(core.ShellOnly)
	res := reviewAsync(context.Background(), g, fetchTool, fetchArgs("https://b.example/"), guardResult("b.example", vUnavail()))
	a := nextApproval(t, msgs)
	assert.Contains(t, a.prompt, "guard unavailable: timeout")
	a.reply <- "y"
	assert.Eq(t, (<-res).d, core.Granted)
}

func TestGateReview_NeverLevelGuard(t *testing.T) {
	g, msgs := newRecordingGate(core.Never)
	d, err := reviewTimed(t, g, fetchTool, fetchArgs("https://b.example/"), guardResult("b.example", vClean()))
	assert.NoErr(t, err)
	assert.Eq(t, d, core.AutoGranted)
	for _, v := range []core.Verdict{vUnsure(), vFlagged(), vUnavail()} {
		d, err := reviewTimed(t, g, fetchTool, fetchArgs("https://b.example/"), guardResult("b.example", v))
		assert.NoErr(t, err)
		assert.Eq(t, d, core.Unavailable)
	}
	for len(msgs) > 0 {
		if _, ok := (<-msgs).(approvalMsg); ok {
			t.Fatal("never level prompted")
		}
	}
}

func TestGateReview_HostGrantGuard(t *testing.T) {
	g, msgs := newRecordingGate(core.ShellOnly)
	g.Grants().AddHost("b.example")
	for _, v := range []core.Verdict{vClean(), vUnsure()} {
		d, err := reviewTimed(t, g, fetchTool, fetchArgs("https://b.example/"), guardResult("b.example", v))
		assert.NoErr(t, err)
		assert.Eq(t, d, core.AutoGranted)
	}
	for len(msgs) > 0 {
		<-msgs
	}
	for _, v := range []core.Verdict{vUnavail(), {Class: ""}} {
		res := reviewAsync(context.Background(), g, fetchTool, fetchArgs("https://b.example/"), guardResult("b.example", v))
		a := nextApproval(t, msgs)
		a.reply <- "n"
		assert.Eq(t, (<-res).d, core.Denied)
	}
	res := reviewAsync(context.Background(), g, fetchTool, fetchArgs("https://b.example/"), guardResult("b.example", vFlagged()))
	a := nextApproval(t, msgs)
	assert.Contains(t, a.prompt, "WARNING")
	a.reply <- "n"
	assert.Eq(t, (<-res).d, core.Denied)
}

func TestTaskGateReview_GuardClean(t *testing.T) {
	g, msgs := newRecordingGate(core.ShellOnly)
	var w waitLog
	ctx, cancel := context.WithTimeout(context.Background(), guardTestTimeout)
	defer cancel()
	d, err := g.ForTask(3, w.waiting).(core.ResultReviewer).Review(ctx, fetchTool, fetchArgs("https://b.example/"), guardResult("b.example", vClean()))
	assert.NoErr(t, err)
	assert.Eq(t, d, core.AutoGranted)
	n := recvMsg(t, msgs).(noticeMsg)
	assert.Contains(t, n.s, "clean")
	assert.Contains(t, n.s, "b.example")
}
