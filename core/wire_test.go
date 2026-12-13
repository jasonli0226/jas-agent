package core

import (
	"encoding/json"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
	"github.com/jasonli0226/jas-agent/providers"
)

func TestWire_RoundTrip(t *testing.T) {
	in := []providers.ContentBlock{
		{Type: providers.BlockText, Text: "hello"},
		{Type: providers.BlockToolUse, ToolUseID: "c1", Name: "ls", Input: json.RawMessage(`{"path":"a"}`)},
		{Type: providers.BlockToolResult, ToolUseID: "c1", Text: "boom", IsError: true},
	}
	b, err := json.Marshal(toWire(in))
	assert.NoErr(t, err)
	var ws []wireBlock
	assert.NoErr(t, json.Unmarshal(b, &ws))
	out := fromWire(ws)
	assert.Eq(t, len(out), len(in))
	for i := range in {
		assert.Eq(t, out[i].Type, in[i].Type)
		assert.Eq(t, out[i].Text, in[i].Text)
		assert.Eq(t, out[i].ToolUseID, in[i].ToolUseID)
		assert.Eq(t, out[i].Name, in[i].Name)
		assert.Eq(t, string(out[i].Input), string(in[i].Input))
		assert.Eq(t, out[i].IsError, in[i].IsError)
	}
}

func TestWire_ThinkingRoundTrip(t *testing.T) {
	in := []providers.ContentBlock{
		{Type: providers.BlockThinking, Text: "plan", Signature: "sig", Origin: "anthropic-messages m"},
		{Type: providers.BlockThinking, Signature: "data", Redacted: true, Origin: "anthropic-messages m"},
	}
	got := fromWire(toWire(in))
	if len(got) != 2 || got[0].Text != "plan" || got[0].Signature != "sig" || got[0].Origin != "anthropic-messages m" || !got[1].Redacted || got[1].Signature != "data" {
		t.Fatalf("round trip = %+v", got)
	}
}

// An altered signature is a hard 400 even with drop_block, so a block whose
// signature the redactor touched is dropped on replay.
func TestFromWire_DropsTamperedThinking(t *testing.T) {
	got := fromWire([]wireBlock{
		{Type: providers.BlockThinking, Text: "plan", Signature: "abc[REDACTED:openai_key]def"},
		{Type: providers.BlockThinking, Text: "the key is [REDACTED:exact]", Signature: "sig"},
		{Type: providers.BlockText, Text: "answer"},
	})
	if len(got) != 1 || got[0].Type != providers.BlockText {
		t.Fatalf("got %+v, want only the text block", got)
	}
}
