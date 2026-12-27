package receipt

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/jasonli0226/jas-agent/core"
)

const (
	outputMaxLines = 20
	outputMaxBytes = 2048
	argsMaxRunes   = 120
)

type transcriptEvent struct {
	SessionID string `json:"session_id"`
	Content   []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	Text    string          `json:"text"`
	Steer   bool            `json:"steer"`
	Vouched *bool           `json:"vouched"`
	CallID  string          `json:"call_id"`
	Tool    string          `json:"tool"`
	Args    json.RawMessage `json:"args"`
	Status  string          `json:"status"`
	Output  string          `json:"output"`
	Count   int             `json:"count"`
}

// Transcript renders a session log as Markdown to paste into an issue: the
// summary, then prompts, replies and one line per tool call. Every string
// from the log passes through redact, and none may change the document's
// structure: the log can be crafted. The caller still escapes control runes.
func Transcript(r io.Reader, s Summary, redact func(string) string) (string, error) {
	var body strings.Builder
	var calls callTimer
	var verr error
	opens := 0
	_, err := eachEvent(r, func(line int, h header, raw []byte) bool {
		if h.V > core.EventVersion {
			verr = &NewerVersionError{Line: line, V: h.V}
			return false
		}
		var e transcriptEvent
		_ = json.Unmarshal(raw, &e) // an odd-typed field stays zero, as in Summarize
		switch h.Type {
		case core.EvSessionStarted, core.EvSessionResumed:
			calls.reset()
			if opens++; opens > 1 {
				body.WriteString("---\n\n*resumed*\n\n")
			}
		case core.EvUserMessage:
			writeUserMessage(&body, e, redact)
		case core.EvAssistantMessage:
			if e.Text != "" {
				writeSection(&body, "Reply", e.Text, redact)
			}
		case core.EvToolStarted:
			calls.start(e.CallID, h.TS, e.Args)
		case core.EvToolResult:
			start, ms, timed := calls.finish(e.CallID, h.TS, e.Status)
			writeToolCall(&body, e, start, ms, timed, redact)
		case core.EvElided:
			fmt.Fprintf(&body, "*elided %d old tool results*\n\n", e.Count)
		case core.EvCompaction:
			body.WriteString("*context compacted*\n\n")
		}
		return true
	})
	if err != nil {
		return "", err
	}
	if verr != nil {
		return "", verr
	}
	var out strings.Builder
	out.WriteString("# jas session")
	if s.SessionID != "" {
		out.WriteString(" " + inline(s.SessionID, redact))
	}
	out.WriteString("\n\n")
	writeSummary(&out, s, redact)
	out.WriteString("## Transcript\n\n")
	out.WriteString(body.String())
	return strings.TrimRight(out.String(), "\n") + "\n", nil
}

func writeSummary(w *strings.Builder, s Summary, redact func(string) string) {
	if s.Ended {
		fmt.Fprintf(w, "- status: %s", inline(s.Status, redact))
		if s.ExitCode != nil {
			fmt.Fprintf(w, ", exit %d", *s.ExitCode)
		}
		if s.Reason != "" {
			fmt.Fprintf(w, " (%s)", inline(s.Reason, redact))
		}
		w.WriteString("\n")
	} else {
		w.WriteString("- status: not ended\n")
	}
	fmt.Fprintf(w, "- duration: %s, turns %d, opens %d\n", FormatMS(s.DurationMS), s.Turns, s.Opens)
	fmt.Fprintf(w, "- tokens: prompt %d, completion %d, cached %d\n", s.PromptTokens, s.CompletionTokens, s.CachedTokens)
	fmt.Fprintf(w, "- tool calls: %d", s.ToolCalls)
	if tt := ToolTimeText(s.ToolTime); tt != "" {
		fmt.Fprintf(w, "; tool time: %s", inline(tt, redact))
	}
	w.WriteString("\n")
	if s.Elided > 0 || s.Compactions > 0 {
		fmt.Fprintf(w, "- context: elided %d, compacted %d\n", s.Elided, s.Compactions)
	}
	for _, c := range s.Checks {
		fmt.Fprintf(w, "- check round %d: %s → exit %d\n", c.Round, codeSpan(oneLine(redact(c.Cmd))), c.ExitCode)
	}
	if n := len(s.OutputChecks); n > 0 {
		if last := s.OutputChecks[n-1]; last.Valid {
			fmt.Fprintf(w, "- output: valid (round %d)\n", last.Round)
		} else {
			fmt.Fprintf(w, "- output: invalid after %d rounds\n", n)
		}
	}
	var meta []string
	if s.JasVersion != "" {
		meta = append(meta, "jas: "+inline(s.JasVersion, redact))
	}
	if s.GitHead != "" {
		g := "git: " + inline(s.GitHead, redact)
		if s.GitDirty != nil && *s.GitDirty {
			g += " (uncommitted changes)"
		}
		meta = append(meta, g)
	}
	if st := SandboxText(s.Sandbox); st != "" {
		meta = append(meta, "sandbox: "+inline(st, redact))
	}
	if len(meta) > 0 {
		fmt.Fprintf(w, "- %s\n", strings.Join(meta, "; "))
	}
	if s.Path != "" {
		fmt.Fprintf(w, "- path: %s\n", inline(s.Path, redact))
	}
	w.WriteString("\n")
}

func writeUserMessage(w *strings.Builder, e transcriptEvent, redact func(string) string) {
	var parts []string
	for _, c := range e.Content {
		if c.Type == "text" && c.Text != "" {
			parts = append(parts, c.Text)
		}
	}
	if len(parts) == 0 {
		return
	}
	heading := "Prompt"
	switch {
	case e.Steer:
		heading = "Steer"
	case e.Vouched != nil && !*e.Vouched:
		heading = "Message (not typed)"
	}
	writeSection(w, heading, strings.Join(parts, "\n\n"), redact)
}

// writeSection keeps the text's Markdown, since replies are Markdown, but
// escapes HTML and closes a fence the text left open, so neither can swallow
// the sections after it.
func writeSection(w *strings.Builder, heading, text string, redact func(string) string) {
	t := strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(redact(text))
	t = inertText(strings.TrimRight(t, "\n"))
	fmt.Fprintf(w, "### %s\n\n%s%s\n\n", heading, t, closeOpenFence(t))
}

func writeToolCall(w *strings.Builder, e transcriptEvent, start *callStart, ms int64, timed bool, redact func(string) string) {
	fmt.Fprintf(w, "- **%s**", inline(e.Tool, redact))
	if start != nil {
		if a := shortArgs(e.Tool, start.args); a != "" {
			w.WriteString(" " + codeSpan(cutRunes(oneLine(redact(a)), argsMaxRunes)))
		}
	}
	fmt.Fprintf(w, " — %s", inline(e.Status, redact))
	if timed {
		fmt.Fprintf(w, ", %s", FormatMS(ms))
	}
	w.WriteString("\n\n")
	out := strings.TrimRight(redact(e.Output), "\n")
	if out == "" {
		return
	}
	shown, note := cutOutput(out)
	fmt.Fprintf(w, "<details><summary>output</summary>\n\n%s\n\n", fence(shown))
	if note != "" {
		w.WriteString(note + "\n\n")
	}
	w.WriteString("</details>\n\n")
}

func shortArgs(tool string, args json.RawMessage) string {
	if len(args) == 0 || string(args) == "null" {
		return ""
	}
	var fields map[string]any
	_ = json.Unmarshal(args, &fields)
	key := ""
	switch tool {
	case "shell":
		key = "command"
	case "read", "write", "edit", "ls":
		key = "path"
	}
	if v, ok := fields[key].(string); ok && key != "" {
		return v
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, args); err != nil {
		return ""
	}
	return compact.String()
}

func cutOutput(out string) (shown, note string) {
	lines := strings.Split(out, "\n")
	if len(lines) > outputMaxLines {
		note = fmt.Sprintf("… (%d more lines)", len(lines)-outputMaxLines)
		lines = lines[:outputMaxLines]
	}
	shown = strings.Join(lines, "\n")
	if len(shown) > outputMaxBytes {
		cut := outputMaxBytes
		for cut > 0 && !utf8.RuneStart(shown[cut]) {
			cut--
		}
		shown = shown[:cut]
		if note == "" {
			note = "… (output cut)"
		}
	}
	return shown, note
}

// inline makes a log value safe inside a line of Markdown.
func inline(s string, redact func(string) string) string {
	return inertText(oneLine(redact(s)))
}

func inertText(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

func oneLine(s string) string {
	return strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ").Replace(s)
}

func cutRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n-1]) + "…"
}

func longestRun(s string, c byte) int {
	best, cur := 0, 0
	for i := 0; i < len(s); i++ {
		if s[i] == c {
			cur++
			best = max(best, cur)
		} else {
			cur = 0
		}
	}
	return best
}

// codeSpan and fence use one more backtick than the content's longest run,
// so log text cannot close them early.
func codeSpan(s string) string {
	d := strings.Repeat("`", longestRun(s, '`')+1)
	if strings.HasPrefix(s, "`") || strings.HasSuffix(s, "`") {
		s = " " + s + " "
	}
	return d + s + d
}

func fence(s string) string {
	d := strings.Repeat("`", max(3, longestRun(s, '`')+1))
	return d + "\n" + s + "\n" + d
}

// closeOpenFence returns the line that closes a fenced code block s leaves
// open (CommonMark: a run of 3+ backticks or tildes at the start of a line,
// closed by a longer-or-equal run of the same character followed only by
// spaces or tabs), or "".
func closeOpenFence(s string) string {
	var open byte
	openLen := 0
	for _, line := range strings.Split(s, "\n") {
		t := strings.TrimLeft(line, " ")
		if len(line)-len(t) > 3 || t == "" || (t[0] != '`' && t[0] != '~') {
			continue
		}
		c := t[0]
		n := 0
		for n < len(t) && t[n] == c {
			n++
		}
		if n < 3 {
			continue
		}
		rest := t[n:]
		switch {
		case open == 0:
			if c == '`' && strings.Contains(rest, "`") {
				continue
			}
			open, openLen = c, n
		case c == open && n >= openLen && strings.Trim(rest, " \t") == "":
			open = 0
		}
	}
	if open == 0 {
		return ""
	}
	return "\n" + strings.Repeat(string(open), openLen)
}
