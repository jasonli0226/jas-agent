package tui

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/jasonli0226/jas-agent/core"
)

// droppedRowsMax caps the rows one drop prints.
const droppedRowsMax = 10

type droppedFilesMsg struct{ names []string }

// echoDropped returns a command that looks up the files a paste names. A
// terminal sends a dropped file as a paste of its path. The lookup stays out
// of Update because a stat can block on a slow mount.
func echoDropped(text string, windows bool) tea.Cmd {
	return func() tea.Msg {
		names := droppedFiles(text, windows)
		if len(names) == 0 {
			return nil
		}
		return droppedFilesMsg{names}
	}
}

func droppedRows(names []string) []string {
	shown := names[:min(len(names), droppedRowsMax)]
	rows := make([]string, 0, len(shown)+1)
	for _, n := range shown {
		rows = append(rows, "📎 "+core.SanitizeLine(n))
	}
	if more := len(names) - len(shown); more > 0 {
		rows = append(rows, fmt.Sprintf("… +%d more files", more))
	}
	return rows
}

// droppedFiles returns the base names of the files text names, or nil unless
// text is nothing but absolute paths of existing regular files.
func droppedFiles(text string, windows bool) []string {
	var names []string
	for line := range strings.Lines(strings.ReplaceAll(text, "\r", "\n")) {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		// Some terminals send a path with spaces unquoted.
		if name, ok := droppedFile(line, windows); ok {
			names = append(names, name)
			continue
		}
		words, ok := dropWords(line, windows)
		if !ok {
			return nil
		}
		for _, w := range words {
			name, ok := droppedFile(w, windows)
			if !ok {
				return nil
			}
			names = append(names, name)
		}
	}
	return names
}

func droppedFile(path string, windows bool) (name string, ok bool) {
	if strings.HasPrefix(path, "file://") {
		u, err := url.Parse(path)
		if err != nil || (u.Host != "" && u.Host != "localhost") {
			return "", false
		}
		path = u.Path
		if windows {
			path = strings.TrimPrefix(path, "/")
		}
	}
	// A stat of a UNC path would send the user's credentials to that host.
	if windows && len(path) > 1 && strings.ContainsRune(`\/`, rune(path[0])) && strings.ContainsRune(`\/`, rune(path[1])) {
		return "", false
	}
	if !filepath.IsAbs(path) {
		return "", false
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return "", false
	}
	return filepath.Base(path), true
}

// dropWords splits a line the way terminals quote dropped paths: shell
// quotes, plus backslash escapes except on Windows, where a backslash
// separates path elements. ok is false when a quote is left open.
func dropWords(line string, windows bool) (words []string, ok bool) {
	var (
		b      strings.Builder
		quote  rune
		escape bool
		inWord bool
	)
	for _, r := range line {
		switch {
		case escape:
			b.WriteRune(r)
			escape = false
		case r == '\\' && !windows && quote != '\'':
			escape, inWord = true, true
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				b.WriteRune(r)
			}
		case r == '"' || (r == '\'' && !windows):
			quote, inWord = r, true
		case r == ' ' || r == '\t':
			if inWord {
				words = append(words, b.String())
				b.Reset()
				inWord = false
			}
		default:
			b.WriteRune(r)
			inWord = true
		}
	}
	if inWord {
		words = append(words, b.String())
	}
	return words, quote == 0 && !escape
}
