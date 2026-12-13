package core

import (
	"encoding/json"
	"strings"

	"github.com/jasonli0226/jas-agent/providers"
)

// wireBlock is a providers.ContentBlock as stored in the event log, with
// snake_case keys. The replayer rebuilds the conversation from these.
type wireBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text,omitempty"`
	ToolUseID string          `json:"tool_use_id,omitempty"`
	Name      string          `json:"name,omitempty"`
	Input     json.RawMessage `json:"input,omitempty"`
	// InputRaw holds tool arguments that aren't valid JSON, so a model's
	// malformed call can still be logged and replayed verbatim.
	InputRaw  string `json:"input_raw,omitempty"`
	IsError   bool   `json:"is_error,omitempty"`
	Signature string `json:"signature,omitempty"`
	Redacted  bool   `json:"redacted,omitempty"`
	Origin    string `json:"origin,omitempty"`
}

func toWire(bs []providers.ContentBlock) []wireBlock {
	out := make([]wireBlock, len(bs))
	for i, b := range bs {
		out[i] = wireBlock{Type: b.Type, Text: b.Text, ToolUseID: b.ToolUseID, Name: b.Name, Input: b.Input, IsError: b.IsError,
			Signature: b.Signature, Redacted: b.Redacted, Origin: b.Origin}
		if len(b.Input) > 0 && !json.Valid(b.Input) {
			out[i].Input, out[i].InputRaw = nil, string(b.Input)
		}
	}
	return out
}

// fromWire rebuilds blocks from the log. Tool input comes back as the
// redactor's JSON round-trip left it (compacted, keys reordered), so a resumed
// session's first request may miss the provider's prompt cache once; accepted.
func fromWire(ws []wireBlock) []providers.ContentBlock {
	out := make([]providers.ContentBlock, 0, len(ws))
	for _, w := range ws {
		// The log's redactor may have altered a thinking block's signature or
		// text; the API rejects an altered block outright (drop_block does not
		// cover it), so drop it.
		if w.Type == providers.BlockThinking && (strings.Contains(w.Signature, RedactedMarker) || strings.Contains(w.Text, RedactedMarker)) {
			continue
		}
		b := providers.ContentBlock{Type: w.Type, Text: w.Text, ToolUseID: w.ToolUseID, Name: w.Name, Input: w.Input, IsError: w.IsError,
			Signature: w.Signature, Redacted: w.Redacted, Origin: w.Origin}
		if w.InputRaw != "" {
			b.Input = json.RawMessage(w.InputRaw)
		}
		out = append(out, b)
	}
	return out
}
