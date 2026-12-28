package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/jasonli0226/jas-agent/internal/assert"
	"github.com/jasonli0226/jas-agent/providers/fake"
)

func numberedLines(n int) string {
	lines := make([]string, n)
	for i := range lines {
		lines[i] = "line" + strings.Repeat("x", i%3)
	}
	return strings.Join(lines, "\n")
}

func TestChat_SmallPasteStaysInline(t *testing.T) {
	c := newTestChat(t, newTestBackend(t))
	body := numberedLines(pasteMaxLines)
	c.update(tea.PasteMsg{Content: body})
	assert.Eq(t, c.m.input.Value(), body)
}

func TestChat_LargePasteCollapsesAndExpandsOnSubmit(t *testing.T) {
	b := newTestBackend(t, fake.Turn{Text: "ok"})
	c := newTestChat(t, b)
	body := numberedLines(pasteMaxLines + 1)
	c.typeText("see ")
	c.update(tea.PasteMsg{Content: strings.ReplaceAll(body, "\n", "\r\n")})
	assert.Eq(t, c.m.input.Value(), "see [paste #1 +11 lines]")
	c.typeText(" thanks")
	c.key("enter")
	c.pump()
	sent := requestText(b.prov.Requests[0])
	assert.Contains(t, sent, "see "+body+" thanks")
	assert.NotContains(t, sent, "[paste #1")
}

func TestChat_LongSingleLinePasteCollapses(t *testing.T) {
	c := newTestChat(t, newTestBackend(t))
	c.update(tea.PasteMsg{Content: strings.Repeat("a", pasteMaxChars+1)})
	assert.Eq(t, c.m.input.Value(), "[paste #1 1001 chars]")
	c.update(tea.PasteMsg{Content: strings.Repeat("b", pasteMaxChars)})
	assert.Eq(t, c.m.input.Value(), "[paste #1 1001 chars]"+strings.Repeat("b", pasteMaxChars))
}

func TestChat_PasteMarkerDeletesAsOne(t *testing.T) {
	c := newTestChat(t, newTestBackend(t))
	c.typeText("x")
	c.update(tea.PasteMsg{Content: numberedLines(20)})
	c.key("backspace")
	assert.Eq(t, c.m.input.Value(), "x")
	c.key("backspace")
	assert.Eq(t, c.m.input.Value(), "")

	c.update(tea.PasteMsg{Content: numberedLines(20)})
	c.typeText("y")
	c.key("home")
	c.key("delete")
	assert.Eq(t, c.m.input.Value(), "y")
}

func TestChat_HistoryKeepsPasteMarker(t *testing.T) {
	b := newTestBackend(t, fake.Turn{Text: "ok"}, fake.Turn{Text: "ok"})
	c := newTestChat(t, b)
	body := numberedLines(30)
	c.update(tea.PasteMsg{Content: body})
	c.key("enter")
	c.pump()
	c.key("up")
	assert.Eq(t, c.m.input.Value(), "[paste #1 +30 lines]")
	c.key("enter")
	c.pump()
	assert.Contains(t, requestText(b.prov.Requests[1]), body)
}

func TestChat_PastedFileShowsOnlyItsNameAndSendsTheOriginalText(t *testing.T) {
	b := newTestBackend(t, fake.Turn{Text: "ok"})
	path := filepath.Join(b.root, "daily notes.txt")
	assert.NoErr(t, os.WriteFile(path, []byte("private contents"), 0600))
	c := newTestChat(t, b)
	c.typeText("see ")
	drop := "'" + path + "' "
	c.update(tea.PasteMsg{Content: drop})
	assert.Eq(t, c.m.input.Value(), "see "+drop)
	assert.Contains(t, c.printedText(), "📎 daily notes.txt")
	assert.NotContains(t, c.printedText(), path)
	assert.NotContains(t, c.printedText(), "private contents")
	assert.Eq(t, len(b.prov.Requests), 0)

	c.typeText("please")
	c.key("enter")
	c.pump()
	sent := requestText(b.prov.Requests[0])
	assert.Contains(t, sent, "see "+drop+"please")
	assert.NotContains(t, sent, "📎")
	assert.NotContains(t, sent, "private contents")
}

func TestChat_PastedFileRowsUseTheChatRedactor(t *testing.T) {
	b := newTestBackend(t)
	for _, name := range []string{"one.txt", "private.txt"} {
		assert.NoErr(t, os.WriteFile(filepath.Join(b.root, name), nil, 0600))
	}
	c := newTestChatOpts(t, b, Options{Redact: func(s string) string {
		return strings.ReplaceAll(s, "private", "[REDACTED]")
	}})
	c.update(tea.PasteMsg{Content: "one.txt\r\nprivate.txt"})
	assert.Contains(t, c.printedText(), "📎 one.txt")
	assert.Contains(t, c.printedText(), "📎 [REDACTED].txt")
	assert.NotContains(t, c.printedText(), "private.txt")
}

func TestChat_OrdinaryPastesDoNotPrintAttachmentRows(t *testing.T) {
	b := newTestBackend(t)
	assert.NoErr(t, os.WriteFile(filepath.Join(b.root, "one.txt"), nil, 0600))
	c := newTestChat(t, b)
	for _, text := range []string{"missing.txt", b.root, "see one.txt", "one.txt\nsome text", "https://example.org/a.txt", strings.Repeat("one.txt\n", 12)} {
		c.update(tea.PasteMsg{Content: text})
	}
	assert.NotContains(t, c.printedText(), "📎")
}

func TestChat_PastedFileRowsStayInTheirSessionAndOutOfAnswers(t *testing.T) {
	b := newTestBackend(t)
	assert.NoErr(t, os.WriteFile(filepath.Join(b.root, "one.txt"), nil, 0600))
	c := newTestChat(t, b)
	c.update(pastedFilesMsg{gen: c.m.gen - 1, rows: []string{"📎 old.txt"}})
	reply := make(chan string, 1)
	c.update(askMsg{prompt: "answer?", reply: reply})
	c.update(tea.PasteMsg{Content: "one.txt"})
	c.key("enter")
	assert.Eq(t, <-reply, "one.txt")
	assert.NotContains(t, c.printedText(), "📎")
}
