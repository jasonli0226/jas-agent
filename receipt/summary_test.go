package receipt

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
)

// logBuilder writes a linked v1 event log, one event per add.
type logBuilder struct {
	lines []string
	seq   int
}

func (b *logBuilder) add(typ string, fields map[string]any) *logBuilder {
	b.seq++
	ev := map[string]any{"v": 1, "id": fmt.Sprintf("e%06d", b.seq), "seq": b.seq,
		"ts": fmt.Sprintf("2026-12-21T10:00:%02dZ", b.seq), "type": typ, "parent_id": nil}
	if b.seq > 1 {
		ev["parent_id"] = fmt.Sprintf("e%06d", b.seq-1)
	}
	for k, v := range fields {
		ev[k] = v
	}
	raw, _ := json.Marshal(ev)
	b.lines = append(b.lines, string(raw))
	return b
}

func (b *logBuilder) raw(line string) *logBuilder {
	b.lines = append(b.lines, line)
	return b
}

func (b *logBuilder) String() string { return strings.Join(b.lines, "\n") + "\n" }

func (b *logBuilder) reader() io.Reader { return strings.NewReader(b.String()) }

type m = map[string]any

func summarize(t *testing.T, b *logBuilder) Summary {
	t.Helper()
	s, err := Summarize(b.reader())
	assert.NoErr(t, err)
	return s
}

func TestSummarize_CleanRun(t *testing.T) {
	b := (&logBuilder{}).
		add("session_started", m{"session_id": "20261221T100000-abc123", "profile_hash": "sha256:p1", "scenario": m{"hash": "s1"}}).
		add("turn_started", nil).
		add("usage", m{"prompt_tokens": 10, "completion_tokens": 5}).
		add("tool_started", m{"call_id": "c1", "tool": "read"}).
		add("tool_result", m{"call_id": "c1", "tool": "read", "status": "ok"}).
		add("approval", m{"call_id": "c1", "tool": "read", "decision": "granted"}).
		add("assistant_message", m{"final": true, "text": "done"}).
		add("turn_ended", m{"turns": 2}).
		add("session_ended", m{"status": "ok", "exit_code": 0, "turns": 2, "prompt_tokens": 10, "completion_tokens": 5, "cached_tokens": 1})
	s := summarize(t, b)
	assert.Eq(t, s.Ended, true)
	assert.Eq(t, s.Status, "ok")
	if s.ExitCode == nil || *s.ExitCode != 0 {
		t.Fatalf("exit_code = %v, want 0", s.ExitCode)
	}
	assert.Eq(t, s.Turns, 2)
	assert.Eq(t, s.PromptTokens, 10)
	assert.Eq(t, s.CompletionTokens, 5)
	assert.Eq(t, s.CachedTokens, 1)
	assert.Eq(t, s.ToolCalls, 1)
	assert.Eq(t, s.ToolResults["ok"], 1)
	assert.Eq(t, s.Approvals.Granted, 1)
	assert.Eq(t, s.FinalMessage, "done")
	assert.Eq(t, s.ScenarioHash, "s1")
	assert.Eq(t, s.ProfileHash, "sha256:p1")
	assert.Eq(t, s.SessionID, "20261221T100000-abc123")
	assert.Eq(t, s.Opens, 1)
	assert.Eq(t, s.StartedAt, "2026-12-21T10:00:01Z")
	assert.Eq(t, s.EndedAt, "2026-12-21T10:00:09Z")
	assert.Eq(t, s.DurationMS, int64(8000))
}

func TestSummarize_KilledRun(t *testing.T) {
	b := (&logBuilder{}).
		add("session_started", nil).
		add("turn_started", nil).
		add("usage", m{"prompt_tokens": 10, "completion_tokens": 1}).
		add("turn_ended", m{"turns": 2}).
		add("turn_started", nil).
		add("usage", m{"prompt_tokens": 7, "completion_tokens": 1}).
		add("turn_ended", m{"turns": 3})
	s := summarize(t, b)
	assert.Eq(t, s.Ended, false)
	assert.Eq(t, s.Turns, 5)
	assert.Eq(t, s.PromptTokens, 17)
	out, err := json.Marshal(s)
	assert.NoErr(t, err)
	assert.NotContains(t, string(out), `"status"`)
	assert.NotContains(t, string(out), `"exit_code"`)
	assert.Contains(t, string(out), `"ended":false`)
}

func TestSummarize_EndedThenResumedThenKilled(t *testing.T) {
	b := (&logBuilder{}).
		add("session_started", nil).
		add("session_ended", m{"status": "ok", "exit_code": 0, "turns": 2, "prompt_tokens": 10}).
		add("session_resumed", nil).
		add("usage", m{"prompt_tokens": 4}).
		add("turn_ended", m{"turns": 1})
	s := summarize(t, b)
	assert.Eq(t, s.Ended, false)
	assert.Eq(t, s.Status, "")
	assert.Eq(t, s.Opens, 2)
	assert.Eq(t, s.Turns, 3)
	assert.Eq(t, s.PromptTokens, 14)
}

func TestSummarize_MultiOpenSums(t *testing.T) {
	b := (&logBuilder{}).
		add("session_started", nil).
		add("session_ended", m{"status": "ok", "exit_code": 0, "turns": 2, "prompt_tokens": 10, "completion_tokens": 3}).
		add("session_resumed", nil).
		add("session_ended", m{"status": "error", "exit_code": 1, "reason": "x", "turns": 1, "prompt_tokens": 5, "completion_tokens": 2, "reasoning_tokens": 4})
	s := summarize(t, b)
	assert.Eq(t, s.Ended, true)
	assert.Eq(t, s.Status, "error")
	assert.Eq(t, *s.ExitCode, 1)
	assert.Eq(t, s.Reason, "x")
	assert.Eq(t, s.Turns, 3)
	assert.Eq(t, s.PromptTokens, 15)
	assert.Eq(t, s.CompletionTokens, 5)
	assert.Eq(t, s.ReasoningTokens, 4)
}

func TestSummarize_ScenarioHashFromResume(t *testing.T) {
	b := (&logBuilder{}).
		add("session_started", m{"scenario": m{"hash": "s1"}}).
		add("session_resumed", m{"scenario": m{"hash": "s2"}})
	assert.Eq(t, summarize(t, b).ScenarioHash, "s2")
}

func TestSummarize_DeniedBeforeStart(t *testing.T) {
	b := (&logBuilder{}).
		add("session_started", nil).
		add("tool_result", m{"call_id": "c1", "tool": "write", "status": "denied"}).
		add("protect_denied", m{"call_id": "c2", "tool": "write", "path": "go.sum", "rule": "go.sum"}).
		add("check_ran", m{"round": 1, "cmd": "make test", "exit_code": 2})
	s := summarize(t, b)
	assert.Eq(t, s.ToolCalls, 0)
	assert.Eq(t, s.ToolResults["denied"], 1)
	assert.Eq(t, s.ProtectDenied, 1)
	if len(s.Checks) != 1 {
		t.Fatalf("checks = %v, want one", s.Checks)
	}
	assert.Eq(t, s.Checks[0], Check{Round: 1, Cmd: "make test", ExitCode: 2})
}

func TestSummarize_LiveTailPartialLine(t *testing.T) {
	b := (&logBuilder{}).add("session_started", nil).add("turn_started", nil)
	r := strings.NewReader(b.String() + `{"v":1,"id":"e0000`)
	s, err := Summarize(r)
	assert.NoErr(t, err)
	assert.Eq(t, s.UnreadableLines, 1)
	assert.Eq(t, s.Ended, false)
}

func TestSummarize_NewerVersion(t *testing.T) {
	b := (&logBuilder{}).add("session_started", nil).
		raw(`{"v":2,"id":"e000002","parent_id":"e000001","seq":2,"ts":"2026-12-21T10:00:02Z","type":"turn_started"}`)
	_, err := Summarize(b.reader())
	var nv *NewerVersionError
	if !errors.As(err, &nv) {
		t.Fatalf("err = %v, want *NewerVersionError", err)
	}
	assert.Eq(t, nv.Line, 2)
	assert.Eq(t, nv.V, 2)
}

func TestSummarize_NotALog(t *testing.T) {
	_, err := Summarize(strings.NewReader("# README\nhello\n"))
	if !errors.Is(err, ErrNoEvents) {
		t.Fatalf("err = %v, want ErrNoEvents", err)
	}
}

func TestSummary_StructuredOutput(t *testing.T) {
	b := (&logBuilder{}).
		add("session_started", nil).
		add("output_checked", m{"round": 1, "valid": false, "errors": []m{{"path": "/a", "message": "required"}}}).
		add("output_checked", m{"round": 2, "valid": true, "structured_output": m{"a": 1}})
	s := summarize(t, b)
	assert.Eq(t, string(s.StructuredOutput), `{"a":1}`)
	assert.Eq(t, len(s.OutputChecks), 2)
	assert.Eq(t, s.OutputChecks[0], OutputCheck{Round: 1, Errors: 1})
	assert.Eq(t, s.OutputChecks[1], OutputCheck{Round: 2, Valid: true})
	raw, err := json.Marshal(s)
	assert.NoErr(t, err)
	if !strings.Contains(string(raw), `"structured_output":{"a":1}`) {
		t.Fatalf("json = %s", raw)
	}
}

func TestSummary_StructuredOutputNullKept(t *testing.T) {
	b := (&logBuilder{}).
		add("session_started", nil).
		add("output_checked", m{"round": 1, "valid": true, "structured_output": nil})
	s := summarize(t, b)
	raw, err := json.Marshal(s)
	assert.NoErr(t, err)
	if !strings.Contains(string(raw), `"structured_output":null`) {
		t.Fatalf("json = %s", raw)
	}
}

func TestSummary_InvalidOnlyHasNoStructuredOutput(t *testing.T) {
	b := (&logBuilder{}).
		add("session_started", nil).
		add("output_checked", m{"round": 1, "valid": false, "errors": []m{{"path": "", "message": "x"}}})
	s := summarize(t, b)
	if s.StructuredOutput != nil {
		t.Fatalf("structured_output = %s", s.StructuredOutput)
	}
	assert.Eq(t, len(s.OutputChecks), 1)
}

func TestSummary_LastOutputCheckWins(t *testing.T) {
	b := (&logBuilder{}).
		add("session_started", nil).
		add("output_checked", m{"round": 1, "valid": true, "structured_output": m{"a": 1}}).
		add("output_checked", m{"round": 2, "valid": false, "errors": []m{{"path": "", "message": "x"}}})
	s := summarize(t, b)
	if s.StructuredOutput != nil {
		t.Fatalf("structured_output = %s, want none after a failed last check", s.StructuredOutput)
	}
	assert.Eq(t, len(s.OutputChecks), 2)
}

func TestSummary_OutputScopedToLastOpen(t *testing.T) {
	b := (&logBuilder{}).
		add("session_started", nil).
		add("output_checked", m{"round": 1, "valid": true, "structured_output": m{"a": 1}}).
		add("session_ended", m{"status": "ok", "exit_code": 0}).
		add("session_resumed", nil).
		add("session_ended", m{"status": "error", "exit_code": 1})
	s := summarize(t, b)
	if s.StructuredOutput != nil {
		t.Fatalf("structured_output = %s, want none from an earlier open", s.StructuredOutput)
	}
	assert.Eq(t, len(s.OutputChecks), 0)

	b.add("session_resumed", nil).
		add("output_checked", m{"round": 1, "valid": true, "structured_output": m{"b": 2}})
	s = summarize(t, b)
	assert.Eq(t, string(s.StructuredOutput), `{"b":2}`)
	assert.Eq(t, len(s.OutputChecks), 1)
	assert.Eq(t, s.OutputChecks[0], OutputCheck{Round: 1, Valid: true})
}

func TestSummary_NoOutputChecks(t *testing.T) {
	s := summarize(t, (&logBuilder{}).add("session_started", nil))
	raw, err := json.Marshal(s)
	assert.NoErr(t, err)
	for _, k := range []string{"structured_output", "output_checks"} {
		if strings.Contains(string(raw), k) {
			t.Fatalf("%s present in %s", k, raw)
		}
	}
}

func TestSummarize_Provenance(t *testing.T) {
	b := (&logBuilder{}).
		add("session_started", m{"jas_version": "0.9.0", "git_head": "aaa", "git_dirty": true}).
		add("session_ended", m{"status": "ok", "exit_code": 0}).
		add("session_resumed", m{"jas_version": "0.9.1", "git_head": "bbb", "git_dirty": false}).
		add("session_ended", m{"status": "ok", "exit_code": 0})
	s := summarize(t, b)
	assert.Eq(t, s.JasVersion, "0.9.1")
	assert.Eq(t, s.GitHead, "bbb")
	if s.GitDirty == nil || *s.GitDirty {
		t.Fatalf("git_dirty = %v, want false from the last open", s.GitDirty)
	}
}

func TestSummarize_NoProvenance(t *testing.T) {
	b := (&logBuilder{}).add("session_started", nil).add("session_ended", m{"status": "ok", "exit_code": 0})
	s := summarize(t, b)
	assert.Eq(t, s.JasVersion, "")
	assert.Eq(t, s.GitHead, "")
	if s.GitDirty != nil {
		t.Fatalf("git_dirty = %v, want absent", *s.GitDirty)
	}
}

func TestSummarize_ToolTime(t *testing.T) {
	b := (&logBuilder{}).
		add("session_started", m{"session_id": "s"}).
		add("tool_started", m{"call_id": "a", "tool": "shell"}).
		add("tool_started", m{"call_id": "b", "tool": "read"}).
		add("tool_result", m{"call_id": "b", "tool": "read", "status": "ok"}).
		add("tool_result", m{"call_id": "a", "tool": "shell", "status": "error"})
	s := summarize(t, b)
	assert.Eq(t, s.ToolTime["shell"], ToolTime{Calls: 1, MS: 3000})
	assert.Eq(t, s.ToolTime["read"], ToolTime{Calls: 1, MS: 1000})
}

// A result written on resume for a start from the previous open must not
// charge the offline gap to the tool.
func TestSummarize_ToolTimeResumeGap(t *testing.T) {
	b := (&logBuilder{}).
		add("session_started", m{"session_id": "s"}).
		add("tool_started", m{"call_id": "a", "tool": "shell"}).
		add("session_resumed", m{"session_id": "s"}).
		add("tool_result", m{"call_id": "a", "tool": "shell", "status": "interrupted"}).
		add("tool_started", m{"call_id": "c", "tool": "shell"}).
		add("tool_result", m{"call_id": "c", "tool": "shell", "status": "denied"})
	s := summarize(t, b)
	assert.Eq(t, len(s.ToolTime), 0)
}

func TestSummarize_ToolTimeStartsResetPerOpen(t *testing.T) {
	b := (&logBuilder{}).
		add("session_started", m{"session_id": "s"}).
		add("tool_started", m{"call_id": "a", "tool": "shell"}).
		add("session_resumed", m{"session_id": "s"}).
		add("tool_result", m{"call_id": "a", "tool": "shell", "status": "ok"})
	assert.Eq(t, len(summarize(t, b).ToolTime), 0)
}

func TestSummarize_ToolTimeRepeatedID(t *testing.T) {
	b := (&logBuilder{}).
		add("session_started", m{"session_id": "s"}).
		add("tool_result", m{"call_id": "x", "tool": "read", "status": "ok"}).
		add("tool_started", m{"call_id": "x", "tool": "read"}).
		add("tool_result", m{"call_id": "x", "tool": "read", "status": "ok"}).
		add("tool_result", m{"call_id": "x", "tool": "read", "status": "ok"})
	s := summarize(t, b)
	assert.Eq(t, s.ToolTime["read"], ToolTime{Calls: 1, MS: 1000})
}

func TestSummarize_ToolTimeBadTS(t *testing.T) {
	b := (&logBuilder{}).add("session_started", m{"session_id": "s"}).
		add("tool_started", m{"call_id": "a", "tool": "shell", "ts": "garbage"}).
		add("tool_result", m{"call_id": "a", "tool": "shell", "status": "ok"})
	assert.Eq(t, len(summarize(t, b).ToolTime), 0)
}

func TestSummarize_ToolTimeNegative(t *testing.T) {
	b := (&logBuilder{}).add("session_started", m{"session_id": "s"}).
		add("tool_started", m{"call_id": "a", "tool": "shell", "ts": "2026-12-21T11:00:00Z"}).
		add("tool_result", m{"call_id": "a", "tool": "shell", "status": "ok"})
	assert.Eq(t, len(summarize(t, b).ToolTime), 0)
}

func TestSummarize_TrimCounts(t *testing.T) {
	b := (&logBuilder{}).add("session_started", nil).
		add("elided", m{"count": 4}).add("elided", m{"count": 2}).add("compaction", m{"summary": "x"})
	s := summarize(t, b)
	assert.Eq(t, s.Elided, 2)
	assert.Eq(t, s.Compactions, 1)
}

func TestSummarize_ToolTimeJSONEmpty(t *testing.T) {
	raw, _ := json.Marshal(summarize(t, (&logBuilder{}).add("session_started", nil)))
	assert.Contains(t, string(raw), `"tool_time":{}`)
}

func TestFormatMS(t *testing.T) {
	for ms, want := range map[int64]string{0: "0.0s", 400: "0.4s", 59_949: "59.9s", 60_000: "1m0s", 552_000: "9m12s", 3_723_400: "1h2m3s"} {
		assert.Eq(t, FormatMS(ms), want)
	}
}

func TestSummarize_SandboxPerOpen(t *testing.T) {
	s := summarize(t, (&logBuilder{}).
		add("session_started", m{"sandbox": m{"level": "required", "backend": "bwrap", "hides": []string{"home"}}}).
		add("session_ended", m{"status": "ok"}).
		add("session_resumed", m{"sandbox": m{"level": "off", "backend": "none"}}).
		add("session_resumed", nil))
	assert.Eq(t, len(s.Sandbox), 3)
	assert.Eq(t, s.Sandbox[0], Sandbox{Level: "required", Backend: "bwrap"})
	assert.Eq(t, s.Sandbox[1], Sandbox{Level: "off", Backend: "none"})
	assert.Eq(t, s.Sandbox[2], Sandbox{})
	assert.Eq(t, SandboxText(s.Sandbox), "bwrap (required); none (off); unknown")
}

func TestSandboxText_CollapsesRepeats(t *testing.T) {
	bw := Sandbox{Level: "strict", Backend: "bwrap"}
	assert.Eq(t, SandboxText([]Sandbox{bw, bw}), "bwrap (strict)")
	assert.Eq(t, SandboxText(nil), "")
}

func TestSummarize_GuardVerdictsByClass(t *testing.T) {
	s := summarize(t, (&logBuilder{}).
		add("session_started", nil).
		add("guard_checked", m{"stage": "result", "class": "clean", "source": "guard"}).
		add("guard_checked", m{"stage": "result", "class": "unavailable", "source": "guard_fallback"}).
		add("guard_checked", m{"class": "flagged", "source": "guard"}).
		add("session_resumed", nil).
		add("guard_checked", m{"stage": "action", "class": "unavailable", "source": "guard"}).
		add("guard_checked", m{"stage": "action", "class": "unsure", "source": "guard"}))
	raw, err := json.Marshal(s)
	assert.NoErr(t, err)
	assert.Contains(t, string(raw), `"guards":{"clean":1,"unsure":1,"flagged":1,"unavailable":2}`)
}

func TestSummarize_NoGuardsWithoutAGuardCheck(t *testing.T) {
	raw, err := json.Marshal(summarize(t, (&logBuilder{}).add("session_started", m{"guard_model": "g"})))
	assert.NoErr(t, err)
	assert.NotContains(t, string(raw), `"guards"`)
}

// A verdict the receipt cannot read must not leave a CI gate on unavailable
// passing.
func TestSummarize_UnreadableGuardClassIsUnavailable(t *testing.T) {
	raw, err := json.Marshal(summarize(t, (&logBuilder{}).
		add("session_started", nil).
		add("guard_checked", m{"class": "novel"}).
		add("guard_checked", nil)))
	assert.NoErr(t, err)
	assert.Contains(t, string(raw), `"guards":{"clean":0,"unsure":0,"flagged":0,"unavailable":2}`)
}
