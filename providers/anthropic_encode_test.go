package providers

import (
	"encoding/json"
	"strings"
	"testing"
)

// encodeMap encodes req and decodes it to a generic map for assertions.
func encodeMap(t *testing.T, req Request, cache CacheMode) (map[string]any, bool) {
	t.Helper()
	body, carries := encodeAnthropic(req, cache, "")
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m, carries
}

func userText(s string) Message {
	return Message{Role: RoleUser, Content: []ContentBlock{{Type: BlockText, Text: s}}}
}

func hasCache(v any) bool {
	m, ok := v.(map[string]any)
	return ok && m["cache_control"] != nil
}

func TestEncodeAnthropic_SystemAndTools(t *testing.T) {
	req := Request{Model: "claude-opus-5-5", System: "be brief", Messages: []Message{userText("hi")},
		Tools: []ToolSpec{{Name: "read", Description: "read a file", Schema: json.RawMessage(`{"type":"object"}`)}}}
	m, _ := encodeMap(t, req, CacheAuto)
	sys := m["system"].([]any)
	if len(sys) != 1 || sys[0].(map[string]any)["text"] != "be brief" || !hasCache(sys[0]) {
		t.Fatalf("system = %v", sys)
	}
	tool := m["tools"].([]any)[0].(map[string]any)
	if tool["name"] != "read" || tool["description"] != "read a file" || tool["input_schema"] == nil {
		t.Fatalf("tool = %v", tool)
	}
	if m["stream"] != true || m["max_tokens"] != float64(anthropicDefaultMaxTokens) {
		t.Fatalf("stream %v max_tokens %v", m["stream"], m["max_tokens"])
	}
	req.MaxTokens = 900
	if m, _ = encodeMap(t, req, CacheAuto); m["max_tokens"] != float64(900) {
		t.Fatalf("max_tokens = %v", m["max_tokens"])
	}
}

func TestEncodeAnthropic_ToolResultsAndRoleMerge(t *testing.T) {
	req := Request{Model: "m", Messages: []Message{
		userText("do it"),
		{Role: RoleAssistant, Content: []ContentBlock{{Type: BlockToolUse, ToolUseID: "a", Name: "ls", Input: json.RawMessage(`{}`)}, {Type: BlockToolUse, ToolUseID: "b", Name: "ls", Input: json.RawMessage(`{}`)}}},
		{Role: RoleTool, Content: []ContentBlock{{Type: BlockToolResult, ToolUseID: "a", Text: "ok"}}},
		{Role: RoleTool, Content: []ContentBlock{{Type: BlockToolResult, ToolUseID: "b", Text: "boom", IsError: true}}},
		userText("next"),
	}}
	m, _ := encodeMap(t, req, CacheOff)
	msgs := m["messages"].([]any)
	var roles []string
	for _, x := range msgs {
		roles = append(roles, x.(map[string]any)["role"].(string))
	}
	if len(roles) != 3 || roles[0] != "user" || roles[1] != "assistant" || roles[2] != "user" {
		t.Fatalf("roles = %v", roles)
	}
	last := msgs[2].(map[string]any)["content"].([]any)
	if len(last) != 3 || last[0].(map[string]any)["type"] != "tool_result" || last[1].(map[string]any)["is_error"] != true || last[2].(map[string]any)["type"] != "text" {
		t.Fatalf("merged user content = %v", last)
	}
}

func TestEncodeAnthropic_CacheMarkers(t *testing.T) {
	origin := ThinkingOrigin(anthropicAPI, "m")
	req := Request{Model: "m", System: "s", Messages: []Message{
		userText("one"),
		{Role: RoleAssistant, Content: []ContentBlock{{Type: BlockText, Text: "two"}, {Type: BlockThinking, Text: "t", Signature: "sig", Origin: origin}}},
		userText("three"),
	}}
	m, _ := encodeMap(t, req, CacheOn)
	msgs := m["messages"].([]any)
	content := func(i int) []any { return msgs[i].(map[string]any)["content"].([]any) }
	if hasCache(content(0)[0]) {
		t.Error("first message should not be marked")
	}
	asst := content(1)
	if !hasCache(asst[0]) || hasCache(asst[1]) {
		t.Errorf("assistant marker must skip the thinking block: %v", asst)
	}
	if !hasCache(content(2)[0]) {
		t.Error("last message should be marked")
	}
	m, _ = encodeMap(t, req, CacheOff)
	b, _ := json.Marshal(m)
	if strings.Contains(string(b), "cache_control") {
		t.Fatalf("CacheOff still marks: %s", b)
	}
}

func TestEncodeAnthropic_Effort(t *testing.T) {
	req := Request{Model: "m", Messages: []Message{userText("q")}, ReasoningEffort: "low"}
	m, _ := encodeMap(t, req, CacheOff)
	if m["output_config"].(map[string]any)["effort"] != "low" {
		t.Fatalf("output_config = %v", m["output_config"])
	}
	th := m["thinking"].(map[string]any)
	if th["type"] != "adaptive" || th["display"] != "summarized" || th["block_binding"].(map[string]any)["prefix_mismatch_behavior"] != "drop_block" {
		t.Fatalf("thinking = %v", th)
	}
	req.ReasoningEffort = "off"
	m, _ = encodeMap(t, req, CacheOff)
	if m["output_config"].(map[string]any)["effort"] != "low" || m["thinking"] != nil {
		t.Fatalf("off: output_config %v thinking %v", m["output_config"], m["thinking"])
	}
	req.ReasoningEffort = ""
	m, _ = encodeMap(t, req, CacheOff)
	if m["output_config"] != nil || m["thinking"] != nil {
		t.Fatalf("unset: output_config %v thinking %v", m["output_config"], m["thinking"])
	}
}

func TestEncodeAnthropic_ThinkingOrigin(t *testing.T) {
	mine := ThinkingOrigin(anthropicAPI, "claude-opus-5-5")
	req := Request{Model: "claude-opus-5-5", Messages: []Message{
		userText("q"),
		{Role: RoleAssistant, Content: []ContentBlock{
			{Type: BlockThinking, Text: "plan", Signature: "sig", Origin: mine},
			{Type: BlockThinking, Signature: "data", Redacted: true, Origin: mine},
			{Type: BlockText, Text: "a"},
		}},
		userText("more"),
	}}
	m, carries := encodeMap(t, req, CacheOff)
	if !carries || m["thinking"] == nil {
		t.Fatalf("carries %v thinking %v", carries, m["thinking"])
	}
	asst := m["messages"].([]any)[1].(map[string]any)["content"].([]any)
	b0, b1 := asst[0].(map[string]any), asst[1].(map[string]any)
	if b0["type"] != "thinking" || b0["thinking"] != "plan" || b0["signature"] != "sig" {
		t.Fatalf("thinking block = %v", b0)
	}
	if b1["type"] != "redacted_thinking" || b1["data"] != "data" {
		t.Fatalf("redacted block = %v", b1)
	}
	req.Model = "claude-sonnet-5-5"
	m, carries = encodeMap(t, req, CacheOff)
	asst = m["messages"].([]any)[1].(map[string]any)["content"].([]any)
	if carries || len(asst) != 1 {
		t.Fatalf("another model's blocks were sent: carries %v content %v", carries, asst)
	}
}

func TestEncodeAnthropic_ToolChoiceNone(t *testing.T) {
	req := Request{Model: "m", Messages: []Message{userText("q")}, ToolChoice: "none"}
	m, _ := encodeMap(t, req, CacheOff)
	if m["tool_choice"].(map[string]any)["type"] != "none" {
		t.Fatalf("tool_choice = %v", m["tool_choice"])
	}
	req.ToolChoice = ""
	if m, _ = encodeMap(t, req, CacheOff); m["tool_choice"] != nil {
		t.Fatalf("tool_choice = %v", m["tool_choice"])
	}
}

// Opus omits thinking text by default: the block still needs its thinking key.
func TestEncodeAnthropic_EmptyThinkingKeepsField(t *testing.T) {
	req := Request{Model: "m", Messages: []Message{
		userText("q"),
		{Role: RoleAssistant, Content: []ContentBlock{{Type: BlockThinking, Signature: "sig", Origin: ThinkingOrigin(anthropicAPI, "m")}, {Type: BlockText, Text: "a"}}},
		userText("more"),
	}}
	m, _ := encodeMap(t, req, CacheOff)
	blk := m["messages"].([]any)[1].(map[string]any)["content"].([]any)[0].(map[string]any)
	if v, ok := blk["thinking"]; !ok || v != "" {
		t.Fatalf("thinking block = %v, want an empty thinking field", blk)
	}
}

// off keeps thinking blocks sendable (drop_block rides in the thinking
// settings) but does not ask for summaries to stream.
func TestEncodeAnthropic_OffWithThinkingBlocksOmitsDisplay(t *testing.T) {
	req := Request{Model: "m", ReasoningEffort: "off", Messages: []Message{
		userText("q"),
		{Role: RoleAssistant, Content: []ContentBlock{{Type: BlockThinking, Signature: "sig", Origin: ThinkingOrigin(anthropicAPI, "m")}, {Type: BlockText, Text: "a"}}},
		userText("more"),
	}}
	m, _ := encodeMap(t, req, CacheOff)
	th := m["thinking"].(map[string]any)
	if th["display"] != "omitted" || th["block_binding"].(map[string]any)["prefix_mismatch_behavior"] != "drop_block" {
		t.Fatalf("thinking = %v", th)
	}
	if m["output_config"].(map[string]any)["effort"] != "low" {
		t.Fatalf("output_config = %v", m["output_config"])
	}
}

func TestEncodeAnthropic_AdjacentAssistantMerge(t *testing.T) {
	req := Request{Model: "m", Messages: []Message{
		userText("q"),
		{Role: RoleAssistant, Content: []ContentBlock{{Type: BlockText, Text: "one"}}},
		{Role: RoleAssistant, Content: []ContentBlock{{Type: BlockText, Text: "two"}}},
		userText("more"),
	}}
	m, _ := encodeMap(t, req, CacheOff)
	msgs := m["messages"].([]any)
	if len(msgs) != 3 {
		t.Fatalf("messages = %v, want user/assistant/user", msgs)
	}
	asst := msgs[1].(map[string]any)
	content := asst["content"].([]any)
	if asst["role"] != "assistant" || len(content) != 2 || content[0].(map[string]any)["text"] != "one" || content[1].(map[string]any)["text"] != "two" {
		t.Fatalf("merged assistant = %v", asst)
	}
}
