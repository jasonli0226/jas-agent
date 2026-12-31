package core

import (
	"sync"
	"unicode/utf8"
)

const (
	maxTaintHeads = 8
	headBytes     = 4096
	taintTaskSep  = "\n\n"
)

// taintState is the session's record of untrusted content it has read. The
// zero value is ready to use: Executors are built as struct literals.
type taintState struct {
	mu      sync.Mutex
	tainted bool
	seeded  bool // copied from a parent executor: survives the initial startPrompt even with no heads
	heads   []UntrustedHead
	task    string
	pending []UntrustedHead // delivered with the next prompt: it must not clear them
}

// Taint marks the session as having read untrusted content and keeps h for
// the guard, newest maxTaintHeads only.
func (e *Executor) Taint(h UntrustedHead) {
	h.Text = cutUTF8(h.Text, headBytes)
	e.taint.mu.Lock()
	defer e.taint.mu.Unlock()
	e.taint.tainted = true
	e.taint.heads = append(e.taint.heads, h)
	if n := len(e.taint.heads); n > maxTaintHeads {
		e.taint.heads = append([]UntrustedHead(nil), e.taint.heads[n-maxTaintHeads:]...)
	}
}

// TaintDelivered is Taint for a report that rides the next user message:
// that prompt is not a human vouching for it, so startPrompt re-applies h
// after clearing. A report injected mid-turn uses Taint.
func (e *Executor) TaintDelivered(h UntrustedHead) {
	e.Taint(h)
	h.Text = cutUTF8(h.Text, headBytes)
	e.taint.mu.Lock()
	defer e.taint.mu.Unlock()
	e.taint.pending = append(e.taint.pending, h)
	if n := len(e.taint.pending); n > maxTaintHeads {
		e.taint.pending = append([]UntrustedHead(nil), e.taint.pending[n-maxTaintHeads:]...)
	}
}

func (e *Executor) Tainted() bool {
	e.taint.mu.Lock()
	defer e.taint.mu.Unlock()
	return e.taint.tainted
}

// GuardDenials counts action-stage calls the guard denied because no one
// could review them; a human's denial is not counted.
func (e *Executor) GuardDenials() int { return int(e.guardDenials.Load()) }

// TaintSnapshot returns whether the executor is tainted, a copy of its
// untrusted heads, and the redacted task string.
func (e *Executor) TaintSnapshot() (bool, []UntrustedHead, string) {
	return e.taintSnapshot()
}

// SeedTaint copies a parent executor's tainted state onto e before its first
// turn, surviving the initial startPrompt even when heads is empty. When
// tainted is false it is a no-op.
func (e *Executor) SeedTaint(tainted bool, heads []UntrustedHead) {
	if !tainted {
		return
	}
	e.taint.mu.Lock()
	e.taint.tainted = true
	e.taint.seeded = true
	e.taint.mu.Unlock()
	for _, h := range heads {
		e.TaintDelivered(h)
	}
}

func (e *Executor) taintSnapshot() (bool, []UntrustedHead, string) {
	e.taint.mu.Lock()
	defer e.taint.mu.Unlock()
	return e.taint.tainted, append([]UntrustedHead(nil), e.taint.heads...), e.taint.task
}

// startPrompt records a new user prompt whose owner-typed part is task. A
// prompt that keeps taint (a sticky session such as jas run or a researcher,
// or an unvouched send) only adds its task: nobody vouched for content
// already read. Pending heads are in heads already, so keeping drops them.
func (e *Executor) startPrompt(task string, keep bool) {
	task = e.redact(task)
	e.taint.mu.Lock()
	defer e.taint.mu.Unlock()
	if keep {
		e.taint.task = joinTask(e.taint.task, task)
		e.taint.pending = nil
		e.taint.seeded = false
		return
	}
	wasSeeded := e.taint.seeded
	e.taint.seeded = false
	e.taint.tainted = wasSeeded
	e.taint.heads = nil
	e.taint.task = task
	if len(e.taint.pending) > 0 {
		e.taint.tainted = true
		e.taint.heads = e.taint.pending
		e.taint.pending = nil
	}
}

// addSteer appends steering text to the task; the human was present, but
// steering does not vouch for content already read.
func (e *Executor) addSteer(text string) {
	text = e.redact(text)
	e.taint.mu.Lock()
	defer e.taint.mu.Unlock()
	e.taint.task = joinTask(e.taint.task, text)
}

func (e *Executor) redact(text string) string {
	if e.Redact != nil {
		return e.Redact(text)
	}
	return text
}

func joinTask(task, text string) string {
	if text == "" {
		return task
	}
	if task == "" {
		return text
	}
	return task + taintTaskSep + text
}

// cutUTF8 cuts s to at most n bytes without splitting a rune.
func cutUTF8(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// restoreTaint puts a resumed session back in the tainted state its log
// recorded. The heads go through Taint so a resumed session obeys the same
// caps as a live one; it taints even with no heads.
func (e *Executor) restoreTaint(heads []UntrustedHead) {
	e.taint.mu.Lock()
	e.taint.tainted = true
	e.taint.mu.Unlock()
	for _, h := range heads {
		e.Taint(h)
	}
}
