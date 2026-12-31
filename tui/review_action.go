package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jasonli0226/jas-agent/core"
)

// actionOnceNotice answers "always" on an action review: a verdict is about
// one call, so no grant can stand in for the next check.
const actionOnceNotice = "guard-checked calls can't get an always grant; allowed once"

var _ core.ActionReviewer = (*Gate)(nil)

// actionByVerdict decides without a prompt when it can. A standing grant
// covers only unsure: flagged and unavailable verdicts always ask. who
// prefixes its notice, naming a subagent so it does not read as the main
// session's.
func (g *Gate) actionByVerdict(who string, t core.Tool, args json.RawMessage, a core.UntrustedAction) (core.Decision, bool) {
	return g.actionByVerdictAt(g.Level(), who, t, args, a)
}

func (g *Gate) actionByVerdictAt(level core.Level, who string, t core.Tool, args json.RawMessage, a core.UntrustedAction) (core.Decision, bool) {
	v := a.Verdict
	switch {
	case v.Class == core.VerdictClean:
		g.send(noticeMsg{who + g.cleanActionNotice(t, v)})
		return core.AutoGranted, true
	case level == core.Never:
		return core.Unavailable, true
	case v.Class == core.VerdictUnsure && !core.MustAsk(t) && g.Grants().Covers(t.Name(), args):
		return core.AutoGranted, true
	}
	return core.Denied, false
}

func (g *Gate) cleanActionNotice(t core.Tool, v *core.Verdict) string {
	var top float64
	for _, s := range v.Scores {
		top = max(top, s)
	}
	return core.Sanitize(g.redact("checked " + t.Name() + ": clean (" + v.Model + ", top " + fmt.Sprintf("%.2f", top) + ")"))
}

// ReviewAction implements core.ActionReviewer. Like Review, prompts take
// g.ask and the standing grants are re-read after the wait.
func (g *Gate) ReviewAction(ctx context.Context, t core.Tool, args json.RawMessage, a core.UntrustedAction) (core.Decision, error) {
	if d, ok := g.actionByVerdict("", t, args, a); ok {
		return d, nil
	}
	if err := ctx.Err(); err != nil {
		return core.Denied, err
	}
	select {
	case g.ask <- struct{}{}:
	case <-ctx.Done():
		return core.Denied, ctx.Err()
	}
	defer func() { <-g.ask }()
	if d, ok := g.actionByVerdict("", t, args, a); ok {
		return d, nil
	}
	reply := make(chan string, 1)
	msg := g.actionPrompt(t, a)
	msg.reply = reply
	g.send(msg)
	select {
	case <-ctx.Done():
		return core.Denied, ctx.Err()
	case text := <-reply:
		return g.decideAction("", text), nil
	}
}

func (g *Gate) decideAction(who, text string) core.Decision {
	switch classifyReply(text) {
	case replyYes:
		return core.Granted
	case replyAlways:
		g.send(noticeMsg{who + actionOnceNotice})
		return core.Granted
	}
	return core.Denied
}

// actionPrompt builds the prompt for an action review: what the guard
// scored (already redacted by core), redacted again, then sanitized.
func (g *Gate) actionPrompt(t core.Tool, a core.UntrustedAction) approvalMsg {
	clean := func(s string) string { return core.Sanitize(g.redact(s)) }
	var b strings.Builder
	b.WriteString("review " + clean(t.Name()) + " after untrusted content: " + core.CapSummary(core.SanitizeLine(g.redact(a.Args))))
	if v := a.Verdict; v != nil {
		b.WriteString("\n  " + clean(core.VerdictLine(v)))
		if v.Class == core.VerdictFlagged {
			b.WriteString("\n  WARNING: flagged " + clean(strings.Join(core.FlaggedKeys(v), ", ")))
		}
	}
	b.WriteString("\nallow this call? [y/N]")
	return approvalMsg{prompt: b.String()}
}

var _ core.ActionReviewer = (*taskGate)(nil)

// ReviewAction implements core.ActionReviewer for a subagent: parked for
// background subagents and live inline (on g.ask) for foreground subagents;
// withdrawn on ctx done.
func (t *taskGate) ReviewAction(ctx context.Context, tl core.Tool, args json.RawMessage, a core.UntrustedAction) (core.Decision, error) {
	who := t.who()
	if d, ok := t.g.actionByVerdictAt(t.effectiveLevel(), who, tl, args, a); ok {
		return d, nil
	}
	if err := ctx.Err(); err != nil {
		return core.Denied, err
	}
	if !t.parked {
		select {
		case t.g.ask <- struct{}{}:
		case <-ctx.Done():
			return core.Denied, ctx.Err()
		}
		defer func() { <-t.g.ask }()
		if d, ok := t.g.actionByVerdictAt(t.effectiveLevel(), who, tl, args, a); ok {
			return d, nil
		}
	}
	t.waiting(true)
	defer t.waiting(false)
	reply := make(chan string, 1)
	msg := t.g.actionPrompt(tl, a)
	msg.reply = reply
	msg.prompt = who + msg.prompt
	msg.task = t.id
	msg.foreground = !t.parked
	t.g.send(msg)
	select {
	case <-ctx.Done():
		t.g.send(approvalGoneMsg{reply: reply})
		return core.Denied, ctx.Err()
	case text := <-reply:
		return t.g.decideAction(who, text), nil
	}
}
