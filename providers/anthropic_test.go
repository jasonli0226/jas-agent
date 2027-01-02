package providers

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

const antModel = "claude-opus-5-5"

func newAnthropic(url string) *Anthropic {
	return &Anthropic{BaseURL: url, APIKey: testKey, Sleep: func(context.Context, time.Duration) error { return nil }}
}

func antRequestFor(msgs ...Message) Request {
	if len(msgs) == 0 {
		msgs = []Message{userText("hi")}
	}
	return Request{Model: antModel, Messages: msgs}
}

func antStream(t *testing.T, a *Anthropic, req Request) ([]StreamEvent, error) {
	t.Helper()
	out, errc := a.Stream(context.Background(), req)
	return drainEvents(out, errc)
}

// capture serves fixture and records each request's headers and body.
type capture struct {
	mu      sync.Mutex
	headers []http.Header
	bodies  []string
	paths   []string
}

func (c *capture) handler(t *testing.T, responses ...func(w http.ResponseWriter)) http.HandlerFunc {
	n := 0
	return func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		c.mu.Lock()
		c.headers = append(c.headers, r.Header.Clone())
		c.bodies = append(c.bodies, string(b))
		c.paths = append(c.paths, r.URL.Path)
		i := min(n, len(responses)-1)
		n++
		c.mu.Unlock()
		responses[i](w)
	}
}

func fixtureResp(t *testing.T, name string) func(http.ResponseWriter) {
	body := readFixture(t, name)
	return func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Write(body)
	}
}

func statusResp(code int, body string) func(http.ResponseWriter) {
	return func(w http.ResponseWriter) {
		w.WriteHeader(code)
		io.WriteString(w, body)
	}
}

func serve(t *testing.T, c *capture, responses ...func(http.ResponseWriter)) string {
	srv := httptest.NewServer(c.handler(t, responses...))
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestAnthropic_TextTurn(t *testing.T) {
	var c capture
	evs, err := antStream(t, newAnthropic(serve(t, &c, fixtureResp(t, "anthropic_text.sse"))), antRequestFor())
	if err != nil {
		t.Fatal(err)
	}
	var text strings.Builder
	var usage *Usage
	var finish string
	for _, ev := range evs {
		text.WriteString(ev.Text)
		if ev.Usage != nil {
			usage = ev.Usage
		}
		if ev.FinishReason != "" {
			finish = ev.FinishReason
		}
	}
	if text.String() != "Hello world" || finish != "stop" {
		t.Fatalf("text %q finish %q", text.String(), finish)
	}
	want := Usage{PromptTokens: 1200 + 800 + 100, CachedTokens: 800, CacheWriteTokens: 100, CompletionTokens: 42}
	if usage == nil || *usage != want {
		t.Fatalf("usage = %+v, want %+v", usage, want)
	}
	h := c.headers[0]
	if h.Get("x-api-key") != testKey || h.Get("anthropic-version") != "2023-06-01" || h.Get("Authorization") != "" || c.paths[0] != "/v1/messages" {
		t.Fatalf("request headers %v path %s", h, c.paths[0])
	}
}

func TestAnthropic_ParallelTools(t *testing.T) {
	var c capture
	evs, err := antStream(t, newAnthropic(serve(t, &c, fixtureResp(t, "anthropic_tools.sse"))), antRequestFor())
	if err != nil {
		t.Fatal(err)
	}
	var acc Accumulator
	for _, ev := range evs {
		acc.Add(ev)
	}
	_, uses, err := acc.Done()
	if err != nil {
		t.Fatal(err)
	}
	if len(uses) != 2 || string(uses[0].Input) != `{"path":"a.go"}` || uses[1].ToolUseID != "toolu_b" || acc.FinishReason() != "tool_calls" {
		t.Fatalf("uses %+v finish %q", uses, acc.FinishReason())
	}
}

func TestAnthropic_ThinkingBlock(t *testing.T) {
	var c capture
	url := serve(t, &c, fixtureResp(t, "anthropic_thinking.sse"))
	a := newAnthropic(url)
	evs, err := antStream(t, a, antRequestFor())
	if err != nil {
		t.Fatal(err)
	}
	var reasoning strings.Builder
	var acc Accumulator
	for _, ev := range evs {
		reasoning.WriteString(ev.Reasoning)
		acc.Add(ev)
	}
	msg, _, err := acc.Done()
	if err != nil {
		t.Fatal(err)
	}
	if reasoning.String() != "Let me check." {
		t.Fatalf("reasoning %q", reasoning.String())
	}
	th, red := msg.Content[0], msg.Content[1]
	if th.Type != BlockThinking || th.Text != "Let me check." || th.Signature != "EqQBsig==" || th.Origin != "anthropic-messages "+antModel {
		t.Fatalf("thinking block %+v", th)
	}
	if !red.Redacted || red.Signature != "EmwKAhredacted" {
		t.Fatalf("redacted block %+v", red)
	}
	if c.headers[0].Get("anthropic-beta") != "" {
		t.Fatal("a request without thinking blocks sent the beta header")
	}
	if _, err := antStream(t, a, antRequestFor(userText("q"), msg, userText("again"))); err != nil {
		t.Fatal(err)
	}
	if c.headers[1].Get("anthropic-beta") != anthropicThinkingBeta || !strings.Contains(c.bodies[1], `"signature":"EqQBsig=="`) {
		t.Fatalf("second request beta %q body %s", c.headers[1].Get("anthropic-beta"), c.bodies[1])
	}
}

func TestAnthropic_RefusalWithoutText(t *testing.T) {
	var c capture
	evs, err := antStream(t, newAnthropic(serve(t, &c, fixtureResp(t, "anthropic_refusal.sse"))), antRequestFor())
	if err != nil {
		t.Fatal(err)
	}
	var text, finish string
	for _, ev := range evs {
		text += ev.Text
		if ev.FinishReason != "" {
			finish = ev.FinishReason
		}
	}
	if text != "(the model declined to answer: refusal)" || finish != "stop" {
		t.Fatalf("text %q finish %q", text, finish)
	}
}

func TestAnthropic_Truncated(t *testing.T) {
	var c capture
	_, err := antStream(t, newAnthropic(serve(t, &c, fixtureResp(t, "anthropic_truncated.sse"))), antRequestFor())
	if !errors.Is(err, ErrStreamTruncated) {
		t.Fatalf("err = %v, want ErrStreamTruncated", err)
	}
}

func TestAnthropic_ErrorEvent(t *testing.T) {
	var c capture
	_, err := antStream(t, newAnthropic(serve(t, &c, fixtureResp(t, "anthropic_error_event.sse"))), antRequestFor())
	if err == nil || !strings.Contains(err.Error(), "overloaded_error") {
		t.Fatalf("err = %v", err)
	}
}

func TestAnthropic_RetriesOn529(t *testing.T) {
	var c capture
	_, err := antStream(t, newAnthropic(serve(t, &c, statusResp(529, `{"type":"error","error":{"type":"overloaded_error","message":"busy"}}`), fixtureResp(t, "anthropic_text.sse"))), antRequestFor())
	if err != nil || len(c.bodies) != 2 {
		t.Fatalf("err %v after %d requests", err, len(c.bodies))
	}
}

func TestAnthropic_ContextLength(t *testing.T) {
	var c capture
	_, err := antStream(t, newAnthropic(serve(t, &c, statusResp(400, `{"type":"error","error":{"type":"invalid_request_error","message":"prompt is too long: 250000 tokens > 200000 maximum"}}`))), antRequestFor())
	if !errors.Is(err, ErrContextLength) {
		t.Fatalf("err = %v, want ErrContextLength", err)
	}
}

func TestAnthropic_ModelNotFound(t *testing.T) {
	var c capture
	a := newAnthropic(serve(t, &c, statusResp(404, `{"type":"error","error":{"type":"not_found_error","message":"model: claude-x"}}`)))
	var kinds []RejectKind
	a.SetOnReject(func(kind RejectKind, model, effort, reason string) { kinds = append(kinds, kind) })
	if _, err := antStream(t, a, antRequestFor()); err == nil {
		t.Fatal("want an error")
	}
	if len(kinds) != 1 || kinds[0] != RejectModel {
		t.Fatalf("rejects = %v", kinds)
	}
}

func TestAnthropic_EffortRejectedRetriesWithout(t *testing.T) {
	var c capture
	a := newAnthropic(serve(t, &c,
		statusResp(400, `{"type":"error","error":{"type":"invalid_request_error","message":"output_config.effort: this model does not support effort"}}`),
		fixtureResp(t, "anthropic_text.sse")))
	var kinds []RejectKind
	a.SetOnReject(func(kind RejectKind, model, effort, reason string) { kinds = append(kinds, kind) })
	req := antRequestFor()
	req.ReasoningEffort = "low"
	if _, err := antStream(t, a, req); err != nil {
		t.Fatal(err)
	}
	if len(c.bodies) != 2 || strings.Contains(c.bodies[1], "output_config") || strings.Contains(c.bodies[1], `"thinking"`) {
		t.Fatalf("retry body %v", c.bodies)
	}
	if len(kinds) != 1 || kinds[0] != RejectEffort {
		t.Fatalf("rejects = %v", kinds)
	}
	if _, err := antStream(t, a, req); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(c.bodies[2], "output_config") {
		t.Fatal("a refused effort was sent again")
	}
}

func TestAnthropic_KeyRedactedInError(t *testing.T) {
	var c capture
	_, err := antStream(t, newAnthropic(serve(t, &c, statusResp(401, `{"type":"error","error":{"type":"authentication_error","message":"bad key `+testKey+`"}}`))), antRequestFor())
	if err == nil || strings.Contains(err.Error(), testKey) {
		t.Fatalf("err = %v", err)
	}
}

func TestAnthropic_BadSignatureRetriesWithoutThinking(t *testing.T) {
	var c capture
	a := newAnthropic(serve(t, &c,
		statusResp(400, `{"type":"error","error":{"type":"invalid_request_error","message":"messages.1.content.0: Invalid `+"`signature`"+` in `+"`thinking`"+` block."}}`),
		fixtureResp(t, "anthropic_text.sse")))
	var kinds []RejectKind
	a.SetOnReject(func(kind RejectKind, model, effort, reason string) { kinds = append(kinds, kind) })
	origin := ThinkingOrigin(anthropicAPI, antModel)
	req := antRequestFor(userText("q"),
		Message{Role: RoleAssistant, Content: []ContentBlock{{Type: BlockThinking, Text: "t", Signature: "bad", Origin: origin}, {Type: BlockText, Text: "a"}}},
		userText("again"))
	req.ReasoningEffort = "low"
	if _, err := antStream(t, a, req); err != nil {
		t.Fatal(err)
	}
	if len(c.bodies) != 2 || strings.Contains(c.bodies[1], `"signature"`) || !strings.Contains(c.bodies[1], `"effort":"low"`) {
		t.Fatalf("retry should drop thinking blocks and keep the effort: %v", c.bodies)
	}
	if len(kinds) != 0 {
		t.Fatalf("a bad signature is not a refusal: %v", kinds)
	}
}

func thinkingHistory() Request {
	req := antRequestFor(userText("q"),
		Message{Role: RoleAssistant, Content: []ContentBlock{{Type: BlockThinking, Text: "t", Signature: "sig", Origin: ThinkingOrigin(anthropicAPI, antModel)}, {Type: BlockText, Text: "a"}}},
		userText("again"))
	req.ReasoningEffort = "low"
	return req
}

func TestAnthropic_ThinkingStructure400NotRemembered(t *testing.T) {
	var c capture
	a := newAnthropic(serve(t, &c,
		statusResp(400, `{"type":"error","error":{"type":"invalid_request_error","message":"Expected `+"`thinking`"+` or `+"`redacted_thinking`"+`, but found `+"`text`"+`. When `+"`thinking`"+` is enabled, a final `+"`assistant`"+` message must start with a thinking block."}}`),
		fixtureResp(t, "anthropic_text.sse")))
	var kinds []RejectKind
	a.SetOnReject(func(kind RejectKind, model, effort, reason string) { kinds = append(kinds, kind) })
	if _, err := antStream(t, a, thinkingHistory()); err != nil {
		t.Fatal(err)
	}
	if len(kinds) != 0 {
		t.Fatalf("a thinking-structure 400 is not an effort refusal: %v", kinds)
	}
	if len(c.bodies) != 2 || strings.Contains(c.bodies[1], `"signature"`) || !strings.Contains(c.bodies[1], `"effort":"low"`) {
		t.Fatalf("retry should drop the blocks and keep the effort: %v", c.bodies)
	}
}

func TestAnthropic_BadThinkingStripsLaterRequests(t *testing.T) {
	var c capture
	a := newAnthropic(serve(t, &c,
		statusResp(400, `{"type":"error","error":{"type":"invalid_request_error","message":"messages.1.content.0: Invalid `+"`signature`"+` in `+"`thinking`"+` block."}}`),
		fixtureResp(t, "anthropic_text.sse")))
	if _, err := antStream(t, a, thinkingHistory()); err != nil {
		t.Fatal(err)
	}
	if _, err := antStream(t, a, thinkingHistory()); err != nil {
		t.Fatal(err)
	}
	if len(c.bodies) != 3 || strings.Contains(c.bodies[2], `"signature"`) {
		t.Fatalf("the later request should go out once, without the refused blocks: %d requests, last %s", len(c.bodies), c.bodies[len(c.bodies)-1])
	}
}

func TestAnthropic_ThinkingShape400WithoutBlocksRetriesWithoutThinking(t *testing.T) {
	var c capture
	a := newAnthropic(serve(t, &c,
		statusResp(400, `{"type":"error","error":{"type":"invalid_request_error","message":"When `+"`thinking`"+` is enabled, a final `+"`assistant`"+` message must start with a thinking block."}}`),
		fixtureResp(t, "anthropic_text.sse")))
	req := antRequestFor(userText("q"),
		Message{Role: RoleAssistant, Content: []ContentBlock{{Type: BlockToolUse, ToolUseID: "t1", Name: "ls", Input: []byte(`{}`)}}},
		Message{Role: RoleUser, Content: []ContentBlock{{Type: BlockToolResult, ToolUseID: "t1", Text: "ok"}}})
	req.ReasoningEffort = "low"
	if _, err := antStream(t, a, req); err != nil {
		t.Fatal(err)
	}
	if len(c.bodies) != 2 || strings.Contains(c.bodies[1], `"thinking"`) || strings.Contains(c.bodies[1], "output_config") {
		t.Fatalf("retry should go without the thinking config: %v", c.bodies)
	}
}

func TestAnthropic_AdaptiveRefusalIsNotEffortRefusal(t *testing.T) {
	var c capture
	a := newAnthropic(serve(t, &c,
		statusResp(400, `{"type":"error","error":{"type":"invalid_request_error","message":"adaptive thinking is not supported with this tool configuration"}}`),
		fixtureResp(t, "anthropic_text.sse")))
	var kinds []RejectKind
	a.SetOnReject(func(kind RejectKind, model, effort, reason string) { kinds = append(kinds, kind) })
	req := antRequestFor()
	req.ReasoningEffort = "low"
	if _, err := antStream(t, a, req); err != nil {
		t.Fatal(err)
	}
	if len(kinds) != 0 {
		t.Fatalf("an adaptive-thinking 400 is not an effort refusal: %v", kinds)
	}
}

func TestAnthropic_EffortRefusalKeepsThinkingBlocks(t *testing.T) {
	var c capture
	a := newAnthropic(serve(t, &c,
		statusResp(400, `{"type":"error","error":{"type":"invalid_request_error","message":"output_config.effort: not supported"}}`),
		fixtureResp(t, "anthropic_text.sse")))
	if _, err := antStream(t, a, thinkingHistory()); err != nil {
		t.Fatal(err)
	}
	if len(c.bodies) != 2 || strings.Contains(c.bodies[1], "output_config") || !strings.Contains(c.bodies[1], `"signature":"sig"`) {
		t.Fatalf("an effort retry should drop only the effort: %v", c.bodies)
	}
}

func TestAnthropic_EffortRefusalRecordedOnlyWhenRetryWorks(t *testing.T) {
	var c capture
	a := newAnthropic(serve(t, &c, statusResp(400, `{"type":"error","error":{"type":"invalid_request_error","message":"output_config.effort: not supported"}}`)))
	var kinds []RejectKind
	a.SetOnReject(func(kind RejectKind, model, effort, reason string) { kinds = append(kinds, kind) })
	req := antRequestFor()
	req.ReasoningEffort = "low"
	if _, err := antStream(t, a, req); err == nil {
		t.Fatal("want an error")
	}
	if len(kinds) != 0 {
		t.Fatalf("the retry also failed, so the effort was not the cause: %v", kinds)
	}
}

func TestAnthropic_BetaHeaderWithBlockBinding(t *testing.T) {
	var c capture
	req := antRequestFor()
	req.ReasoningEffort = "low"
	if _, err := antStream(t, newAnthropic(serve(t, &c, fixtureResp(t, "anthropic_text.sse"))), req); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(c.bodies[0], "block_binding") || c.headers[0].Get("anthropic-beta") != anthropicThinkingBeta {
		t.Fatalf("thinking settings sent without the beta: header %q body %s", c.headers[0].Get("anthropic-beta"), c.bodies[0])
	}
}

type captureMessages struct {
	body string
	beta string
}

func (c *captureMessages) RoundTrip(r *http.Request) (*http.Response, error) {
	defer r.Body.Close()
	b, err := io.ReadAll(r.Body)
	c.body = string(b)
	c.beta = r.Header.Get("anthropic-beta")
	return &http.Response{StatusCode: 200, Body: http.NoBody, Header: make(http.Header)}, err
}

func TestAnthropic_KimiThinkingOff(t *testing.T) {
	for _, tc := range []struct {
		host, model, effort string
		history, disabled   bool
	}{
		{"api.moonshot.ai", "kimi-k3.2-flash", "off", false, true},
		{"api.moonshot.ai", "kimi-k3.2-flash", "off", true, true},
		{"api.moonshot.cn", "kimi-k3.2-flash", "off", true, true},
		{"api.moonshot.ai", "kimi-k3.2-flash", "low", true, false},
		{"api.moonshot.ai.example.org", "kimi-k3.2-flash", "off", true, false},
		{"api.moonshot.ai", antModel, "off", true, false},
	} {
		req := antRequestFor()
		req.Model, req.ReasoningEffort = tc.model, tc.effort
		if tc.history {
			req.Messages = append(req.Messages, Message{Role: RoleAssistant, Content: []ContentBlock{{Type: BlockThinking, Text: "prior", Origin: ThinkingOrigin(anthropicAPI, tc.model)}, {Type: BlockText, Text: "ok"}}})
		}
		c := new(captureMessages)
		a := newAnthropic("https://" + tc.host + "/anthropic/")
		a.HTTP = &http.Client{Transport: c}
		resp, err := a.postOnce(t.Context(), req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if tc.history && !strings.Contains(c.body, `"thinking":"prior"`) {
			t.Fatalf("lost history: %s", c.body)
		}
		if tc.disabled {
			if !strings.Contains(c.body, `"thinking":{"type":"disabled"}`) || strings.Contains(c.body, "output_config") || c.beta != "" {
				t.Errorf("%+v: beta %q body %s", tc, c.beta, c.body)
			}
		} else if !strings.Contains(c.body, `"effort":"low"`) || !strings.Contains(c.body, `"type":"adaptive"`) || c.beta != anthropicThinkingBeta {
			t.Errorf("%+v: beta %q body %s", tc, c.beta, c.body)
		}
	}
}
