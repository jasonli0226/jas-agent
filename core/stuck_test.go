package core

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
	"github.com/jasonli0226/jas-agent/providers"
)

// batch is one tool batch for observe: calls, their results and statuses.
type batch struct {
	calls, results []providers.ContentBlock
	statuses       []string
}

var callSeq int

// add appends one call with its result to b.
func (b batch) add(tool, args, output, status string) batch {
	callSeq++
	id := fmt.Sprintf("c%d", callSeq)
	b.calls = append(b.calls, providers.ContentBlock{Type: providers.BlockToolUse, ToolUseID: id, Name: tool, Input: json.RawMessage(args)})
	b.results = append(b.results, providers.ContentBlock{Type: providers.BlockToolResult, ToolUseID: id, Text: output, IsError: status != statusOK})
	b.statuses = append(b.statuses, status)
	return b
}

func (d *stuckDetector) see(b batch) stuckVerdict { return d.observe(b.calls, b.results, b.statuses) }

const goTest = `{"command":"go test ./..."}`

func TestStuck_RepeatNoteThenStop(t *testing.T) {
	d := &stuckDetector{}
	var got []stuckVerdict
	for i := 0; i < 5; i++ {
		out := fmt.Sprintf("--- FAIL: TestX (0.%d1s)\nFAIL", i)
		got = append(got, d.see(batch{}.add("shell", goTest, out, statusError)))
	}
	assert.Eq(t, got[0], stuckVerdict{})
	assert.Eq(t, got[1], stuckVerdict{})
	assert.Eq(t, got[2].Kind, "repeat")
	assert.Eq(t, got[2].Count, 3)
	assert.Contains(t, got[2].Note, "go test ./...")
	assert.Eq(t, got[2].Stop, "")
	assert.Eq(t, got[3], stuckVerdict{})
	assert.Eq(t, got[4].Stop, `stuck: shell "go test ./..." repeated 5 times with the same result`)
}

// The same call with a different result is progress.
func TestStuck_ChangedResultIsProgress(t *testing.T) {
	d := &stuckDetector{}
	for i := 0; i < 6; i++ {
		out := "FAIL TestA"
		if i%2 == 1 {
			out = "FAIL TestB"
		}
		if v := d.see(batch{}.add("shell", goTest, out+fmt.Sprint(i), statusError)); v != (stuckVerdict{}) && i < 4 {
			t.Fatalf("batch %d: %+v", i, v)
		}
	}
	d = &stuckDetector{}
	for i := 0; i < 6; i++ {
		v := d.see(batch{}.add("shell", goTest, []string{"FAIL TestA", "FAIL TestB", "FAIL TestC"}[i%3], statusError))
		assert.Eq(t, v.Stop, "")
		if i < 4 {
			assert.Eq(t, v.Note, "")
		}
	}
}

// Repeats are totals per call across the message, not a streak.
func TestStuck_RepeatsCountedAcrossInterleaving(t *testing.T) {
	d := &stuckDetector{}
	a, b := `{"command":"make a"}`, `{"command":"make b"}`
	for _, args := range []string{a, b, a, b} {
		assert.Eq(t, d.see(batch{}.add("shell", args, "same", statusError)), stuckVerdict{})
	}
	v := d.see(batch{}.add("shell", a, "same", statusError))
	assert.Eq(t, v.Count, 3)
	assert.Contains(t, v.Note, "make a")
}

func TestStuck_DenyStreak(t *testing.T) {
	d := &stuckDetector{}
	deny := func(i int) stuckVerdict {
		return d.see(batch{}.add("read", fmt.Sprintf(`{"path":"/x/%d"}`, i), "denied by policy: x", statusDenied))
	}
	assert.Eq(t, deny(1), stuckVerdict{})
	assert.Eq(t, deny(2), stuckVerdict{})
	v := deny(3)
	assert.Eq(t, v.Kind, "denied")
	assert.Eq(t, v.Count, 3)
	assert.Contains(t, v.Note, "3 calls in a row were denied")
	// Any other result resets the streak.
	assert.Eq(t, d.see(batch{}.add("ls", `{"path":"."}`, "a.go", statusOK)), stuckVerdict{})
	for i := 4; i <= 5; i++ {
		assert.Eq(t, deny(i), stuckVerdict{})
	}
	assert.Eq(t, deny(6).Count, 3) // a new streak gets its own note
	assert.Eq(t, deny(7), stuckVerdict{})
	assert.Eq(t, deny(8), stuckVerdict{})
	assert.Eq(t, deny(9).Stop, "stuck: 6 denied calls in a row")
}

// One batch crossing both thresholds gets the note; the stop waits for the
// next batch that adds to the same count.
func TestStuck_BatchCrossingBothGivesNoteFirst(t *testing.T) {
	d := &stuckDetector{}
	var b batch
	for i := 0; i < 6; i++ {
		b = b.add("read", fmt.Sprintf(`{"path":"/x/%d"}`, i), "denied by policy: x", statusDenied)
	}
	v := d.see(b)
	assert.Eq(t, v.Kind, "denied")
	assert.Eq(t, v.Stop, "")
	v = d.see(batch{}.add("read", `{"path":"/y"}`, "denied by policy: y", statusDenied))
	assert.Eq(t, v.Stop, "stuck: 7 denied calls in a row")
}

// A deferred stop is dropped when the next batch breaks the streak.
func TestStuck_DeferredStopCancelledByProgress(t *testing.T) {
	d := &stuckDetector{}
	var b batch
	for i := 0; i < 6; i++ {
		b = b.add("read", fmt.Sprintf(`{"path":"/x/%d"}`, i), "denied by policy: x", statusDenied)
	}
	d.see(b)
	assert.Eq(t, d.see(batch{}.add("ls", `{"path":"."}`, "a.go", statusOK)), stuckVerdict{})
	assert.Eq(t, d.see(batch{}.add("read", `{"path":"/y"}`, "denied by policy: y", statusDenied)), stuckVerdict{})
}

// The stop reason names the call by its first argument, clipped.
func TestStuck_ReasonClipsLongCommand(t *testing.T) {
	d := &stuckDetector{}
	args, _ := json.Marshal(map[string]string{"command": strings.Repeat("x", 200)})
	var v stuckVerdict
	for i := 0; i < 5; i++ {
		v = d.see(batch{}.add("shell", string(args), "same", statusError))
	}
	assert.Eq(t, len(v.Stop) < 160, true)
}

// Two calls crossing the note threshold in one batch each get a note: the
// second waits for the next batch rather than being stopped unwarned.
func TestStuck_SecondKeyInBatchGetsItsOwnNote(t *testing.T) {
	d := &stuckDetector{}
	pair := batch{}.add("shell", `{"command":"make a"}`, "same", statusError).
		add("shell", `{"command":"make b"}`, "same", statusError)
	d.see(pair)
	d.see(pair)
	v := d.see(pair)
	assert.Contains(t, v.Note, "make a")
	v = d.see(pair)
	assert.Contains(t, v.Note, "make b")
	assert.Eq(t, v.Count, 4)
	assert.Eq(t, v.Stop, "")
}

// A successful call that returns exactly what an elided result held is a
// re-read; a changed result (the file was edited since) is not.
func TestStuck_RereadOfElidedNoteThenStop(t *testing.T) {
	d := &stuckDetector{}
	read := func(i int) string { return fmt.Sprintf(`{"path":"f%d.go"}`, i) }
	for i := 0; i < stuckRereadStop; i++ {
		d.markElided(providers.ContentBlock{Name: "read", Input: json.RawMessage(read(i))}, fmt.Sprintf("body %d", i))
	}
	edited := d.see(batch{}.add("read", read(0), "body 0 edited", statusOK))
	assert.Eq(t, edited, stuckVerdict{})
	var got []stuckVerdict
	for i := 1; i < stuckRereadStop; i++ {
		got = append(got, d.see(batch{}.add("read", read(i), fmt.Sprintf("body %d", i), statusOK)))
	}
	note := got[stuckRereadNote-1]
	assert.Eq(t, note.Kind, "reread")
	assert.Eq(t, note.Count, stuckRereadNote)
	assert.Contains(t, note.Note, "elided")
	for _, v := range got[:stuckRereadNote-1] {
		assert.Eq(t, v, stuckVerdict{})
	}
	assert.Eq(t, got[len(got)-1].Stop, "")
	v := d.see(batch{}.add("read", read(0), "body 0", statusOK))
	assert.Eq(t, v.Stop, fmt.Sprintf("stuck: %d re-reads of results elided to fit the context window", stuckRereadStop))
}

// Without an elision, identical successful reads never count.
func TestStuck_RereadWithoutElisionIgnored(t *testing.T) {
	d := &stuckDetector{}
	for i := 0; i < 2*stuckRereadStop; i++ {
		assert.Eq(t, d.see(batch{}.add("read", `{"path":"a.go"}`, "same", statusOK)), stuckVerdict{})
	}
}

// markElided records exactly the results an elision pass replaced, so
// re-reading one counts and re-reading a kept one does not.
func TestMarkElided_RecordsReplacedResults(t *testing.T) {
	var msgs []providers.Message
	for i := 0; i < 8; i++ {
		id := fmt.Sprintf("r%d", i)
		msgs = append(msgs,
			providers.Message{Role: providers.RoleAssistant, Content: []providers.ContentBlock{{Type: providers.BlockToolUse, ToolUseID: id, Name: "read", Input: json.RawMessage(fmt.Sprintf(`{"path":"f%d.go"}`, i))}}},
			providers.Message{Role: providers.RoleUser, Content: []providers.ContentBlock{{Type: providers.BlockToolResult, ToolUseID: id, Text: strings.Repeat(fmt.Sprintf("line %d\n", i), 100)}}})
	}
	b := &Budget{Window: 1000, ElideAt: 0.6, Keep: 6}
	after, st := b.MaybeElide(msgs)
	if st == nil || st.Count != 2 {
		t.Fatalf("elision = %+v, want 2 results replaced", st)
	}
	d := &stuckDetector{}
	markElided(d, msgs, after)
	assert.Eq(t, len(d.elided), 2)
	body := func(i int) string { return strings.Repeat(fmt.Sprintf("line %d\n", i), 100) }
	d.see(batch{}.add("read", `{"path":"f1.go"}`, body(1), statusOK))
	assert.Eq(t, d.rereads, 1)
	d.see(batch{}.add("read", `{"path":"f7.go"}`, body(7), statusOK))
	assert.Eq(t, d.rereads, 1)
}
