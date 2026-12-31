package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jasonli0226/jas-agent/core"
)

// researcherPromptIdle is how long the owner must not have pressed a key
// before a researcher's prompt takes the (empty) input box.
const researcherPromptIdle = 1500 * time.Millisecond

// parkedTickMsg re-checks the parked researcher prompts once the owner may
// have stopped typing.
type parkedTickMsg struct{}

// approvalGoneMsg withdraws a parked or open researcher prompt whose call
// ended (ctx done).
type approvalGoneMsg struct{ reply chan<- string }

// taskGate is a subagent's gate: shares Gate's always grants and enforces
// effective level max(g.Level(), minLevel). Background subagents park prompts
// until the chat is idle (parked == true); foreground subagents acquire g.ask
// and open immediately inline during the active turn (parked == false).
type taskGate struct {
	g        *Gate
	id       int
	minLevel core.Level
	parked   bool
	waiting  func(bool)
}

var _ core.Gate = (*taskGate)(nil)

// ForTask is the parked gate for background subagent id at g's level.
func (g *Gate) ForTask(id int, waiting func(bool)) core.Gate {
	return g.ForSubagent(id, core.Never, true, waiting)
}

// ForSubagent returns a gate for subagent id with monotonic approval floor
// minLevel. When parked is true (background subagent), prompts wait until the
// chat is idle; when false (foreground subagent), prompts acquire g.ask and
// open immediately inline.
func (g *Gate) ForSubagent(id int, minLevel core.Level, parked bool, waiting func(bool)) core.Gate {
	if waiting == nil {
		waiting = func(bool) {}
	}
	return &taskGate{g: g, id: id, minLevel: minLevel, parked: parked, waiting: waiting}
}

func (t *taskGate) effectiveLevel() core.Level {
	return max(t.g.Level(), t.minLevel)
}

func (t *taskGate) who() string {
	return fmt.Sprintf("[subagent#%d] ", t.id)
}

// Allow implements core.Gate. Background prompts wait until the chat is idle;
// foreground prompts acquire g.ask and open immediately. On ctx done the
// prompt is withdrawn.
func (t *taskGate) Allow(ctx context.Context, tl core.Tool, args json.RawMessage, preview func() *core.Diff) (core.Decision, error) {
	if t.g.coveredAt(t.effectiveLevel(), tl, args) {
		return core.AutoGranted, nil
	}
	if !t.parked {
		select {
		case t.g.ask <- struct{}{}:
		case <-ctx.Done():
			return core.Denied, ctx.Err()
		}
		defer func() { <-t.g.ask }()
		if t.g.coveredAt(t.effectiveLevel(), tl, args) {
			return core.AutoGranted, nil
		}
	}
	msg, reply := t.g.approval(tl, args, preview)
	msg.prompt = t.who() + msg.prompt
	msg.task = t.id
	msg.foreground = !t.parked
	t.waiting(true)
	defer t.waiting(false)
	t.g.send(msg)
	select {
	case <-ctx.Done():
		t.g.send(approvalGoneMsg{reply: reply})
		return core.Denied, ctx.Err()
	case text := <-reply:
		return t.g.decide(tl, args, text), nil
	}
}
