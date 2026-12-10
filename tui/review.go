package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/jasonli0226/jas-agent/core"
)

const (
	// reviewPreviewLines is how many lines of a fetched page the prompt shows.
	reviewPreviewLines = 5
	// reviewPreviewCols cuts each preview line in the gate, which does not
	// know the terminal width; the chat wraps the prompt to the width after.
	reviewPreviewCols = 200

	hintReview = "approval_review" // first result review prompt

	reviewTip = "y lets the model read it · a or always trusts this host until jas quits · v opens it in your editor · other text denies and steers"
)

var (
	_ core.ResultReviewer = (*Gate)(nil)
	_ core.ResultReviewer = (*taskGate)(nil)
)

// canTrustHost reports whether answering always to a review of t's result can
// record a host grant: web_fetch with a known host. A web_search host is the
// search provider, so a grant would trust every result.
func canTrustHost(t core.Tool, r core.UntrustedResult) bool {
	return t.Name() == "web_fetch" && r.Host != ""
}

// reviewCovered reports whether a result needs no review prompt.
func (g *Gate) reviewCovered(t core.Tool, r core.UntrustedResult) bool {
	if g.Level() == core.Never {
		return true
	}
	return canTrustHost(t, r) && g.Grants().CoversHost(r.Host)
}

// Review implements core.ResultReviewer. Reviews run from concurrent batch
// goroutines, so prompts take g.ask exactly like Allow.
func (g *Gate) Review(ctx context.Context, t core.Tool, args json.RawMessage, r core.UntrustedResult) (core.Decision, error) {
	if g.reviewCovered(t, r) {
		return core.AutoGranted, nil
	}
	if err := ctx.Err(); err != nil { // a dead run gets no prompt
		return core.Denied, err
	}
	select {
	case g.ask <- struct{}{}:
	case <-ctx.Done():
		return core.Denied, ctx.Err()
	}
	defer func() { <-g.ask }()
	// An answer to the prompt we waited behind may have trusted this host.
	if g.reviewCovered(t, r) {
		return core.AutoGranted, nil
	}
	for {
		msg := g.reviewPrompt(t, args, r)
		reply := make(chan string, 1)
		msg.reply = reply
		g.send(msg)
		select {
		case <-ctx.Done():
			return core.Denied, ctx.Err()
		case text := <-reply:
			if classifyReply(text) == replyView {
				if err := g.showPage(ctx, r.Text); err != nil {
					return core.Denied, err
				}
				continue
			}
			return g.decideReview(t, r, text), nil
		}
	}
}

// decideReview turns the answer to a review prompt into a decision,
// recording a host grant on always.
func (g *Gate) decideReview(t core.Tool, r core.UntrustedResult, text string) core.Decision {
	switch classifyReply(text) {
	case replyYes:
		return core.Granted
	case replyAlways:
		if canTrustHost(t, r) {
			grant := g.Grants().AddHost(r.Host)
			g.send(noticeMsg{g.redact("always: " + core.Sanitize(grant) + " (pages from this host until jas quits)")})
		} else {
			g.send(noticeMsg{g.redact(reviewNoGrantNotice)})
		}
		return core.Granted
	}
	return core.Denied
}

// reviewPrompt builds the prompt for a result review; the caller sets reply.
// Every shown string is redacted, then sanitized.
func (g *Gate) reviewPrompt(t core.Tool, args json.RawMessage, r core.UntrustedResult) approvalMsg {
	clean := func(s string) string { return core.Sanitize(g.redact(s)) }
	always := canTrustHost(t, r)
	choices := "[y/N/view]"
	if always {
		choices = "[y/N/always/view]"
	}
	lines, total := previewLines(r.Text)
	var b strings.Builder
	fmt.Fprintf(&b, "review %s: %s  (%s, %d lines)", clean(t.Name()), g.reviewTarget(t, args, r), humanSize(len(r.Text)), total)
	for _, l := range lines {
		b.WriteString("\n  │ " + cutRunes(core.SanitizeLine(g.redact(l)), reviewPreviewCols))
	}
	b.WriteString("\n" + choices)
	return approvalMsg{prompt: b.String(), always: always, review: &r}
}

// reviewTarget names what was fetched: "<from → >host<path>" for a page, the
// query for a search.
func (g *Gate) reviewTarget(t core.Tool, args json.RawMessage, r core.UntrustedResult) string {
	clean := func(s string) string { return core.Sanitize(g.redact(s)) }
	if t.Name() != "web_fetch" {
		var a struct {
			Query string `json:"query"`
		}
		_ = json.Unmarshal(args, &a)
		return clean(cutRunes(a.Query, reviewPreviewCols))
	}
	var a struct {
		URL string `json:"url"`
	}
	_ = json.Unmarshal(args, &a)
	path := r.Path
	if r.Host == "" { // no final URL: fall back to the requested one
		if u, err := url.Parse(a.URL); err == nil {
			path, r.Host = u.EscapedPath(), u.Hostname()
		}
	}
	s := r.Host + path
	if r.From != "" {
		s = r.From + " → " + s
	}
	return clean(cutRunes(s, reviewPreviewCols))
}

// previewLines returns the first reviewPreviewLines lines of text and the
// line count (a trailing newline does not add one).
func previewLines(text string) ([]string, int) {
	if text == "" {
		return nil, 0
	}
	var out []string
	rest := text
	for len(out) < reviewPreviewLines && rest != "" {
		var l string
		l, rest, _ = strings.Cut(rest, "\n")
		out = append(out, l)
	}
	n := strings.Count(strings.TrimSuffix(text, "\n"), "\n") + 1
	return out, n
}

// cutRunes cuts s to max runes, marking the cut.
func cutRunes(s string, max int) string {
	if r := []rune(s); len(r) > max {
		return string(r[:max-1]) + "…"
	}
	return s
}

// humanSize writes n bytes as B, KB or MB.
func humanSize(n int) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	}
	return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
}

// Review implements core.ResultReviewer for a researcher: the prompt is
// parked with the chat exactly like Allow's, and withdrawn on ctx done.
func (t *taskGate) Review(ctx context.Context, tl core.Tool, args json.RawMessage, r core.UntrustedResult) (core.Decision, error) {
	if t.g.reviewCovered(tl, r) {
		return core.AutoGranted, nil
	}
	t.waiting(true)
	defer t.waiting(false)
	for {
		msg := t.g.reviewPrompt(tl, args, r)
		reply := make(chan string, 1)
		msg.reply = reply
		msg.prompt = fmt.Sprintf("[research#%d] %s", t.id, msg.prompt)
		msg.task = t.id
		t.g.send(msg)
		select {
		case <-ctx.Done():
			t.g.send(approvalGoneMsg{reply: reply})
			return core.Denied, ctx.Err()
		case text := <-reply:
			if classifyReply(text) == replyView {
				if err := t.g.showPage(ctx, r.Text); err != nil {
					t.g.send(approvalGoneMsg{reply: reply})
					return core.Denied, err
				}
				continue
			}
			return t.g.decideReview(tl, r, text), nil
		}
	}
}
