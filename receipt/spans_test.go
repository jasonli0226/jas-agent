package receipt

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
)

// spanLogs are the contract fixture and three real `jas run` logs: one that
// finished, one killed during a shell call, and that one resumed.
var spanLogs = map[string]string{
	"fixture":  filepath.Join("..", "core", "testdata", "eventlog", "v1.jsonl"),
	"finished": filepath.Join("testdata", "spans", "finished.jsonl"),
	"killed":   filepath.Join("testdata", "spans", "killed.jsonl"),
	"resumed":  filepath.Join("testdata", "spans", "resumed.jsonl"),
}

func readLog(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile(spanLogs[name])
	assert.NoErr(t, err)
	return string(raw)
}

type testSpan struct {
	otlpSpan
	attrs map[string]string
}

func (s testSpan) ms(t *testing.T) int64 {
	t.Helper()
	a, err := strconv.ParseInt(s.Start, 10, 64)
	assert.NoErr(t, err)
	b, err := strconv.ParseInt(s.End, 10, 64)
	assert.NoErr(t, err)
	return (b - a) / 1e6
}

func (s testSpan) line() string {
	out := s.Name
	if in := s.attrs["gen_ai.usage.input_tokens"]; in != "" {
		out += " " + in + "/" + s.attrs["gen_ai.usage.output_tokens"]
	}
	if s.Status != nil {
		out += " error=" + s.attrs["error.type"]
	}
	return out
}

func exportSpans(t *testing.T, log string, redact func(string) string) (SpanExport, []testSpan) {
	t.Helper()
	x, err := Spans(strings.NewReader(log), redact)
	assert.NoErr(t, err)
	var req struct {
		ResourceSpans []struct {
			ScopeSpans []struct{ Spans []otlpSpan }
		}
	}
	assert.NoErr(t, json.Unmarshal(x.Body, &req))
	var out []testSpan
	for _, s := range req.ResourceSpans[0].ScopeSpans[0].Spans {
		ts := testSpan{s, map[string]string{}}
		for _, a := range s.Attrs {
			switch {
			case a.Value.String != nil:
				ts.attrs[a.Key] = *a.Value.String
			case a.Value.Int != nil:
				ts.attrs[a.Key] = *a.Value.Int
			case a.Value.Bool != nil:
				ts.attrs[a.Key] = strconv.FormatBool(*a.Value.Bool)
			}
		}
		out = append(out, ts)
	}
	assert.Eq(t, len(out), x.Spans)
	return x, out
}

func spanLines(spans []testSpan) string {
	var out []string
	for _, s := range spans {
		out = append(out, s.line())
	}
	return strings.Join(out, "\n")
}

func TestSpans_FourLogs(t *testing.T) {
	killed := `invoke_agent jas
chat gpt-4o-mini 1000/10
execute_tool read
chat gpt-4o-mini 2000/20
execute_tool read error=error
chat gpt-4o-mini 3000/30
execute_tool shell`
	for _, tc := range []struct {
		name, want string
		incomplete bool
	}{
		{"finished", killed + "\nchat gpt-4o-mini 4000/40", false},
		{"killed", killed + " error=interrupted", true},
		{"resumed", killed + " error=interrupted\nchat gpt-4o-mini 4000/40", false},
		{"fixture", `invoke_agent jas
chat z-ai/glm-4.6 900/20
execute_tool write
chat z-ai/glm-4.6 960/5
chat 1500/40`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x, spans := exportSpans(t, readLog(t, tc.name), nil)
			assert.Eq(t, spanLines(spans), tc.want)
			assert.Eq(t, x.Incomplete, tc.incomplete)
			root := spans[0]
			assert.Eq(t, root.attrs["jas.session.incomplete"], strconv.FormatBool(tc.incomplete))
			assert.Eq(t, root.ParentID, "")
			assert.Eq(t, root.attrs["gen_ai.conversation.id"], x.SessionID)
			ids := map[string]bool{root.SpanID: true}
			for _, s := range spans[1:] {
				assert.Eq(t, s.ParentID, root.SpanID)
				assert.Eq(t, s.TraceID, root.TraceID)
				if ids[s.SpanID] {
					t.Errorf("span id %s is used twice", s.SpanID)
				}
				ids[s.SpanID] = true
				if s.Start < root.Start || s.End > root.End || s.End < s.Start {
					t.Errorf("%s runs %s..%s, outside the root's %s..%s", s.Name, s.Start, s.End, root.Start, root.End)
				}
			}
		})
	}
}

func TestSpans_TokensMatchTheSummary(t *testing.T) {
	for _, name := range []string{"finished", "killed", "resumed", "fixture"} {
		log := readLog(t, name)
		sum, err := Summarize(strings.NewReader(log))
		assert.NoErr(t, err)
		_, spans := exportSpans(t, log, nil)
		in, out := 0, 0
		for _, s := range spans {
			n, _ := strconv.Atoi(s.attrs["gen_ai.usage.input_tokens"])
			in += n
			n, _ = strconv.Atoi(s.attrs["gen_ai.usage.output_tokens"])
			out += n
		}
		assert.Eq(t, fmt.Sprint(name, in, out), fmt.Sprint(name, sum.PromptTokens, sum.CompletionTokens))
	}
}

func TestSpans_TimesComeFromTheLog(t *testing.T) {
	_, spans := exportSpans(t, readLog(t, "fixture"), nil)
	var got []int64
	for _, s := range spans[1:] {
		got = append(got, s.ms(t))
	}
	assert.Eq(t, fmt.Sprint(got), "[1400 100 900 0]")

	_, spans = exportSpans(t, readLog(t, "resumed"), nil)
	if ms := spans[6].ms(t); spans[6].Name != "execute_tool shell" || ms != 0 {
		t.Errorf("%s lasts %d ms; a call cut off by a crash must end at the last event before it", spans[6].Name, ms)
	}
	if ms := spans[7].ms(t); ms > 1000 {
		t.Errorf("the first reply after the resume lasts %d ms; the closed time must not count", ms)
	}
}

func TestSpans_SecondExportRepeatsIDs(t *testing.T) {
	_, killed := exportSpans(t, readLog(t, "killed"), nil)
	_, resumed := exportSpans(t, readLog(t, "resumed"), nil)
	for i, s := range killed {
		assert.Eq(t, resumed[i].TraceID+resumed[i].SpanID, s.TraceID+s.SpanID)
	}
	_, other := exportSpans(t, readLog(t, "finished"), nil)
	if other[0].TraceID == killed[0].TraceID {
		t.Error("two sessions share a trace id")
	}
}

const canary = "CANARY-TEXT"

// plant replaces every string in the log with a canary, except the fields the
// default export is documented to send and the block types that select text.
func plant(t *testing.T, log string) string {
	t.Helper()
	sent := map[string]bool{"id": true, "parent_id": true, "ts": true, "type": true, "session_id": true, "jas_version": true,
		"model": true, "provider": true, "tool": true, "call_id": true, "status": true}
	var walk func(v any, top bool) any
	walk = func(v any, top bool) any {
		switch v := v.(type) {
		case string:
			return canary
		case []any:
			for i := range v {
				v[i] = walk(v[i], false)
			}
		case map[string]any:
			for k := range v {
				if (top && sent[k]) || k == "type" {
					continue
				}
				v[k] = walk(v[k], false)
			}
		}
		return v
	}
	var out strings.Builder
	for line := range strings.Lines(log) {
		var ev map[string]any
		assert.NoErr(t, json.Unmarshal([]byte(line), &ev))
		raw, err := json.Marshal(walk(ev, true))
		assert.NoErr(t, err)
		out.Write(append(raw, '\n'))
	}
	return out.String()
}

func TestSpans_DefaultSendsNoMessageText(t *testing.T) {
	for name := range spanLogs {
		t.Run(name, func(t *testing.T) {
			log := plant(t, readLog(t, name))
			assert.Contains(t, log, canary)
			x, _ := exportSpans(t, log, nil)
			assert.NotContains(t, string(x.Body), canary)
			for _, key := range []string{"messages", "gen_ai.tool.call.arguments", "gen_ai.tool.call.result"} {
				assert.NotContains(t, string(x.Body), key)
			}
			// the canary reaches the export once text is asked for
			x, _ = exportSpans(t, log, func(s string) string { return s })
			assert.Contains(t, string(x.Body), canary)
		})
	}
}

func TestSpans_ContentIsRedacted(t *testing.T) {
	_, spans := exportSpans(t, readLog(t, "resumed"), func(s string) string { return strings.NewReplacer("hello", "[X]", "missing", "[X]").Replace(s) })
	first := spans[1].attrs
	assert.JSONEq(t, first["gen_ai.input.messages"], `[{"role":"user","parts":[{"type":"text","content":"read [X], then get killed"}]}]`)
	assert.JSONEq(t, first["gen_ai.output.messages"], `[{"role":"assistant","parts":[{"type":"tool_call","id":"c1","name":"read","arguments":"{\"path\":\"[X].txt\"}"}],"finish_reason":"tool_calls"}]`)
	assert.Eq(t, spans[2].attrs["gen_ai.tool.call.arguments"], `{"path":"[X].txt"}`)
	assert.Contains(t, spans[2].attrs["gen_ai.tool.call.result"], "hi")
	last := spans[7].attrs
	assert.Contains(t, last["gen_ai.input.messages"], "go on")
	assert.Contains(t, last["gen_ai.output.messages"], "All done.")
	for _, s := range spans {
		for k, v := range s.attrs {
			if strings.Contains(v, "hello") || strings.Contains(v, "missing") {
				t.Errorf("%s: %s was not redacted: %s", s.Name, k, v)
			}
		}
	}
}

// logLine builds one log line n seconds into a session.
func logLine(n int, typ, payload string) string {
	if payload != "" {
		payload = "," + payload
	}
	return fmt.Sprintf(`{"v":1,"id":"e%06d","parent_id":null,"seq":%d,"ts":"2026-12-25T10:00:%02dZ","type":%q%s}`+"\n", n, n, n, typ, payload)
}

func TestSpans_CallsWithoutAStartOrAResult(t *testing.T) {
	log := logLine(1, "session_started", `"model":"m"`) + logLine(2, "user_message", "") +
		logLine(4, "assistant_message", `"text":"no usage reported"`) +
		logLine(5, "tool_result", `"call_id":"a","tool":"shell","status":"denied"`) +
		logLine(6, "tool_started", `"call_id":"b","tool":"read"`) + logLine(7, "tool_started", `"call_id":"c","tool":"grep"`) +
		logLine(9, "tool_result", `"call_id":"b","tool":"read","status":"ok"`) + logLine(9, "tool_result", `"call_id":"c","tool":"grep","status":"ok"`) +
		logLine(11, "usage", `"prompt_tokens":5,"completion_tokens":1`) + // a discarded wrap-up reply has no assistant_message
		logLine(12, "session_ended", `"status":"turn_cap","exit_code":4`)
	x, spans := exportSpans(t, log, nil)
	assert.Eq(t, spanLines(spans), `invoke_agent jas error=turn_cap
chat m
execute_tool shell error=denied
execute_tool read
execute_tool grep
chat m 5/1`)
	assert.Eq(t, x.SessionID, "")
	var got []int64
	for _, s := range spans {
		got = append(got, s.ms(t))
	}
	assert.Eq(t, fmt.Sprint(got), "[11000 2000 0 3000 2000 2000]")

	// logs from before session_id must not share a trace
	_, other := exportSpans(t, logLine(2, "session_started", `"model":"m"`), nil)
	if other[0].TraceID == spans[0].TraceID {
		t.Error("two logs without a session_id share a trace id")
	}
}

func TestSpans_CompactionBeforeTheReply(t *testing.T) {
	log := logLine(1, "session_started", `"model":"m"`) + logLine(2, "user_message", `"content":[{"type":"text","text":"question"}]`) +
		logLine(33, "compaction", `"summary":"so far","usage":{"prompt_tokens":9,"completion_tokens":2}`) +
		logLine(35, "usage", `"prompt_tokens":7,"completion_tokens":3,"cache_write_tokens":4,"reasoning_tokens":1`) +
		logLine(35, "assistant_message", `"content":[{"type":"text","text":"answer"}]`)
	_, spans := exportSpans(t, log, func(s string) string { return s })
	assert.Eq(t, spanLines(spans), "invoke_agent jas\nchat 9/2\nchat m 7/3")
	compaction, reply := spans[1], spans[2]
	assert.Eq(t, reply.ms(t), int64(2000))
	assert.Contains(t, reply.attrs["gen_ai.input.messages"], "question")
	assert.Eq(t, reply.attrs["gen_ai.usage.cache_write.input_tokens"], "4")
	assert.Eq(t, reply.attrs["gen_ai.usage.reasoning.output_tokens"], "1")
	assert.Eq(t, compaction.attrs["gen_ai.input.messages"], "")
	assert.Contains(t, compaction.attrs["gen_ai.output.messages"], "so far")
}

func TestSpans_UnreadableNewerAndEmpty(t *testing.T) {
	x, _ := exportSpans(t, logLine(1, "session_started", "")+"{torn\n"+logLine(2, "future_event", ""), nil)
	assert.Eq(t, x.UnreadableLines, 1)

	_, err := Spans(strings.NewReader(logLine(1, "session_started", "")+`{"v":2,"id":"x","ts":"","type":"usage"}`), nil)
	var nv *NewerVersionError
	if !errors.As(err, &nv) {
		t.Errorf("newer event: %v", err)
	}
	if _, err := Spans(strings.NewReader("\n"), nil); !errors.Is(err, ErrNoEvents) {
		t.Errorf("empty log: %v", err)
	}
}
