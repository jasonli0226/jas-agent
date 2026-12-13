package providers

import (
	"encoding/json"
	"fmt"
	"strings"
)

type antEvent struct {
	Type    string `json:"type"`
	Index   int    `json:"index"`
	Message struct {
		Usage antUsage `json:"usage"`
	} `json:"message"`
	ContentBlock struct {
		Type string `json:"type"`
		ID   string `json:"id"`
		Name string `json:"name"`
		Data string `json:"data"`
	} `json:"content_block"`
	Delta struct {
		Type        string `json:"type"`
		Text        string `json:"text"`
		Thinking    string `json:"thinking"`
		Signature   string `json:"signature"`
		PartialJSON string `json:"partial_json"`
		StopReason  string `json:"stop_reason"`
	} `json:"delta"`
	Usage antUsage `json:"usage"`
	Error struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
}

type antUsage struct {
	InputTokens              int `json:"input_tokens"`
	OutputTokens             int `json:"output_tokens"`
	CacheReadInputTokens     int `json:"cache_read_input_tokens"`
	CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
}

type antThinkingBuf struct {
	redacted        bool
	text, signature strings.Builder
	data            string
}

// antParser turns one Messages stream's events into StreamEvents. Input
// usage arrives in message_start and output usage in message_delta; jas
// reports them together.
type antParser struct {
	origin   string
	input    antUsage
	thinking map[int]*antThinkingBuf
	sawText  bool
	finished bool // message_stop arrived
}

// pause_turn comes only with server tools, which jas does not send; it
// would fall to "stop".
var antFinish = map[string]string{
	"end_turn": "stop", "stop_sequence": "stop", "tool_use": "tool_calls", "max_tokens": "length", "refusal": "stop",
}

func (p *antParser) parse(payload []byte) ([]StreamEvent, error) {
	var e antEvent
	if err := json.Unmarshal(payload, &e); err != nil {
		return nil, fmt.Errorf("parse event: %w", err)
	}
	switch e.Type {
	case "message_start":
		p.input = e.Message.Usage
	case "content_block_start":
		switch e.ContentBlock.Type {
		case BlockToolUse:
			return []StreamEvent{{ToolCallDelta: &ToolCallDelta{Index: e.Index, ID: e.ContentBlock.ID, Name: e.ContentBlock.Name}}}, nil
		case BlockThinking, "redacted_thinking":
			if p.thinking == nil {
				p.thinking = map[int]*antThinkingBuf{}
			}
			p.thinking[e.Index] = &antThinkingBuf{redacted: e.ContentBlock.Type == "redacted_thinking", data: e.ContentBlock.Data}
		}
	case "content_block_delta":
		return p.delta(e), nil
	case "content_block_stop":
		if b := p.thinking[e.Index]; b != nil {
			delete(p.thinking, e.Index)
			blk := ContentBlock{Type: BlockThinking, Text: b.text.String(), Signature: b.signature.String(), Origin: p.origin}
			if b.redacted {
				blk = ContentBlock{Type: BlockThinking, Signature: b.data, Redacted: true, Origin: p.origin}
			}
			return []StreamEvent{{Thinking: &blk}}, nil
		}
	case "message_delta":
		return p.messageDelta(e), nil
	case "message_stop":
		p.finished = true
	case "error":
		return nil, fmt.Errorf("anthropic stream error: %s: %s", e.Error.Type, e.Error.Message)
	}
	return nil, nil
}

func (p *antParser) delta(e antEvent) []StreamEvent {
	switch e.Delta.Type {
	case "text_delta":
		if e.Delta.Text != "" {
			p.sawText = true
		}
		return []StreamEvent{{Text: e.Delta.Text}}
	case "thinking_delta":
		if b := p.thinking[e.Index]; b != nil {
			b.text.WriteString(e.Delta.Thinking)
		}
		return []StreamEvent{{Reasoning: e.Delta.Thinking}}
	case "signature_delta":
		if b := p.thinking[e.Index]; b != nil {
			b.signature.WriteString(e.Delta.Signature)
		}
	case "input_json_delta":
		return []StreamEvent{{ToolCallDelta: &ToolCallDelta{Index: e.Index, ArgsFragment: e.Delta.PartialJSON}}}
	}
	return nil
}

func (p *antParser) messageDelta(e antEvent) []StreamEvent {
	in := p.input
	evs := []StreamEvent{{Usage: &Usage{
		PromptTokens: in.InputTokens + in.CacheReadInputTokens + in.CacheCreationInputTokens,
		CachedTokens: in.CacheReadInputTokens, CacheWriteTokens: in.CacheCreationInputTokens,
		CompletionTokens: e.Usage.OutputTokens,
	}}}
	reason := e.Delta.StopReason
	if reason == "" {
		return evs
	}
	if reason == "refusal" && !p.sawText {
		// An empty answer would read as success; say why it is empty.
		evs = append(evs, StreamEvent{Text: "(the model declined to answer: refusal)"})
	}
	finish, ok := antFinish[reason]
	if !ok {
		finish = "stop"
	}
	return append(evs, StreamEvent{FinishReason: finish})
}
