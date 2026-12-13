package providers

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
)

type orderItem struct {
	text     *strings.Builder
	thinking *ContentBlock
	call     int // tool call index, when text and thinking are nil
}

type pendingCall struct {
	id, name string
	args     strings.Builder
}

// Accumulator folds StreamEvents into a complete assistant Message.
type Accumulator struct {
	// order records text runs, thinking blocks and first sight of each tool
	// call as they arrive. It is used only when the message has thinking:
	// the API checks a thinking turn against what it sent, so its blocks
	// keep their order. Other messages keep the text-then-tools layout.
	order    []orderItem
	thinking bool
	text     strings.Builder
	calls    map[int]*pendingCall
	finish   string
}

// Add folds one event into the accumulator.
func (a *Accumulator) Add(ev StreamEvent) {
	a.text.WriteString(ev.Text)
	if ev.Text != "" {
		if n := len(a.order); n == 0 || a.order[n-1].text == nil {
			a.order = append(a.order, orderItem{text: &strings.Builder{}})
		}
		a.order[len(a.order)-1].text.WriteString(ev.Text)
	}
	if ev.Thinking != nil {
		b := *ev.Thinking
		a.thinking = true
		a.order = append(a.order, orderItem{thinking: &b})
	}
	if ev.FinishReason != "" {
		a.finish = ev.FinishReason
	}
	d := ev.ToolCallDelta
	if d == nil {
		return
	}
	if a.calls == nil {
		a.calls = make(map[int]*pendingCall)
	}
	c := a.calls[d.Index]
	if c == nil {
		c = &pendingCall{}
		a.calls[d.Index] = c
		a.order = append(a.order, orderItem{call: d.Index})
	}
	if c.id == "" {
		c.id = d.ID
	}
	if c.name == "" {
		c.name = d.Name
	}
	c.args.WriteString(d.ArgsFragment)
}

// FinishReason is the stream's finish_reason ("" if none arrived yet).
func (a *Accumulator) FinishReason() string { return a.finish }

// Done returns the assistant message and its tool_use blocks (in index order).
// It errors if a tool call never received a name or an id.
func (a *Accumulator) Done() (Message, []ContentBlock, error) {
	msg := Message{Role: RoleAssistant}
	if a.text.Len() > 0 && !a.thinking {
		msg.Content = append(msg.Content, ContentBlock{Type: BlockText, Text: a.text.String()})
	}

	idx := make([]int, 0, len(a.calls))
	for i := range a.calls {
		idx = append(idx, i)
	}
	sort.Ints(idx)

	var uses []ContentBlock
	byIndex := map[int]ContentBlock{}
	for _, i := range idx {
		c := a.calls[i]
		if c.name == "" {
			return Message{}, nil, fmt.Errorf("tool call %d: %w", i, errMissingName)
		}
		if c.id == "" {
			return Message{}, nil, fmt.Errorf("tool call %d: %w", i, errMissingID)
		}
		args := c.args.String()
		if strings.TrimSpace(args) == "" {
			args = "{}"
		}
		u := ContentBlock{
			Type:      BlockToolUse,
			ToolUseID: c.id,
			Name:      c.name,
			Input:     json.RawMessage(args),
		}
		uses = append(uses, u)
		byIndex[i] = u
	}
	if !a.thinking {
		msg.Content = append(msg.Content, uses...)
		return msg, uses, nil
	}
	for _, it := range a.order {
		switch {
		case it.thinking != nil:
			msg.Content = append(msg.Content, *it.thinking)
		case it.text != nil:
			msg.Content = append(msg.Content, ContentBlock{Type: BlockText, Text: it.text.String()})
		default:
			msg.Content = append(msg.Content, byIndex[it.call])
		}
	}
	return msg, uses, nil
}

var (
	errMissingName = errors.New("missing tool name")
	errMissingID   = errors.New("missing tool call id")
)
