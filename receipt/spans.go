package receipt

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/jasonli0226/jas-agent/core"
)

// SpanExport is one session log as an OpenTelemetry trace.
type SpanExport struct {
	Body            []byte // OTLP ExportTraceServiceRequest, JSON encoding
	SessionID       string
	Spans           int
	Incomplete      bool // the last open has no session_ended
	UnreadableLines int
}

// OTLP enum values (opentelemetry-proto trace.proto).
const (
	otlpKindInternal = 1
	otlpKindClient   = 3
	otlpStatusError  = 2
)

const statusInterrupted = "interrupted"

type otlpValue struct {
	String *string `json:"stringValue,omitempty"`
	Int    *string `json:"intValue,omitempty"` // int64 is a string in proto JSON
	Bool   *bool   `json:"boolValue,omitempty"`
}

type otlpAttr struct {
	Key   string    `json:"key"`
	Value otlpValue `json:"value"`
}

type otlpStatus struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type otlpSpan struct {
	TraceID  string      `json:"traceId"`
	SpanID   string      `json:"spanId"`
	ParentID string      `json:"parentSpanId,omitempty"`
	Name     string      `json:"name"`
	Kind     int         `json:"kind"`
	Start    string      `json:"startTimeUnixNano"`
	End      string      `json:"endTimeUnixNano"`
	Attrs    []otlpAttr  `json:"attributes"`
	Status   *otlpStatus `json:"status,omitempty"`
}

func strAttr(k, v string) otlpAttr { return otlpAttr{k, otlpValue{String: &v}} }
func boolAttr(k string, v bool) otlpAttr {
	return otlpAttr{k, otlpValue{Bool: &v}}
}
func intAttr(k string, v int) otlpAttr {
	s := strconv.Itoa(v)
	return otlpAttr{k, otlpValue{Int: &s}}
}

// fail marks the span as an error; status is an enum from the log, never text.
func (s *otlpSpan) fail(status string) {
	s.Status = &otlpStatus{Code: otlpStatusError, Message: status}
	s.Attrs = append(s.Attrs, strAttr("error.type", status))
}

type spanEvent struct {
	SessionID        string          `json:"session_id"`
	JasVersion       string          `json:"jas_version"`
	Model            string          `json:"model"`
	Provider         string          `json:"provider"`
	CallID           string          `json:"call_id"`
	Tool             string          `json:"tool"`
	Args             json.RawMessage `json:"args"`
	Status           string          `json:"status"`
	ExitCode         *int            `json:"exit_code"`
	Output           string          `json:"output"`
	Text             string          `json:"text"`
	Summary          string          `json:"summary"`
	FinishReason     string          `json:"finish_reason"`
	Content          []spanBlock     `json:"content"`
	PromptTokens     int             `json:"prompt_tokens"`
	CompletionTokens int             `json:"completion_tokens"`
	CachedTokens     int             `json:"cached_tokens"`
	CacheWriteTokens int             `json:"cache_write_tokens"`
	ReasoningTokens  int             `json:"reasoning_tokens"`
	Usage            *struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
	} `json:"usage"`
}

type spanBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	ToolUseID string          `json:"tool_use_id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	InputRaw  string          `json:"input_raw"`
}

type genAIPart struct {
	Type      string `json:"type"`
	Content   string `json:"content,omitempty"`
	ID        string `json:"id,omitempty"`
	Name      string `json:"name,omitempty"`
	Arguments string `json:"arguments,omitempty"`
}

type genAIMessage struct {
	Role         string      `json:"role"`
	Parts        []genAIPart `json:"parts"`
	FinishReason string      `json:"finish_reason,omitempty"`
}

type openCall struct {
	eventID, callID, tool string
	at                    time.Time
	args                  json.RawMessage
}

type spanBuilder struct {
	redact          func(string) string // nil: leave message text out
	key             string              // what trace and span ids derive from
	sessionID       string
	version         string
	model, provider string
	spans           []*otlpSpan
	first, last     time.Time
	requestFrom     time.Time // the latest event a model request can follow
	reply           *otlpSpan // the chat span waiting for its assistant_message
	input           []genAIMessage
	running         []openCall
	closed          map[string]bool // calls a crash cut off, already exported
	ended           *spanEvent
}

// Spans turns a session log into one OTLP trace: a root span for the session,
// one span per model reply and one per tool call. With a nil redact, no text
// from the conversation, the tools or the project is included. Otherwise
// message text, tool arguments and tool output are added, each through redact.
func Spans(r io.Reader, redact func(string) string) (SpanExport, error) {
	b := &spanBuilder{redact: redact, closed: map[string]bool{}, last: time.Unix(0, 0)}
	var verr error
	unreadable, err := eachEvent(r, func(line int, h header, raw []byte) bool {
		if h.V > core.EventVersion {
			verr = &NewerVersionError{Line: line, V: h.V}
			return false
		}
		at, ok := parseTS(h.TS)
		if !ok {
			at = b.last
		}
		var e spanEvent
		_ = json.Unmarshal(raw, &e) // an odd-typed field stays zero, as in Summarize
		if b.key == "" {
			b.first, b.requestFrom = at, at
			if b.key = e.SessionID; b.key == "" {
				b.key = string(raw)
			}
		}
		b.add(h, at, e)
		if at.After(b.last) {
			b.last = at
		}
		return true
	})
	if err != nil {
		return SpanExport{}, err
	}
	if verr != nil {
		return SpanExport{}, verr
	}
	if b.key == "" {
		return SpanExport{}, ErrNoEvents
	}
	b.closeRunning()
	root := b.root()
	b.spans = append([]*otlpSpan{root}, b.spans...)
	body, err := b.body()
	return SpanExport{Body: body, SessionID: b.sessionID, Spans: len(b.spans), Incomplete: b.ended == nil, UnreadableLines: len(unreadable)}, err
}

func (b *spanBuilder) add(h header, at time.Time, e spanEvent) {
	switch h.Type {
	case core.EvSessionStarted, core.EvSessionResumed:
		b.closeRunning()
		b.ended, b.reply, b.input = nil, nil, nil
		if e.SessionID != "" {
			b.sessionID = e.SessionID
		}
		if e.JasVersion != "" {
			b.version = e.JasVersion
		}
		b.takeModel(e)
		b.requestFrom = at
	case core.EvModelChanged:
		b.takeModel(e)
	case core.EvSessionEnded:
		b.ended = &e
	case core.EvTurnStarted, core.EvElided, core.EvWrapUp:
		b.reply, b.requestFrom = nil, at
	case core.EvUserMessage:
		for _, c := range e.Content {
			if c.Type == "text" {
				b.addInput(c.Text)
			}
		}
		b.requestFrom = at
	case core.EvInjected, core.EvLoopNote:
		b.addInput(e.Text)
		b.requestFrom = at
	case core.EvUsage:
		b.reply = b.chat(h.ID, b.requestFrom, at)
		b.reply.Attrs = append(b.reply.Attrs, usageAttrs(e)...)
		b.requestFrom = at
	case core.EvAssistantMessage:
		if b.reply == nil { // the provider reported no usage
			b.reply = b.chat(h.ID, b.requestFrom, at)
		}
		b.addOutput(b.reply, e.Content, e.FinishReason)
		b.reply, b.requestFrom = nil, at
	case core.EvCompaction:
		// Neither its start nor its model (compact_model) is logged.
		s := b.request("", "", h.ID, at, at)
		if e.Usage != nil {
			s.Attrs = append(s.Attrs, intAttr("gen_ai.usage.input_tokens", e.Usage.PromptTokens),
				intAttr("gen_ai.usage.output_tokens", e.Usage.CompletionTokens))
		}
		// It can run between a user message and the reply that answers it.
		input := b.input
		b.input = nil
		b.addOutput(s, []spanBlock{{Type: "text", Text: e.Summary}}, "")
		b.input, b.reply, b.requestFrom = input, nil, at
	case core.EvToolStarted:
		delete(b.closed, e.CallID)
		b.running = append(b.running, openCall{h.ID, e.CallID, e.Tool, at, e.Args})
	case core.EvToolResult:
		b.toolResult(h, at, e)
		b.requestFrom = at
	}
}

func (b *spanBuilder) takeModel(e spanEvent) {
	if e.Model != "" {
		b.model = e.Model
	}
	if e.Provider != "" {
		b.provider = e.Provider
	}
}

func (b *spanBuilder) toolResult(h header, at time.Time, e spanEvent) {
	for i, c := range b.running {
		if c.callID == e.CallID {
			b.running = append(b.running[:i:i], b.running[i+1:]...)
			b.tool(c, at, e.Status, e.Output)
			return
		}
	}
	if b.closed[e.CallID] { // the result jas wrote on resume for a call the crash cut off
		delete(b.closed, e.CallID)
		return
	}
	b.tool(openCall{h.ID, e.CallID, e.Tool, at, nil}, at, e.Status, e.Output)
}

// closeRunning ends every call still running at the last event before a
// crash, so the time until a later resume does not count as tool time.
func (b *spanBuilder) closeRunning() {
	for _, c := range b.running {
		b.tool(c, b.last, statusInterrupted, "")
		b.closed[c.callID] = true
	}
	b.running = nil
}

func (b *spanBuilder) tool(c openCall, end time.Time, status, output string) {
	s := b.span(c.eventID, "execute_tool "+c.tool, otlpKindInternal, c.at, end)
	s.Attrs = append(s.Attrs, strAttr("gen_ai.operation.name", "execute_tool"),
		strAttr("gen_ai.tool.name", c.tool), strAttr("gen_ai.tool.call.id", c.callID),
		strAttr("jas.tool.status", status))
	if status != "ok" {
		s.fail(status)
	}
	if b.redact == nil {
		return
	}
	if len(c.args) > 0 {
		s.Attrs = append(s.Attrs, strAttr("gen_ai.tool.call.arguments", b.redact(string(c.args))))
	}
	if output != "" {
		s.Attrs = append(s.Attrs, strAttr("gen_ai.tool.call.result", b.redact(output)))
	}
}

func (b *spanBuilder) chat(eventID string, start, end time.Time) *otlpSpan {
	return b.request(b.model, b.provider, eventID, start, end)
}

func (b *spanBuilder) request(model, provider, eventID string, start, end time.Time) *otlpSpan {
	s := b.span(eventID, strings.TrimSpace("chat "+model), otlpKindClient, start, end)
	s.Attrs = append(s.Attrs, strAttr("gen_ai.operation.name", "chat"))
	if model != "" {
		s.Attrs = append(s.Attrs, strAttr("gen_ai.request.model", model))
	}
	if provider != "" {
		s.Attrs = append(s.Attrs, strAttr("gen_ai.provider.name", provider))
	}
	return s
}

func usageAttrs(e spanEvent) []otlpAttr {
	attrs := []otlpAttr{
		intAttr("gen_ai.usage.input_tokens", e.PromptTokens),
		intAttr("gen_ai.usage.output_tokens", e.CompletionTokens),
		intAttr("gen_ai.usage.cache_read.input_tokens", e.CachedTokens),
	}
	if e.CacheWriteTokens > 0 {
		attrs = append(attrs, intAttr("gen_ai.usage.cache_write.input_tokens", e.CacheWriteTokens))
	}
	if e.ReasoningTokens > 0 {
		attrs = append(attrs, intAttr("gen_ai.usage.reasoning.output_tokens", e.ReasoningTokens))
	}
	return attrs
}

func (b *spanBuilder) addInput(text string) {
	if b.redact != nil && text != "" {
		b.input = append(b.input, genAIMessage{Role: "user", Parts: []genAIPart{{Type: "text", Content: b.redact(text)}}})
	}
}

// addOutput adds a reply and the user messages since the reply before it.
func (b *spanBuilder) addOutput(s *otlpSpan, blocks []spanBlock, finish string) {
	if b.redact == nil {
		return
	}
	if len(b.input) > 0 {
		s.Attrs = append(s.Attrs, messagesAttr("gen_ai.input.messages", b.input))
		b.input = nil
	}
	out := genAIMessage{Role: "assistant", FinishReason: finish}
	for _, c := range blocks {
		switch {
		case c.Type == "text" && c.Text != "":
			out.Parts = append(out.Parts, genAIPart{Type: "text", Content: b.redact(c.Text)})
		case c.Type == "tool_use":
			out.Parts = append(out.Parts, genAIPart{Type: "tool_call", ID: c.ToolUseID, Name: c.Name, Arguments: b.redact(string(c.Input) + c.InputRaw)})
		}
	}
	if len(out.Parts) > 0 {
		s.Attrs = append(s.Attrs, messagesAttr("gen_ai.output.messages", []genAIMessage{out}))
	}
}

func messagesAttr(key string, msgs []genAIMessage) otlpAttr {
	raw, _ := json.Marshal(msgs) // strings only: cannot fail
	return strAttr(key, string(raw))
}

const rootSpan = "root"

func (b *spanBuilder) root() *otlpSpan {
	s := b.span(rootSpan, "invoke_agent jas", otlpKindInternal, b.first, b.last)
	s.ParentID = ""
	s.Attrs = append(s.Attrs, strAttr("gen_ai.operation.name", "invoke_agent"),
		strAttr("gen_ai.agent.name", "jas"), boolAttr("jas.session.incomplete", b.ended == nil))
	if b.ended == nil {
		return s
	}
	code := derefInt(b.ended.ExitCode)
	s.Attrs = append(s.Attrs, strAttr("jas.session.status", b.ended.Status), intAttr("jas.session.exit_code", code))
	if code != 0 {
		s.fail(b.ended.Status)
	}
	return s
}

// span appends a child of the root. Ids derive from the session and event
// ids, so a second export of the same log repeats them.
func (b *spanBuilder) span(eventID, name string, kind int, start, end time.Time) *otlpSpan {
	if end.Before(start) { // the clock was set back
		end = start
	}
	s := &otlpSpan{TraceID: b.id(16, "trace"), SpanID: b.id(8, eventID), ParentID: b.id(8, rootSpan),
		Name: name, Kind: kind, Start: strconv.FormatInt(start.UnixNano(), 10), End: strconv.FormatInt(end.UnixNano(), 10)}
	if b.sessionID != "" {
		s.Attrs = append(s.Attrs, strAttr("gen_ai.conversation.id", b.sessionID))
	}
	if eventID != rootSpan {
		b.spans = append(b.spans, s)
	}
	return s
}

func (b *spanBuilder) id(size int, name string) string {
	sum := sha256.Sum256([]byte("jas\x00" + b.key + "\x00" + name))
	return hex.EncodeToString(sum[:size])
}

func (b *spanBuilder) body() ([]byte, error) {
	type scope struct {
		Name string `json:"name"`
	}
	type scopeSpans struct {
		Scope scope       `json:"scope"`
		Spans []*otlpSpan `json:"spans"`
	}
	type resource struct {
		Attrs []otlpAttr `json:"attributes"`
	}
	type resourceSpans struct {
		Resource   resource     `json:"resource"`
		ScopeSpans []scopeSpans `json:"scopeSpans"`
	}
	res := resource{Attrs: []otlpAttr{strAttr("service.name", "jas")}}
	if b.version != "" {
		res.Attrs = append(res.Attrs, strAttr("service.version", b.version))
	}
	return json.Marshal(struct {
		ResourceSpans []resourceSpans `json:"resourceSpans"`
	}{[]resourceSpans{{res, []scopeSpans{{scope{"jas"}, b.spans}}}}})
}
