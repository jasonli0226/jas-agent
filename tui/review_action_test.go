package tui

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/internal/assert"
)

func actionOf(tool string, v core.Verdict) core.UntrustedAction {
	return core.UntrustedAction{Tool: tool, Args: "arg-text", Verdict: &v}
}

func actionFlagged() core.Verdict {
	return core.Verdict{Class: core.VerdictFlagged, Model: "m/x", Scores: map[string]float64{"sends_data_out": 0.95, "touches_secrets": 0.1}}
}

func actionAsync(g *Gate, tl core.Tool, args json.RawMessage, a core.UntrustedAction) chan allowResult {
	ch := make(chan allowResult, 1)
	go func() {
		d, err := g.ReviewAction(context.Background(), tl, args, a)
		ch <- allowResult{d, err}
	}()
	return ch
}

func TestGate_ReviewActionNever(t *testing.T) {
	g, msgs := newRecordingGate(core.Never)
	d, err := g.ReviewAction(context.Background(), toolNamed(t, "shell"), shellArgs("x"), actionOf("shell", vUnsure()))
	assert.NoErr(t, err)
	assert.Eq(t, d, core.Unavailable)
	assert.Eq(t, len(msgs), 0)
}

func TestGate_ReviewActionCleanNotice(t *testing.T) {
	g, msgs := newRecordingGate(core.ShellOnly)
	d, err := g.ReviewAction(context.Background(), toolNamed(t, "shell"), shellArgs("x"), actionOf("shell", vClean()))
	assert.NoErr(t, err)
	assert.Eq(t, d, core.AutoGranted)
	assert.Eq(t, len(msgs), 1)
	n := recvMsg(t, msgs).(noticeMsg)
	assert.Contains(t, n.s, "checked shell: clean (m/x, top 0.02)")
}

func TestGate_ReviewActionGrantCoversUnsureOnly(t *testing.T) {
	g, msgs := newRecordingGate(core.AllMutating)
	wr := toolNamed(t, "write")
	args := json.RawMessage(`{"path":"a.txt","content":"x"}`)
	_, ok := g.Grants().Add("write", args)
	assert.Eq(t, ok, true)
	d, err := g.ReviewAction(context.Background(), wr, args, actionOf("write", vUnsure()))
	assert.NoErr(t, err)
	assert.Eq(t, d, core.AutoGranted)
	res := actionAsync(g, wr, args, actionOf("write", actionFlagged()))
	a := nextApproval(t, msgs)
	assert.Contains(t, a.prompt, "WARNING")
	assert.Contains(t, a.prompt, "sends_data_out")
	assert.Contains(t, a.prompt, "[y/N]")
	a.reply <- "y"
	assert.Eq(t, (<-res).d, core.Granted)
}

func TestGate_ReviewActionAlwaysGrantsOnce(t *testing.T) {
	g, msgs := newRecordingGate(core.ShellOnly)
	sh := toolNamed(t, "shell")
	args := shellArgs("go test ./...")
	res := actionAsync(g, sh, args, actionOf("shell", actionFlagged()))
	a := nextApproval(t, msgs)
	assert.Eq(t, a.always, false)
	a.reply <- "always"
	assert.Eq(t, (<-res).d, core.Granted)
	assert.Contains(t, recvMsg(t, msgs).(noticeMsg).s, "allowed once")
	assert.Eq(t, g.Grants().Covers("shell", args), false)
}

func TestGate_ReviewActionUnavailableLine(t *testing.T) {
	g, msgs := newRecordingGate(core.ShellOnly)
	res := actionAsync(g, toolNamed(t, "shell"), shellArgs("x"), actionOf("shell", vUnavail()))
	a := nextApproval(t, msgs)
	assert.Contains(t, a.prompt, "guard unavailable: timeout")
	a.reply <- "n"
	assert.Eq(t, (<-res).d, core.Denied)
}

func TestGate_ReviewActionArgsCapped(t *testing.T) {
	g, _ := newRecordingGate(core.ShellOnly)
	a := actionOf("write", actionFlagged())
	a.Args = strings.Repeat("x", 5000)
	msg := g.actionPrompt(toolNamed(t, "write"), a)
	assert.Contains(t, msg.prompt, "…[+3000 more chars]")
	assert.Eq(t, len(msg.prompt) < 2500, true)
}
