package core

import (
	"fmt"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
)

// pollBatch is one batch that only checks on background task #3.
func pollBatch(i int) batch {
	return batch{}.add(TaskStatusTool, `{"id":3}`, fmt.Sprintf("#3 shell running %ds", i), statusOK)
}

// Polling a running background task gets a note after three poll-only
// batches and ends the message as waiting after six (#336).
func TestStuck_PollNoteThenWait(t *testing.T) {
	d := &stuckDetector{}
	var got []stuckVerdict
	for i := 0; i < 6; i++ {
		got = append(got, d.see(pollBatch(i)))
	}
	assert.Eq(t, got[1], stuckVerdict{})
	assert.Eq(t, got[2].Kind, stuckKindPoll)
	assert.Eq(t, got[2].Count, 3)
	assert.Contains(t, got[2].Note, "report on their own")
	assert.Eq(t, got[4], stuckVerdict{})
	assert.Eq(t, got[5].Stop, WaitingPrefix+"6 polls of background tasks; their results arrive on their own")
}

// Any other call in between is work, not polling: the streak restarts.
func TestStuck_PollStreakResetByWork(t *testing.T) {
	d := &stuckDetector{}
	for i := 0; i < 10; i++ {
		b := pollBatch(i)
		if i%2 == 1 {
			b = b.add("read", `{"path":"a.go"}`, "package a", statusOK)
		}
		assert.Eq(t, d.see(b), stuckVerdict{})
	}
	d = &stuckDetector{}
	for i := 0; i < 10; i++ {
		b := pollBatch(i)
		if i%2 == 1 {
			b = batch{}.add("read", `{"path":"a.go"}`, "package a", statusOK)
		}
		assert.Eq(t, d.see(b), stuckVerdict{})
	}
}

// task_output counts as a poll; a failing poll (an unknown task) is an
// error repeat, not a poll.
func TestStuck_PollKinds(t *testing.T) {
	d := &stuckDetector{}
	var v stuckVerdict
	for i := 0; i < 3; i++ {
		v = d.see(batch{}.add(TaskOutputTool, `{"id":3}`, "line", statusOK))
	}
	assert.Eq(t, v.Kind, stuckKindPoll)
	d = &stuckDetector{}
	for i := 0; i < 3; i++ {
		v = d.see(batch{}.add(TaskStatusTool, `{"id":9}`, "no task #9", statusError))
	}
	assert.Eq(t, v.Kind, stuckKindRepeat)
}
