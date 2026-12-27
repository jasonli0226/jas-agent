package receipt

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
)

func text(s string) []any { return []any{m{"type": "text", "text": s}} }

func transcript(t *testing.T, b *logBuilder, redact func(string) string) string {
	t.Helper()
	s := summarize(t, b)
	out, err := Transcript(b.reader(), s, redact)
	assert.NoErr(t, err)
	return out
}

func noRedact(s string) string { return s }

// assertOrder fails unless every want appears in out, each after the last.
func assertOrder(t *testing.T, out string, wants ...string) {
	t.Helper()
	rest := out
	for _, w := range wants {
		i := strings.Index(rest, w)
		if i < 0 {
			t.Fatalf("missing (or out of order) %q in:\n%s", w, out)
		}
		rest = rest[i+len(w):]
	}
}

func TestTranscript_Shape(t *testing.T) {
	b := (&logBuilder{}).
		add("session_started", m{"session_id": "sid"}).
		add("user_message", m{"content": text("fix it")}).
		add("assistant_message", m{"text": "Looking.", "final": false}).
		add("tool_started", m{"call_id": "a", "tool": "shell", "args": m{"command": "go test ./..."}}).
		add("tool_result", m{"call_id": "a", "tool": "shell", "status": "ok", "output": "ok\n"}).
		add("elided", m{"count": 3}).
		add("assistant_message", m{"text": "Done.", "final": true})
	out := transcript(t, b, noRedact)
	if !strings.HasPrefix(out, "# jas session sid\n") {
		t.Fatalf("header: %q", out[:min(len(out), 40)])
	}
	assertOrder(t, out,
		"## Transcript",
		"### Prompt\n\nfix it",
		"### Reply\n\nLooking.",
		"- **shell** `go test ./...` — ok, 1.0s",
		"<details><summary>output</summary>",
		"*elided 3 old tool results*",
		"### Reply\n\nDone.",
	)
}

func TestTranscript_HeadingsForUntypedAndSteer(t *testing.T) {
	b := (&logBuilder{}).add("session_started", m{"session_id": "s"}).
		add("user_message", m{"content": text("check failed"), "vouched": false}).
		add("user_message", m{"content": text("go left"), "steer": true})
	out := transcript(t, b, noRedact)
	assertOrder(t, out, "### Message (not typed)\n\ncheck failed", "### Steer\n\ngo left")
}

func TestTranscript_Resumed(t *testing.T) {
	b := (&logBuilder{}).add("session_started", nil).
		add("user_message", m{"content": text("one")}).
		add("session_resumed", nil).
		add("user_message", m{"content": text("two")})
	out := transcript(t, b, noRedact)
	if !strings.HasPrefix(out, "# jas session\n") {
		t.Fatalf("header without id: %q", out[:min(len(out), 40)])
	}
	assertOrder(t, out, "one", "---\n\n*resumed*", "two")
}

func TestTranscript_InertLogText(t *testing.T) {
	evil := "use ``` and </details> <img src=x>"
	b := (&logBuilder{}).add("session_started", m{"session_id": "s"}).
		add("user_message", m{"content": text(evil)}).
		add("assistant_message", m{"text": evil, "final": false}).
		add("tool_started", m{"call_id": "a", "tool": "shell", "args": m{"command": "echo `x` ``y``"}}).
		add("tool_result", m{"call_id": "a", "tool": "shell", "status": "ok", "output": "a\n````\n</details>\n"}).
		add("assistant_message", m{"text": "after", "final": true})
	out := transcript(t, b, noRedact)
	// one inside the output fence (literal there), one closing the block
	assert.Eq(t, strings.Count(out, "</details>"), 2)
	assert.Eq(t, strings.Count(out, "&lt;/details&gt;"), 2)
	assert.NotContains(t, out, "<img")
	assert.Contains(t, out, "&lt;img")
	assert.Contains(t, out, "`````\n")
	assert.Contains(t, out, "``` echo `x` ``y`` ```")
}

func TestTranscript_UnclosedFenceClosed(t *testing.T) {
	b := (&logBuilder{}).add("session_started", nil).
		add("user_message", m{"content": text("look:\n~~~~go\nx := 1")}).
		add("assistant_message", m{"text": "ok", "final": true})
	out := transcript(t, b, noRedact)
	assert.Contains(t, out, "x := 1\n~~~~\n\n### Reply")
}

func TestTranscript_OutputCut(t *testing.T) {
	lines := make([]string, 1000)
	for i := range lines {
		lines[i] = fmt.Sprintf("line %d", i+1)
	}
	b := (&logBuilder{}).add("session_started", nil).
		add("tool_started", m{"call_id": "a", "tool": "shell", "args": m{"command": "seq"}}).
		add("tool_result", m{"call_id": "a", "tool": "shell", "status": "ok", "output": strings.Join(lines, "\n")})
	out := transcript(t, b, noRedact)
	assert.Contains(t, out, "line 20\n")
	assert.NotContains(t, out, "line 21\n")
	assert.Contains(t, out, "… (980 more lines)")

	big := strings.Repeat("é", 5000)
	b = (&logBuilder{}).add("session_started", nil).
		add("tool_started", m{"call_id": "a", "tool": "shell", "args": m{"command": "x"}}).
		add("tool_result", m{"call_id": "a", "tool": "shell", "status": "ok", "output": big})
	out = transcript(t, b, noRedact)
	assert.Contains(t, out, "… (output cut)")
	start := strings.Index(out, "```\n") + 4
	end := strings.Index(out[start:], "\n```")
	if end < 0 || end > outputMaxBytes || !strings.HasPrefix(big, out[start:start+end]) {
		t.Fatalf("cut block is %d bytes or not a rune-aligned prefix", end)
	}
}

func TestTranscript_ShortArgs(t *testing.T) {
	b := (&logBuilder{}).add("session_started", nil).
		add("tool_started", m{"call_id": "a", "tool": "read", "args": m{"path": "a.go"}}).
		add("tool_result", m{"call_id": "a", "tool": "read", "status": "ok"}).
		add("tool_started", m{"call_id": "b", "tool": "grep", "args": m{"pattern": strings.Repeat("z", 200)}}).
		add("tool_result", m{"call_id": "b", "tool": "grep", "status": "error"}).
		add("tool_started", m{"call_id": "c", "tool": "shell", "args": m{"command": "cat <<EOF\nhi\n\nEOF"}}).
		add("tool_result", m{"call_id": "c", "tool": "shell", "status": "ok"}).
		add("tool_result", m{"call_id": "d", "tool": "web_fetch", "status": "denied"})
	out := transcript(t, b, noRedact)
	assert.Contains(t, out, "- **read** `a.go` — ok, 1.0s\n")
	assert.Contains(t, out, "- **grep** `{\"pattern\":\""+strings.Repeat("z", 107)+"…` — error, 1.0s\n")
	assert.Contains(t, out, "- **shell** `cat <<EOF hi  EOF` — ok, 1.0s\n")
	assert.Contains(t, out, "- **web_fetch** — denied\n")
	assert.NotContains(t, out, "<details>")
}

func TestTranscript_RedactApplied(t *testing.T) {
	b := (&logBuilder{}).add("session_started", m{"session_id": "s"}).
		add("user_message", m{"content": text("p SECRET")}).
		add("assistant_message", m{"text": "r SECRET", "final": false}).
		add("tool_started", m{"call_id": "a", "tool": "shell", "args": m{"command": "echo SECRET"}}).
		add("tool_result", m{"call_id": "a", "tool": "shell", "status": "ok", "output": "SECRET"}).
		add("session_ended", m{"status": "ok", "reason": "SECRET"})
	out := transcript(t, b, strings.NewReplacer("SECRET", "[redacted]").Replace)
	assert.NotContains(t, out, "SECRET")
	assert.Contains(t, out, "[redacted]")
}

func TestTranscript_NewerVersion(t *testing.T) {
	b := (&logBuilder{}).add("session_started", nil)
	b.raw(`{"v":99,"id":"x","seq":9,"ts":"2026-12-21T10:00:09Z","type":"user_message"}`)
	_, err := Transcript(b.reader(), Summary{}, noRedact)
	var nv *NewerVersionError
	if !errors.As(err, &nv) {
		t.Fatalf("err = %v, want NewerVersionError", err)
	}
}

// A closing fence followed by \r or a no-break space is no closing fence to a
// Markdown renderer, so it must not count as one here either.
func TestTranscript_FenceCloseCRLFAndNBSP(t *testing.T) {
	for _, prompt := range []string{"see\r\n```go\r\nx := 1\r\n```\r\nafter", "see\n```go\nx := 1\n```\u00a0\nafter"} {
		b := (&logBuilder{}).add("session_started", nil).
			add("user_message", m{"content": text(prompt)}).
			add("assistant_message", m{"text": "ok", "final": true})
		out := transcript(t, b, noRedact)
		assert.NotContains(t, out, "\r")
		i := strings.Index(out, "### Reply")
		if closeOpenFence(out[:i]) != "" {
			t.Fatalf("fence left open before the reply for %q:\n%s", prompt, out)
		}
	}
}

func TestTranscript_Sandbox(t *testing.T) {
	out := transcript(t, (&logBuilder{}).add("session_started", m{"jas_version": "1.9.0",
		"sandbox": m{"level": "required", "backend": "<bwrap>"}}), noRedact)
	assert.Contains(t, out, "- jas: 1.9.0; sandbox: &lt;bwrap&gt; (required)\n")
}
