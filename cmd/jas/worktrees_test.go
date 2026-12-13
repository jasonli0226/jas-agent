package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
)

func eqStrings(t *testing.T, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

// staleWorktreeDenies denies every directory under .jas/worktrees/ that git
// does not register, as absolute resolved patterns; a git failure denies the
// whole folder.
func TestStaleWorktreeDenies(t *testing.T) {
	t.Run("no folder", func(t *testing.T) {
		root := gitTemp(t)
		eqStrings(t, staleWorktreeDenies(context.Background(), root), nil)
	})
	t.Run("stale only", func(t *testing.T) {
		root := gitTemp(t)
		mkdir(t, filepath.Join(root, ".jas", "worktrees", "f1", "a"))
		got := staleWorktreeDenies(context.Background(), root)
		assert.Eq(t, len(got), 2)
		assert.Contains(t, got[0], filepath.Join(".jas", "worktrees", "f1"))
		assert.Contains(t, got[1], filepath.Join(".jas", "worktrees", "f1"))
	})
	t.Run("live not denied", func(t *testing.T) {
		root := gitTemp(t)
		run(t, root, "worktree", "add", "--no-track", filepath.Join(".jas", "worktrees", "wt"), "-b", "wt1")
		eqStrings(t, staleWorktreeDenies(context.Background(), root), nil)
	})
	t.Run("mixed", func(t *testing.T) {
		root := gitTemp(t)
		run(t, root, "worktree", "add", "--no-track", filepath.Join(".jas", "worktrees", "wt"), "-b", "wt2")
		mkdir(t, filepath.Join(root, ".jas", "worktrees", "f1"))
		got := staleWorktreeDenies(context.Background(), root)
		assert.Eq(t, len(got), 2)
		assert.Contains(t, got[0], filepath.Join(".jas", "worktrees", "f1"))
	})
	t.Run("git failure denies all", func(t *testing.T) {
		root := t.TempDir()
		mkdir(t, filepath.Join(root, ".jas", "worktrees", "f1"))
		got := staleWorktreeDenies(context.Background(), root)
		eqStrings(t, got, []string{".jas/worktrees/**"})
	})
	t.Run("symlinked root", func(t *testing.T) {
		base := t.TempDir()
		root := filepath.Join(base, "real")
		assert.NoErr(t, os.MkdirAll(root, 0o755))
		run(t, root, "init", "-q")
		link := filepath.Join(base, "link")
		assert.NoErr(t, os.Symlink(root, link))
		mkdir(t, filepath.Join(root, ".jas", "worktrees", "f1"))
		got := staleWorktreeDenies(context.Background(), link)
		assert.Eq(t, len(got), 2)
		resolved, err := filepath.EvalSymlinks(filepath.Join(root, ".jas", "worktrees", "f1"))
		assert.NoErr(t, err)
		eqStrings(t, got, []string{filepath.ToSlash(resolved), filepath.ToSlash(resolved) + "/**"})
	})
}

func gitTemp(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	run(t, root, "init", "-q")
	run(t, root, "commit", "--allow-empty", "-m", "base")
	return root
}

func mkdir(t *testing.T, path string) {
	t.Helper()
	assert.NoErr(t, os.MkdirAll(path, 0o755))
}

func run(t *testing.T, dir string, args ...string) {
	t.Helper()
	// CI runners have no git identity; tests must not touch the ambient one.
	env := append(os.Environ(),
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
}
