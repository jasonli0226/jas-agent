// Package providers defines provider-neutral request/stream types and the
// helpers (SSE reader, tool-call accumulator) shared by provider adapters.
package providers

import (
	"context"
	"encoding/json"
)

// Role is the author of a message.
type Role string

const (
	RoleSystem    Role = "system"
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleTool      Role = "tool"
)

// Content block types.
const (
	BlockText       = "text"
	BlockToolUse    = "tool_use"
	BlockToolResult = "tool_result"
	BlockThinking   = "thinking"
)

// ContentBlock is one piece of message content.
type ContentBlock struct {
	Type      string // BlockText | BlockToolUse | BlockToolResult | BlockThinking
	Text      string
	ToolUseID string
	Name      string
	Input     json.RawMessage
	IsError   bool
	// BlockThinking: Signature is the opaque signature, or a redacted
	// block's data when Redacted. Origin names the API and model that made
	// it; only that model is sent it back, so one vendor's signatures never
	// reach another.
	Signature string
	Redacted  bool
	Origin    string
}

// ThinkingOrigin is the Origin of thinking blocks made by model over api.
func ThinkingOrigin(api, model string) string { return api + " " + model }

// Message is one conversation turn.
type Message struct {
	Role    Role
	Content []ContentBlock
}

// ToolSpec describes a tool offered to the model.
type ToolSpec struct {
	Name, Description string
	Schema            json.RawMessage
}

// Request is a provider-neutral completion request.
type Request struct {
	Model    string
	System   string
	Tools    []ToolSpec
	Messages []Message
	// MaxTokens caps the response's output tokens; 0 leaves it to the provider.
	MaxTokens int
	// ToolChoice is sent as tool_choice when set ("none" forbids tool calls
	// while keeping Tools for the history's earlier calls); "" omits it.
	ToolChoice string
	// ReasoningEffort caps how hard a reasoning model thinks: "", "off",
	// "low", "medium" or "high". "" omits it (the model's own default);
	// without it, reasoning models like glm can burn tens of thousands of
	// hidden thinking tokens per request.
	ReasoningEffort string
}

// Usage reports token counts for a request. CachedTokens (read from the
// prompt cache) and CacheWriteTokens (written to it) are parts of
// PromptTokens; ReasoningTokens (hidden thinking) is part of
// CompletionTokens.
type Usage struct {
	PromptTokens, CompletionTokens, CachedTokens int
	CacheWriteTokens, ReasoningTokens            int
}

// ToolCallDelta is a fragment of a streamed tool call. ID and Name usually
// arrive only in the first fragment for an Index.
type ToolCallDelta struct {
	Index                  int
	ID, Name, ArgsFragment string
}

// StreamEvent is one provider-neutral streaming event.
type StreamEvent struct {
	Text          string
	Reasoning     string        // thinking delta, for display; history keeps Thinking
	Thinking      *ContentBlock // a complete thinking block, once it has ended
	ToolCallDelta *ToolCallDelta
	Usage         *Usage
	FinishReason  string
}

// Provider streams a completion. The error channel yields at most one error;
// both channels are closed when the stream ends.
type Provider interface {
	Stream(ctx context.Context, req Request) (<-chan StreamEvent, <-chan error)
}

// Rejecter is a Provider that remembers refusals: efforts to stop sending,
// and a callback for when the endpoint refuses a model or effort.
type Rejecter interface {
	SkipEffort(model, effort string)
	SetOnReject(func(kind RejectKind, model, effort, reason string))
}

// ModelLister is a Provider that can list the model ids its endpoint serves.
type ModelLister interface {
	Models(ctx context.Context) ([]string, error)
}
