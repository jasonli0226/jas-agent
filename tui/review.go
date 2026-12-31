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
	return g.reviewCoveredAt(g.Level(), t, r)
}

func (g *Gate) reviewCoveredAt(level core.Level, t core.Tool, r core.UntrustedResult) bool {
	if level == core.Never {
		return true
	}
	return canTrustHost(t, r) && g.Grants().CoversHost(r.Host)
}

// reviewByVerdict decides without a prompt when it can. With a guard verdict:
// at level never only a clean one passes (anything else is Unavailable, which
// core turns into a deny); a clean one passes with a notice; a host grant
// covers only unsure. Without a verdict it is reviewCovered alone.
func (g *Gate) reviewByVerdict(t core.Tool, r core.UntrustedResult) (core.Decision, bool) {
	return g.reviewByVerdictAt(g.Level(), t, r)
}

func (g *Gate) reviewByVerdictAt(level core.Level, t core.Tool, r core.UntrustedResult) (core.Decision, bool) {
	v := r.Verdict
	if v == nil {
		if g.reviewCoveredAt(level, t, r) {
			return core.AutoGranted, true
		}
		return core.Denied, false
	}
	switch {
	case v.Class == core.VerdictClean:
		g.send(noticeMsg{g.cleanNotice(t, r, v)})
		return core.AutoGranted, true
	case level == core.Never:
		return core.Unavailable, true
	case v.Class == core.VerdictUnsure && g.reviewCoveredAt(level, t, r):
		return core.AutoGranted, true
	}
	return core.Denied, false
}

func (g *Gate) cleanNotice(t core.Tool, r core.UntrustedResult, v *core.Verdict) string {
	var top float64
	for _, s := range v.Scores {
		top = max(top, s)
	}
	host := r.Host
	if host == "" {
		host = "(unknown host)"
	}
	return core.Sanitize(g.redact(fmt.Sprintf("checked %s %s: clean (%s, top %.2f)", t.Name(), host, v.Model, top)))
}

// Review implements core.ResultReviewer. Reviews run from concurrent batch
// goroutines, so prompts take g.ask exactly like Allow.
func (g *Gate) Review(ctx context.Context, t core.Tool, args json.RawMessage, r core.UntrustedResult) (core.Decision, error) {
	if d, ok := g.reviewByVerdict(t, r); ok {
		return d, nil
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
	if d, ok := g.reviewByVerdict(t, r); ok {
		return d, nil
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
		} else if t.Name() == "shell" {
			g.send(noticeMsg{g.redact(reviewNoGrantShellNotice)})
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
	lines, total := core.PreviewLines(r.Text)
	var b strings.Builder
	fmt.Fprintf(&b, "review %s: %s  (%s, %d lines)", clean(t.Name()), g.reviewTarget(t, args, r), core.HumanSize(len(r.Text)), total)
	for _, l := range lines {
		b.WriteString("\n  │ " + core.CutRunes(core.SanitizeLine(g.redact(l)), core.ReviewPreviewCols))
	}
	if v := r.Verdict; v != nil {
		b.WriteString("\n  " + clean(core.VerdictLine(v)))
		if v.Class == core.VerdictFlagged {
			b.WriteString("\n  WARNING: the guard flagged this page as likely prompt injection (" + clean(strings.Join(flaggedKeys(v), ", ")) + ")")
		}
	}
	b.WriteString("\n" + choices)
	return approvalMsg{prompt: b.String(), always: always, review: &r}
}

// reviewTarget names what was fetched: "<from → >host<path>" for a page,
// "host<path> · command" for shell output, the query for a search.
func (g *Gate) reviewTarget(t core.Tool, args json.RawMessage, r core.UntrustedResult) string {
	clean := func(s string) string { return core.Sanitize(g.redact(s)) }
	if t.Name() == "shell" {
		var a struct {
			Command string `json:"command"`
		}
		_ = json.Unmarshal(args, &a)
		s := a.Command
		if r.Host != "" {
			s = r.Host + r.Path + " · " + s
		}
		return clean(core.CutRunes(s, core.ReviewPreviewCols))
	}
	if t.Name() != "web_fetch" {
		var a struct {
			Query string `json:"query"`
		}
		_ = json.Unmarshal(args, &a)
		return clean(core.CutRunes(a.Query, core.ReviewPreviewCols))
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
	return clean(core.CutRunes(s, core.ReviewPreviewCols))
}

// Review implements core.ResultReviewer for a subagent: parked for background
// subagents and live inline (on g.ask) for foreground subagents; withdrawn on
// ctx done.
func (t *taskGate) Review(ctx context.Context, tl core.Tool, args json.RawMessage, r core.UntrustedResult) (core.Decision, error) {
	if d, ok := t.g.reviewByVerdictAt(t.effectiveLevel(), tl, r); ok {
		return d, nil
	}
	if !t.parked {
		select {
		case t.g.ask <- struct{}{}:
		case <-ctx.Done():
			return core.Denied, ctx.Err()
		}
		defer func() { <-t.g.ask }()
		if d, ok := t.g.reviewByVerdictAt(t.effectiveLevel(), tl, r); ok {
			return d, nil
		}
	}
	t.waiting(true)
	defer t.waiting(false)
	for {
		msg := t.g.reviewPrompt(tl, args, r)
		reply := make(chan string, 1)
		msg.reply = reply
		msg.prompt = t.who() + msg.prompt
		msg.task = t.id
		msg.foreground = !t.parked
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

func flaggedKeys(v *core.Verdict) []string { return core.FlaggedKeys(v) }
