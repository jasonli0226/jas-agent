package core

import (
	"crypto/sha256"
	"fmt"
	"regexp"

	"github.com/jasonli0226/jas-agent/providers"
)

// Loop stop (#333, #340): a model that repeats a call with the same result,
// or keeps hitting denials (policy refusals, or the user's "no"), gets one note in the tool results; if it
// carries on, the user message ends as stuck. A model that only polls
// background tasks gets a note too, and then the message ends as waiting
// (#336): their results arrive on their own. A model that keeps re-reading
// results elision dropped (#487) gets a note to keep notes and finish, then
// the message ends as stuck: each pass would only drop them again.

// Thresholds per user message.
const (
	stuckRepeatNote = 3 // same call, same result: note
	stuckRepeatStop = 5 // ... stop
	stuckDenyNote   = 3 // denied results in a row: note
	stuckDenyStop   = 6 // ... stop
	stuckPollNote   = 3 // poll-only batches in a row: note
	stuckPollStop   = 6 // ... end as waiting
	// Re-reads of elided results: a long read-only job re-reads dozens of
	// files after each pass (#487), while a coding run rarely re-reads an
	// unchanged file it already saw.
	stuckRereadNote = 10 // calls returning an elided result unchanged: note
	stuckRereadStop = 30 // ... stop
)

// Verdict kinds (the loop_note event's kind).
const (
	stuckKindRepeat = "repeat"
	stuckKindDenied = "denied"
	stuckKindPoll   = "poll"
	stuckKindReread = "reread"
)

// StuckPrefix starts every reason the loop stop ends a message with.
const StuckPrefix = "stuck: "

// WaitingPrefix starts the reason a message ends with when the model only
// polled background tasks. Such a message ends ok, not stuck.
const WaitingPrefix = "waiting: "

// stuckDenyKey and stuckPollKey are the streaks' entries in
// stuckDetector.notedAt.
const (
	stuckDenyKey   = "\x00denied"
	stuckPollKey   = "\x00poll"
	stuckRereadKey = "\x00reread"
)

var digitsRe = regexp.MustCompile(`[0-9]+`)

// exitStatusRe matches ExitStatusNote at the end of a shell result.
var exitStatusRe = regexp.MustCompile(`\n\[exit status -?[0-9]+\]$`)

// ExitStatusNote is what the shell tool appends to the output of a command
// that exits non-zero. The result is not an error, but the loop stop counts
// it as a failing call.
func ExitStatusNote(code int) string { return fmt.Sprintf("\n[exit status %d]", code) }

// failing reports whether a non-denied result counts toward repeats: an
// error, or a shell command that exited non-zero. task_shell is left out:
// its result only says the job started, and the job's exit status arrives
// later as a delivered task result, not as a tool result.
func failing(call, result providers.ContentBlock, status string) bool {
	return status == statusError || call.Name == "shell" && exitStatusRe.MatchString(result.Text)
}

// stuckVerdict is what one tool batch adds: a note for the model (Kind and
// Count describe it), and/or the reason to stop ("" = carry on).
type stuckVerdict struct {
	Note  string
	Kind  string
	Count int
	Stop  string
}

// stuckDetector counts, over one user message, identical failing calls with
// the same normalized result and consecutive denials. A shell command that
// exits non-zero is failing too. Successful results never count: polling a task or re-checking status while waiting, or a
// passing test after each edit, is legitimate. A stop needs a note delivered
// in an earlier batch, so the model is always warned once first.
//
// Denials are results with status denied: policy refusals and the user's
// "no" at the approval prompt. Write-limit and redaction refusals in write
// and edit stay plain errors (usage errors the model can fix), so they
// count as repeats, not toward the streak.
type stuckDetector struct {
	batches int
	counts  map[string]int  // repeat key → failing calls seen
	notedAt map[string]int  // repeat key or stuckDenyKey → batch of its note
	streak  int             // consecutive denied results
	polls   int             // consecutive poll-only batches
	elided  map[string]bool // repeat keys of results elision replaced
	rereads int             // successful calls whose result was in elided
}

// markElided records a result elision is about to replace, keyed with its
// original text: a later call returning the same text re-reads it.
func (d *stuckDetector) markElided(call providers.ContentBlock, text string) {
	if d.elided == nil {
		d.elided = map[string]bool{}
	}
	d.elided[repeatKey(call, text)] = true
}

// observe feeds one batch: calls and their results and statuses, in call
// order.
func (d *stuckDetector) observe(calls, results []providers.ContentBlock, statuses []string) stuckVerdict {
	if d.counts == nil {
		d.counts, d.notedAt = map[string]int{}, map[string]int{}
	}
	d.batches++
	var v stuckVerdict
	d.observePolls(&v, calls, statuses)
	for i, r := range results {
		var call providers.ContentBlock
		if i < len(calls) {
			call = calls[i]
		}
		if statuses[i] == statusDenied {
			d.streak++
			d.hit(&v, stuckDenyKey, d.streak, stuckDenyNote, stuckDenyStop,
				func() string {
					return fmt.Sprintf("[jas] %d calls in a row were denied. Retrying will not change that; change approach, or stop and report what you could not do.", d.streak)
				},
				func() string { return fmt.Sprintf(StuckPrefix+"%d denied calls in a row", d.streak) },
				stuckKindDenied)
			continue
		}
		d.streak = 0
		delete(d.notedAt, stuckDenyKey)
		if statuses[i] == statusOK && d.elided[repeatKey(call, r.Text)] {
			d.observeReread(&v)
		}
		if !failing(call, r, statuses[i]) {
			continue
		}
		key := repeatKey(call, r.Text)
		d.counts[key]++
		n := d.counts[key]
		desc := describeCall(call)
		d.hit(&v, key, n, stuckRepeatNote, stuckRepeatStop,
			func() string {
				return fmt.Sprintf("[jas] You have made the same call %d times with the same result: %s. Repeating it will not change the outcome; change approach, or stop and report what is blocking you.", n, desc)
			},
			func() string { return fmt.Sprintf(StuckPrefix+"%s repeated %d times with the same result", desc, n) },
			stuckKindRepeat)
	}
	return v
}

// observeReread counts one call that returned an elided result unchanged.
func (d *stuckDetector) observeReread(v *stuckVerdict) {
	d.rereads++
	d.hit(v, stuckRereadKey, d.rereads, stuckRereadNote, stuckRereadStop,
		func() string {
			return fmt.Sprintf("[jas] %d calls returned exactly what an earlier call returned before its result was elided to fit the context window; re-read results get elided again. Write down what you have found so far in your reply, read only what you still need, then finish.", d.rereads)
		},
		func() string {
			return fmt.Sprintf(StuckPrefix+"%d re-reads of results elided to fit the context window", d.rereads)
		},
		stuckKindReread)
}

// observePolls counts a batch made only of successful task_status and
// task_output calls toward the poll streak; any other batch resets it.
func (d *stuckDetector) observePolls(v *stuckVerdict, calls []providers.ContentBlock, statuses []string) {
	if !pollOnly(calls, statuses) {
		d.polls = 0
		delete(d.notedAt, stuckPollKey)
		return
	}
	d.polls++
	d.hit(v, stuckPollKey, d.polls, stuckPollNote, stuckPollStop,
		func() string {
			return "[jas] Background tasks report on their own when they finish; polling them only grows the context. End your turn now and say what you are waiting for: the results will be delivered to you."
		},
		func() string {
			return fmt.Sprintf(WaitingPrefix+"%d polls of background tasks; their results arrive on their own", d.polls)
		},
		stuckKindPoll)
}

// pollOnly reports whether every call in a batch is a successful
// task_status or task_output.
func pollOnly(calls []providers.ContentBlock, statuses []string) bool {
	if len(calls) == 0 || len(calls) != len(statuses) {
		return false
	}
	for i, c := range calls {
		if c.Name != TaskStatusTool && c.Name != TaskOutputTool || statuses[i] != statusOK {
			return false
		}
	}
	return true
}

// hit applies one counter's thresholds to v: the first note of the batch,
// and a stop once the counter's note went out in an earlier batch.
func (d *stuckDetector) hit(v *stuckVerdict, key string, n, noteAt, stopAt int, note, stop func() string, kind string) {
	at, noted := d.notedAt[key]
	if n >= stopAt && noted && at < d.batches && v.Stop == "" {
		v.Stop = stop()
		return
	}
	// A key is marked noted only when its note goes out, so a stop always
	// follows its own warning.
	if n >= noteAt && !noted && v.Note == "" {
		d.notedAt[key] = d.batches
		v.Note, v.Kind, v.Count = note(), kind, n
	}
}

// repeatKey is the call plus a hash of its result with digit runs folded
// (timings, counts), so the same failure is the same key across reruns.
func repeatKey(call providers.ContentBlock, text string) string {
	sum := sha256.Sum256([]byte(digitsRe.ReplaceAllString(text, "N")))
	return call.Name + "\x00" + compactJSON(call.Input) + "\x00" + string(sum[:])
}

// describeCall names a call for a note or reason: the tool and its first
// path, command or pattern argument, clipped.
func describeCall(call providers.ContentBlock) string {
	name := call.Name
	if name == "" {
		name = unknownToolTag
	}
	if arg := callArg(call.Input); arg != "" {
		return fmt.Sprintf("%s %q", name, arg)
	}
	return name
}
