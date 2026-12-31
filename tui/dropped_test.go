package tui

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/jasonli0226/jas-agent/internal/assert"
	"github.com/jasonli0226/jas-agent/providers/fake"
)

func writeDropFiles(t *testing.T, dir string, names ...string) {
	t.Helper()
	for _, n := range names {
		assert.NoErr(t, os.WriteFile(filepath.Join(dir, n), []byte("private contents"), 0o600))
	}
}

func TestDroppedFiles(t *testing.T) {
	windows := runtime.GOOS == "windows"
	dir := t.TempDir()
	writeDropFiles(t, dir, "a.txt", "shot (1).png")
	a, shot := filepath.Join(dir, "a.txt"), filepath.Join(dir, "shot (1).png")
	both := "a.txt|shot (1).png"
	uri := url.URL{Scheme: "file", Path: "/" + strings.TrimPrefix(filepath.ToSlash(shot), "/")}

	for name, tc := range map[string]struct{ text, want string }{
		"plain":                {a, "a.txt"},
		"trailing space":       {a + " ", "a.txt"},
		"unquoted spaces":      {shot, "shot (1).png"},
		"double quotes":        {`"` + shot + `"`, "shot (1).png"},
		"several on one line":  {a + ` "` + shot + `"`, both},
		"one per line":         {a + "\r\n" + shot + "\r\n", both},
		"carriage returns":     {a + "\r" + shot, both},
		"file URI":             {uri.String(), "shot (1).png"},
		"file URI on a host":   {"file://example.org" + uri.Path, ""},
		"relative path":        {"a.txt", ""},
		"directory":            {dir, ""},
		"missing file":         {a + ".gone", ""},
		"path inside prose":    {"see " + a, ""},
		"file and missing one": {a + " " + a + ".gone", ""},
		"open quote":           {`"` + a, ""},
		"web URL":              {"https://example.org/a.txt", ""},
		"blank":                {" \n", ""},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Eq(t, strings.Join(droppedFiles(tc.text, windows), "|"), tc.want)
		})
	}
}

func TestDroppedFiles_ShellEscapes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a backslash separates path elements on Windows")
	}
	dir := t.TempDir()
	writeDropFiles(t, dir, "shot (1).png", "it's.txt")
	assert.Eq(t, strings.Join(droppedFiles(dir+`/shot\ \(1\).png `+dir+`/it\'s.txt`, false), "|"), "shot (1).png|it's.txt")
	assert.Eq(t, strings.Join(droppedFiles("'"+dir+`/it'\''s.txt'`, false), "|"), "it's.txt")
}

func TestDropWords_WindowsKeepsBackslashesAndApostrophes(t *testing.T) {
	words, ok := dropWords(`"C:\my docs\a.txt" C:\it's.txt`, true)
	assert.Eq(t, ok, true)
	assert.Eq(t, strings.Join(words, "|"), `C:\my docs\a.txt|C:\it's.txt`)
}

func TestDroppedFile_NeverStatsAUNCPath(t *testing.T) {
	// On Unix this path exists, so only the UNC rule can refuse it.
	f := filepath.Join(t.TempDir(), "a.txt")
	assert.NoErr(t, os.WriteFile(f, nil, 0o600))
	_, ok := droppedFile("/"+filepath.ToSlash(f), true)
	if runtime.GOOS != "windows" {
		assert.Eq(t, ok, false)
	}
	_, ok = droppedFile(`\\host\share\a.txt`, true)
	assert.Eq(t, ok, false)
}

func TestDroppedRows_CapsAndSanitizes(t *testing.T) {
	names := make([]string, droppedRowsMax+2)
	for i := range names {
		names[i] = fmt.Sprintf("f%d.txt", i)
	}
	names[0] = "a\nb\x1b[31m.txt"
	rows := droppedRows(names)
	assert.Eq(t, len(rows), droppedRowsMax+1)
	assert.Eq(t, rows[droppedRowsMax], "… +2 more files")
	assert.NotContains(t, rows[0], "\n")
	assert.NotContains(t, rows[0], "\x1b")
}

func TestChat_DroppedFileEchoesARowAndSendsOnlyThePath(t *testing.T) {
	b := newTestBackend(t, fake.Turn{Text: "ok"})
	writeDropFiles(t, b.root, "daily notes.txt")
	drop := `"` + filepath.Join(b.root, "daily notes.txt") + `" `
	c := newTestChat(t, b)
	c.update(tea.PasteMsg{Content: drop})
	assert.Eq(t, c.m.input.Value(), drop)
	assert.Contains(t, c.printedText(), "📎 daily notes.txt")

	c.typeText("summarize")
	c.key("enter")
	c.pump()
	sent := requestText(b.prov.Requests[0])
	assert.Contains(t, sent, drop+"summarize")
	assert.NotContains(t, sent, "📎")
	assert.NotContains(t, sent, "private contents")
}

func TestChat_LargeDropCollapsesAndStillEchoesRows(t *testing.T) {
	b := newTestBackend(t)
	writeDropFiles(t, b.root, "a.txt")
	c := newTestChat(t, b)
	c.update(tea.PasteMsg{Content: strings.Repeat(filepath.Join(b.root, "a.txt")+"\n", pasteMaxLines+1)})
	assert.Contains(t, c.m.input.Value(), "[paste #1")
	assert.Contains(t, c.printedText(), "📎 a.txt")
	assert.Contains(t, c.printedText(), "… +1 more files")
}

func TestChat_DroppedFileRowIsRedacted(t *testing.T) {
	b := newTestBackend(t)
	writeDropFiles(t, b.root, "hunter2.txt")
	c := newTestChatOpts(t, b, Options{Redact: func(s string) string {
		return strings.ReplaceAll(s, "hunter2", "[REDACTED]")
	}})
	c.update(tea.PasteMsg{Content: filepath.Join(b.root, "hunter2.txt")})
	assert.Contains(t, c.printedText(), "📎 [REDACTED].txt")
}

func TestChat_PathPastedIntoAPromptAnswerEchoesNoRow(t *testing.T) {
	b := newTestBackend(t)
	writeDropFiles(t, b.root, "a.txt")
	path := filepath.Join(b.root, "a.txt")
	c := newTestChat(t, b)
	reply := make(chan string, 1)
	c.update(askMsg{prompt: "answer?", reply: reply})
	c.update(tea.PasteMsg{Content: path})
	c.key("enter")
	assert.Eq(t, <-reply, path)
	assert.NotContains(t, c.printedText(), "📎")
}
