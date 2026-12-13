package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/jasonli0226/jas-agent/core"
)

// statusInfo is what the status line under the input box shows.
type statusInfo struct {
	Profile string // active profile, "" hides the field
	Model   string
	Level   core.Level
	Prompt  int // prompt tokens of the last request
	Window  int // the model's context window
	Relief  int // the window compaction measures against (context_max_tokens); 0 = Window
	In, Out int // session totals of prompt and completion tokens
	Cached  int // of In, prompt tokens read from the provider's cache
	Root    string
	Branch  string // git branch of Root, "" outside a repo
	Title   string // session title, "" when unset
	Queued  int    // steering texts waiting for the run
	Tasks   int    // running background tasks
	Waiting int    // of those, researchers waiting on an approval

	ShowThinking bool // /thinking is on
}

// statusField is one " · "-separated part of the status line. drop orders
// which fields go first when the line is too wide: higher drops sooner, 0
// never drops.
type statusField struct {
	text string // styled
	drop int
}

// Render returns the status line: folder and branch first, then context
// left (coloured as the prompt nears the compaction threshold), the model
// and approval level, token totals and counters. When it is wider than
// width (<= 0 means no limit), fields drop in a fixed order (title, cached
// count, thinking, queued, token totals, profile, model) before the rest
// is cut with an ellipsis.
func (s statusInfo) Render(width int) string {
	fields := s.fields()
	line := joinStatus(fields, -1)
	if width <= 0 {
		return line
	}
	for level := maxStatusDrop; level > 0 && ansi.StringWidth(line) > width; level-- {
		line = joinStatus(fields, level)
	}
	return ansi.Truncate(line, width, "…")
}

const (
	dropModel = iota + 1
	dropProfile
	dropTokens
	dropQueued
	dropThinking
	dropCached
	dropTitle
	maxStatusDrop = dropTitle
)

func (s statusInfo) fields() []statusField {
	dim := func(t string, drop int) statusField { return statusField{dimStyle.Render(t), drop} }
	// The model name, folder, branch and title come from config and disk:
	// escape any control runes before they reach the terminal.
	folder := core.Sanitize(filepath.Base(s.Root))
	if s.Branch != "" {
		folder += " (" + core.Sanitize(s.Branch) + ")"
	}
	fs := []statusField{dim(folder, 0)}
	if s.Window > 0 {
		left := max(100-s.Prompt*100/s.Window, 0)
		fs = append(fs, statusField{s.ctxStyle().Render(fmt.Sprintf("%d%% left", left)), 0})
	}
	if s.Profile != "" {
		fs = append(fs, dim(core.Sanitize(s.Profile), dropProfile))
	}
	fs = append(fs, dim(core.Sanitize(s.Model), dropModel), dim(s.Level.String(), 0))
	tokens := "↑" + formatTokens(s.In)
	if s.Cached > 0 {
		fs = append(fs, dim(tokens+" ("+formatTokens(s.Cached)+" cached) ↓"+formatTokens(s.Out), dropCached))
	}
	fs = append(fs, dim(tokens+" ↓"+formatTokens(s.Out), dropTokens))
	if s.ShowThinking {
		fs = append(fs, dim("thinking shown", dropThinking))
	}
	if s.Tasks > 0 {
		noun := "tasks"
		if s.Tasks == 1 {
			noun = "task"
		}
		t := fmt.Sprintf("%d %s", s.Tasks, noun)
		if s.Waiting > 0 {
			t += fmt.Sprintf(" (%d waiting)", s.Waiting)
		}
		fs = append(fs, dim(t, 0))
	}
	if s.Queued > 0 {
		fs = append(fs, dim(fmt.Sprintf("%d queued", s.Queued), dropQueued))
	}
	if s.Title != "" {
		fs = append(fs, dim(core.Sanitize(s.Title), dropTitle))
	}
	return fs
}

// joinStatus joins the fields kept at drop level (fields with drop >= level
// are left out; level < 0 keeps all). The token totals appear once: with
// the cached count while dropCached is kept, plain after.
func joinStatus(fs []statusField, level int) string {
	keep := func(d int) bool { return level < 0 || d == 0 || d < level }
	var parts []string
	cached := false
	for _, f := range fs {
		switch {
		case f.drop == dropCached:
			if cached = keep(f.drop); cached {
				parts = append(parts, f.text)
			}
		case f.drop == dropTokens && cached:
		case keep(f.drop):
			parts = append(parts, f.text)
		}
	}
	return strings.Join(parts, dimStyle.Render(" · "))
}

// ctxStyle is dim until the prompt reaches 75% of the size at which the
// session compacts (warn), then 90% (hot). The TUI does not see a
// configured compact_reserve_tokens, so it assumes the default.
func (s statusInfo) ctxStyle() lipgloss.Style {
	if s.Window <= 0 {
		return dimStyle
	}
	win := s.Window
	if s.Relief > 0 && s.Relief < win {
		win = s.Relief
	}
	threshold := max(win-core.DefaultCompactReserve, win/2)
	switch {
	case s.Prompt*10 >= threshold*9:
		return ctxHotStyle
	case s.Prompt*4 >= threshold*3:
		return ctxWarnStyle
	}
	return dimStyle
}

// gitBranch reads the branch checked out at root straight from .git (no
// subprocess): the branch name, a short hash when detached, "" outside a
// repo. A linked worktree's .git is a file naming its git dir. Reftable
// repos keep a placeholder HEAD (refs/heads/.invalid) and show no branch.
func gitBranch(root string) string {
	dir := filepath.Join(root, ".git")
	fi, err := os.Stat(dir)
	if err != nil {
		return ""
	}
	if !fi.IsDir() {
		b, ok := readGitFile(dir)
		rest, found := strings.CutPrefix(strings.TrimSpace(b), "gitdir: ")
		if !ok || !found {
			return ""
		}
		if !filepath.IsAbs(rest) {
			rest = filepath.Join(root, rest)
		}
		dir = rest
	}
	b, ok := readGitFile(filepath.Join(dir, "HEAD"))
	if !ok {
		return ""
	}
	head := strings.TrimSpace(b)
	if ref, ok := strings.CutPrefix(head, "ref: refs/heads/"); ok {
		if ref == ".invalid" {
			return ""
		}
		return ref
	}
	if len(head) >= 7 && strings.Trim(head, "0123456789abcdef") == "" {
		return head[:7]
	}
	return ""
}

// maxGitFile bounds what gitBranch reads; HEAD and .git files are tiny.
const maxGitFile = 4096

// readGitFile reads a small regular file. The status line re-reads .git
// after every run, so a FIFO or device the agent left there must not block
// or flood the UI.
func readGitFile(path string) (string, bool) {
	fi, err := os.Stat(path)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > maxGitFile {
		return "", false
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	return string(b), true
}

// formatTokens shortens a token count: 999, 12.3k, 2.5M.
func formatTokens(n int) string {
	switch {
	case n < 1000:
		return fmt.Sprint(n)
	case n < 999_950: // above this %.1fk would print 1000.0k
		return fmt.Sprintf("%.1fk", float64(n)/1000)
	}
	return fmt.Sprintf("%.1fM", float64(n)/1_000_000)
}
