package core

import (
	"fmt"
	"sort"
	"strings"
)

const (
	// ReviewPreviewLines is how many lines of a fetched page a review shows.
	ReviewPreviewLines = 5
	// ReviewPreviewCols cuts each preview line; the gate does not know the
	// terminal width, so the chat wraps the prompt to it afterward.
	ReviewPreviewCols = 200
)

// PreviewLines returns the first ReviewPreviewLines lines of text and the
// line count (a trailing newline does not add one).
func PreviewLines(text string) ([]string, int) {
	if text == "" {
		return nil, 0
	}
	var out []string
	rest := text
	for len(out) < ReviewPreviewLines && rest != "" {
		var l string
		l, rest, _ = strings.Cut(rest, "\n")
		out = append(out, l)
	}
	n := strings.Count(strings.TrimSuffix(text, "\n"), "\n") + 1
	return out, n
}

// CutRunes cuts s to max runes, marking the cut.
func CutRunes(s string, max int) string {
	if r := []rune(s); len(r) > max {
		return string(r[:max-1]) + "…"
	}
	return s
}

// HumanSize writes n bytes as B, KB or MB.
func HumanSize(n int) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	}
	return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
}

// VerdictLine is the one-line guard summary both gates show. Scores print in
// sorted key order, which is the guard's question order (core cannot import
// the guard package).
func VerdictLine(v *Verdict) string {
	if v.Class == VerdictUnavailable {
		return "guard unavailable: " + SanitizeLine(v.Err)
	}
	keys := make([]string, 0, len(v.Scores))
	for k := range v.Scores {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = fmt.Sprintf("%s %.2f", SanitizeLine(k), v.Scores[k])
	}
	s := fmt.Sprintf("guard %s (%s)", SanitizeLine(string(v.Class)), SanitizeLine(v.Model))
	if len(parts) > 0 {
		s += ": " + strings.Join(parts, " · ")
	}
	return s
}

// FlaggedKeys lists the guard questions scored at or above half, or the top
// one when the configured threshold sits lower; the gates do not know it.
func FlaggedKeys(v *Verdict) []string {
	var ks []string
	top, topKey := -1.0, ""
	for k, s := range v.Scores {
		if s >= 0.5 {
			ks = append(ks, k)
		}
		if s > top || (s == top && k < topKey) {
			top, topKey = s, k
		}
	}
	if len(ks) == 0 && topKey != "" {
		ks = []string{topKey}
	}
	sort.Strings(ks)
	return ks
}
