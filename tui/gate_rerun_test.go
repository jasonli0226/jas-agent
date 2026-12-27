package tui

import (
	"context"
	"testing"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/internal/assert"
)

func TestGate_RerunAsksDespiteLevelAndGrant(t *testing.T) {
	g, msgs := newRecordingGate(core.Never)
	shell, args := toolNamed(t, "shell"), shellArgs("go test ./...")
	_, ok := g.Grants().Add("shell", args)
	assert.Eq(t, ok, true)
	res := allowAsync(context.Background(), g, core.AskRerun(shell), args)
	a := nextApproval(t, msgs)
	assert.Contains(t, a.prompt, "cut off before the session was resumed")
	assert.Contains(t, a.prompt, "[y/N]")
	assert.Eq(t, a.always, false)
	a.reply <- "always"
	assert.Eq(t, (<-res).d, core.Granted)
	assert.Eq(t, (<-msgs).(noticeMsg).s, mustAskNotice)
	eqStrings(t, g.Grants().List(), []string{"shell: go test"})
}
