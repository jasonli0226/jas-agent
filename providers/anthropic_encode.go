package providers

import (
	"encoding/json"
	"net/url"
	"strings"
)

const (
	anthropicAPI     = "anthropic-messages"
	anthropicVersion = "2023-06-01"
	// anthropicThinkingBeta enables thinking.block_binding, which makes the
	// API drop a thinking block whose conversation changed (jas elides and
	// compacts history) instead of failing the request.
	anthropicThinkingBeta     = "thinking-binding-controls-2026-08-01"
	anthropicDefaultMaxTokens = 32000 // the API requires max_tokens; streaming, so no HTTP timeout concern
)

type antCache struct {
	Type string `json:"type"`
}

type antBlock struct {
	Type         string          `json:"type"`
	Text         string          `json:"text,omitempty"`
	ID           string          `json:"id,omitempty"`
	Name         string          `json:"name,omitempty"`
	Input        json.RawMessage `json:"input,omitempty"`
	ToolUseID    string          `json:"tool_use_id,omitempty"`
	Content      string          `json:"content,omitempty"`
	IsError      bool            `json:"is_error,omitempty"`
	Thinking     *string         `json:"thinking,omitempty"` // set on every thinking block: the API requires the key even when empty
	Signature    string          `json:"signature,omitempty"`
	Data         string          `json:"data,omitempty"`
	CacheControl *antCache       `json:"cache_control,omitempty"`
}

type antMessage struct {
	Role    string     `json:"role"`
	Content []antBlock `json:"content"`
}

type antTool struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"input_schema"`
}

type antThinking struct {
	Type         string           `json:"type"`
	Display      string           `json:"display,omitempty"`
	BlockBinding *antBlockBinding `json:"block_binding,omitempty"`
}

type antBlockBinding struct {
	PrefixMismatchBehavior string `json:"prefix_mismatch_behavior"`
}

type antOutputConfig struct {
	Effort string `json:"effort"`
}

type antToolChoice struct {
	Type string `json:"type"`
}

type antRequest struct {
	Model        string           `json:"model"`
	MaxTokens    int              `json:"max_tokens"`
	Stream       bool             `json:"stream"`
	System       []antBlock       `json:"system,omitempty"`
	Messages     []antMessage     `json:"messages"`
	Tools        []antTool        `json:"tools,omitempty"`
	ToolChoice   *antToolChoice   `json:"tool_choice,omitempty"`
	Thinking     *antThinking     `json:"thinking,omitempty"`
	OutputConfig *antOutputConfig `json:"output_config,omitempty"`
}

func isMoonshotEndpoint(baseURL string) bool {
	u, err := url.Parse(baseURL)
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "api.moonshot.ai" || host == "api.moonshot.cn"
}

// encodeAnthropic maps the neutral request to the Messages API body.
// carriesThinking reports whether the request includes prior thinking blocks.
func encodeAnthropic(req Request, cache CacheMode, baseURL string) (body antRequest, carriesThinking bool) {
	body = antRequest{Model: req.Model, MaxTokens: req.MaxTokens, Stream: true}
	if body.MaxTokens <= 0 {
		body.MaxTokens = anthropicDefaultMaxTokens
	}
	marks := cache != CacheOff
	if req.System != "" {
		sys := antBlock{Type: BlockText, Text: req.System}
		if marks {
			sys.CacheControl = &antCache{Type: "ephemeral"}
		}
		body.System = []antBlock{sys}
	}
	origin := ThinkingOrigin(anthropicAPI, req.Model)
	for _, m := range req.Messages {
		role := "user"
		if m.Role == RoleAssistant {
			role = "assistant"
		}
		var blocks []antBlock
		for _, b := range m.Content {
			ab, ok := encodeAnthropicBlock(b, origin)
			if !ok {
				continue
			}
			if b.Type == BlockThinking {
				carriesThinking = true
			}
			blocks = append(blocks, ab)
		}
		if len(blocks) == 0 {
			continue
		}
		// The API requires alternating roles: tool results (role tool in
		// jas) and a following user message share one user turn.
		if n := len(body.Messages); n > 0 && body.Messages[n-1].Role == role {
			body.Messages[n-1].Content = append(body.Messages[n-1].Content, blocks...)
			continue
		}
		body.Messages = append(body.Messages, antMessage{Role: role, Content: blocks})
	}
	if marks {
		markAnthropicCache(body.Messages)
	}
	for _, t := range req.Tools {
		body.Tools = append(body.Tools, antTool{Name: t.Name, Description: t.Description, InputSchema: t.Schema})
	}
	if req.ToolChoice == "none" {
		body.ToolChoice = &antToolChoice{Type: "none"}
	}
	switch req.ReasoningEffort {
	case "low", "medium", "high":
		body.OutputConfig = &antOutputConfig{Effort: req.ReasoningEffort}
	case "off":
		if strings.HasPrefix(req.Model, "kimi-") && isMoonshotEndpoint(baseURL) {
			body.Thinking = &antThinking{Type: "disabled"}
			return body, carriesThinking
		}
		// Current Claude models cannot turn thinking off; the lowest effort
		// is the closest jas can ask for.
		body.OutputConfig = &antOutputConfig{Effort: "low"}
	}
	if carriesThinking || (body.OutputConfig != nil && req.ReasoningEffort != "off") {
		display := "summarized"
		if req.ReasoningEffort == "off" {
			// Sent only so carried blocks get drop_block; off streams no reasoning.
			display = "omitted"
		}
		body.Thinking = &antThinking{Type: "adaptive", Display: display,
			BlockBinding: &antBlockBinding{PrefixMismatchBehavior: "drop_block"}}
	}
	return body, carriesThinking
}

// encodeAnthropicBlock maps one block; ok is false for a block not sent
// (an empty text, or thinking another model made).
func encodeAnthropicBlock(b ContentBlock, origin string) (antBlock, bool) {
	switch b.Type {
	case BlockText:
		return antBlock{Type: BlockText, Text: b.Text}, b.Text != ""
	case BlockToolUse:
		input := b.Input
		if len(input) == 0 || !json.Valid(input) {
			input = json.RawMessage("{}")
		}
		return antBlock{Type: BlockToolUse, ID: b.ToolUseID, Name: b.Name, Input: input}, true
	case BlockToolResult:
		return antBlock{Type: BlockToolResult, ToolUseID: b.ToolUseID, Content: b.Text, IsError: b.IsError}, true
	case BlockThinking:
		if b.Origin != origin {
			return antBlock{}, false
		}
		if b.Redacted {
			return antBlock{Type: "redacted_thinking", Data: b.Signature}, true
		}
		text := b.Text
		return antBlock{Type: BlockThinking, Thinking: &text, Signature: b.Signature}, true
	}
	return antBlock{}, false
}

// markAnthropicCache marks the last cacheable block of each of the last two
// messages, as markCache does for Chat Completions: each request writes the
// history it sent and the next reads it back. Thinking blocks cannot carry
// a marker.
func markAnthropicCache(msgs []antMessage) {
	for i := max(0, len(msgs)-2); i < len(msgs); i++ {
		c := msgs[i].Content
		for j := len(c) - 1; j >= 0; j-- {
			if c[j].Type != BlockThinking && c[j].Type != "redacted_thinking" {
				c[j].CacheControl = &antCache{Type: "ephemeral"}
				break
			}
		}
	}
}
