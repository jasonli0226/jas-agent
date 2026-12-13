package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/internal/assert"
)

func TestStatus_Format(t *testing.T) {
	s := statusInfo{Model: "glm", Level: core.ShellOnly, Prompt: 5000, Window: 10000, In: 10000, Out: 2345, Root: "/x/jas"}
	assert.Eq(t, ansi.Strip(s.Render(0)), "jas · 50% left · glm · shell · ↑10.0k ↓2.3k")

	s.Branch, s.Queued = "main", 2
	assert.Eq(t, ansi.Strip(s.Render(0)), "jas (main) · 50% left · glm · shell · ↑10.0k ↓2.3k · 2 queued")
}

// The cached share of ↑ shows beside it once any prompt token was cached,
// so a long session's total does not read as fresh input (#343).
func TestStatus_CachedShare(t *testing.T) {
	s := statusInfo{Model: "glm", Level: core.ShellOnly, In: 2_500_000, Cached: 1_900_000, Out: 12_000, Root: "/x/jas"}
	assert.Eq(t, ansi.Strip(s.Render(0)), "jas · glm · shell · ↑2.5M (1.9M cached) ↓12.0k")
}

func TestStatus_ThinkingShown(t *testing.T) {
	s := statusInfo{Model: "glm", Level: core.ShellOnly, Root: "/x/jas"}
	assert.Eq(t, ansi.Strip(s.Render(0)), "jas · glm · shell · ↑0 ↓0")

	s.ShowThinking = true
	assert.Eq(t, ansi.Strip(s.Render(0)), "jas · glm · shell · ↑0 ↓0 · thinking shown")
}

func TestStatus_CtxThresholdStyle(t *testing.T) {
	// Window 100k with the default reserve compacts above 83,616 tokens:
	// warn from 75% of that, hot from 90%.
	s := statusInfo{Model: "glm", Level: core.ShellOnly, Window: 100_000, Root: "/x/jas"}
	s.Prompt = 10_000
	low := s.Render(0)
	assert.NotContains(t, low, ctxWarnStyle.Render("90% left"))
	assert.NotContains(t, low, ctxHotStyle.Render("90% left"))
	s.Prompt = 70_000
	assert.Contains(t, s.Render(0), ctxWarnStyle.Render("30% left"))
	s.Prompt = 80_000
	assert.Contains(t, s.Render(0), ctxHotStyle.Render("20% left"))
}

func TestStatus_TokenFormats(t *testing.T) {
	assert.Eq(t, formatTokens(999), "999")
	assert.Eq(t, formatTokens(1000), "1.0k")
	assert.Eq(t, formatTokens(2_500_000), "2.5M")
}

func TestStatus_TruncatesToWidth(t *testing.T) {
	s := statusInfo{Model: "glm", Level: core.ShellOnly, Prompt: 5000, Window: 10000, In: 12345, Root: "/x/jas", Branch: "main"}
	got := ansi.Strip(s.Render(20))
	assert.Eq(t, len([]rune(got)) <= 20, true)
	assert.Eq(t, strings.HasSuffix(got, "…"), true)
}

// A narrow line drops fields by priority (title, cached count, thinking,
// queued, token totals, profile, model) and keeps folder, branch, context
// left and the approval level (#405).
func TestStatus_DropsFieldsByWidth(t *testing.T) {
	s := statusInfo{Profile: "ds", Model: "glm", Level: core.ShellOnly, Prompt: 5000, Window: 10000,
		In: 12345, Cached: 2000, Out: 10, Root: "/x/jas", Branch: "main", Title: "fix the parser", Queued: 1, ShowThinking: true}
	full := ansi.Strip(s.Render(0))
	assert.Eq(t, full, "jas (main) · 50% left · ds · glm · shell · ↑12.3k (2.0k cached) ↓10 · thinking shown · 1 queued · fix the parser")
	// Each tier, rendered at exactly its own width, keeps every field it has.
	for _, want := range []string{
		"jas (main) · 50% left · ds · glm · shell · ↑12.3k (2.0k cached) ↓10 · thinking shown · 1 queued",
		"jas (main) · 50% left · ds · glm · shell · ↑12.3k ↓10 · thinking shown · 1 queued",
		"jas (main) · 50% left · ds · glm · shell · ↑12.3k ↓10 · 1 queued",
		"jas (main) · 50% left · ds · glm · shell · ↑12.3k ↓10",
		"jas (main) · 50% left · ds · glm · shell",
		"jas (main) · 50% left · glm · shell",
		"jas (main) · 50% left · shell",
	} {
		assert.Eq(t, ansi.Strip(s.Render(ansi.StringWidth(want))), want)
	}
	got := ansi.Strip(s.Render(20))
	assert.Eq(t, ansi.StringWidth(got), 20)
	assert.Eq(t, strings.HasSuffix(got, "…"), true)
}

func TestStatus_SanitizesModelRootAndBranch(t *testing.T) {
	s := statusInfo{Model: "glm\x1b[2J\x07", Level: core.ShellOnly, Root: "/x/j\x1bas", Branch: "b\x1b"}
	got := s.Render(0)
	assert.NotContains(t, got, "\x1b[2J")
	assert.NotContains(t, got, "\x07")
	assert.Eq(t, ansi.Strip(got), `j\x1bas (b\x1b) · glm\x1b[2J\x07 · shell · ↑0 ↓0`)
}

func TestGitBranch(t *testing.T) {
	write := func(path, body string) {
		t.Helper()
		assert.NoErr(t, os.MkdirAll(filepath.Dir(path), 0o755))
		assert.NoErr(t, os.WriteFile(path, []byte(body), 0o644))
	}
	repo := t.TempDir()
	write(filepath.Join(repo, ".git", "HEAD"), "ref: refs/heads/feat/x\n")
	assert.Eq(t, gitBranch(repo), "feat/x")

	detached := t.TempDir()
	write(filepath.Join(detached, ".git", "HEAD"), "0123456789abcdef0123456789abcdef01234567\n")
	assert.Eq(t, gitBranch(detached), "0123456")

	// A linked worktree's .git is a file pointing at its git dir.
	wt, gitdir := t.TempDir(), t.TempDir()
	write(filepath.Join(gitdir, "HEAD"), "ref: refs/heads/wt\n")
	write(filepath.Join(wt, ".git"), "gitdir: "+gitdir+"\n")
	assert.Eq(t, gitBranch(wt), "wt")

	assert.Eq(t, gitBranch(t.TempDir()), "")

	// Relative gitdir (submodules), HEAD outside refs/heads, reftable's
	// placeholder HEAD, and a HEAD that is not a regular file.
	sub := t.TempDir()
	write(filepath.Join(sub, "mods", "a", "HEAD"), "ref: refs/heads/sub\n")
	write(filepath.Join(sub, ".git"), "gitdir: mods/a\r\n")
	assert.Eq(t, gitBranch(sub), "sub")
	odd := t.TempDir()
	write(filepath.Join(odd, ".git", "HEAD"), "ref: refs/remotes/origin/x\n")
	assert.Eq(t, gitBranch(odd), "")
	reftable := t.TempDir()
	write(filepath.Join(reftable, ".git", "HEAD"), "ref: refs/heads/.invalid\n")
	assert.Eq(t, gitBranch(reftable), "")
	notFile := t.TempDir()
	assert.NoErr(t, os.MkdirAll(filepath.Join(notFile, ".git", "HEAD"), 0o755))
	assert.Eq(t, gitBranch(notFile), "")
}

func TestStatusInfo_ProfileFirst(t *testing.T) {
	s := statusInfo{Profile: "ds", Model: "m", Level: core.ShellOnly, Root: "/x/jas"}
	assert.Eq(t, ansi.Strip(s.Render(0)), "jas · ds · m · shell · ↑0 ↓0")
	s.Profile = "a\x1b[31mb"
	assert.NotContains(t, s.Render(0), "\x1b[31m")
}

func TestStatusInfo_DefaultShown(t *testing.T) {
	s := statusInfo{Profile: "default", Model: "m", Level: core.ShellOnly, Root: "/x/jas"}
	assert.Contains(t, ansi.Strip(s.Render(0)), "default · m · shell")
}
