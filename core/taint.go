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

// TaintDelivered is Taint for a report that rides the next prompt: that
// prompt is not a human vouching for it, so startPrompt re-applies h after
// clearing.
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

func (e *Executor) taintSnapshot() (bool, []UntrustedHead, string) {
	e.taint.mu.Lock()
	defer e.taint.mu.Unlock()
	return e.taint.tainted, append([]UntrustedHead(nil), e.taint.heads...), e.taint.task
}

// startPrompt records a new user prompt. A sticky session (jas run,
// researchers) never clears taint: nobody is there to vouch for the next
// prompt.
func (e *Executor) startPrompt(text string, sticky bool) {
	text = e.redact(text)
	e.taint.mu.Lock()
	defer e.taint.mu.Unlock()
	if sticky {
		e.taint.task = joinTask(e.taint.task, text)
		return
	}
	e.taint.tainted = false
	e.taint.heads = nil
	e.taint.task = text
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
