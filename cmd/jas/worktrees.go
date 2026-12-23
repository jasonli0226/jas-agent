package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jasonli0226/jas-agent/internal/gitx"
)

// worktreesDenyAll is the fail-closed pattern: when staleness cannot be
// determined, the whole folder stays denied as before #412.
const worktreesDenyAll = ".jas/worktrees/**"

// staleWorktreeDenies denies the directories under .jas/worktrees/ that git
// does not register: one absolute pattern per stale directory. Computed once
// per session, never per tool call. A git failure denies the whole folder; a
// missing or empty folder denies nothing.
func staleWorktreeDenies(ctx context.Context, root string) []string {
	folder := filepath.Join(root, ".jas", "worktrees")
	if _, err := os.Stat(folder); err != nil {
		return []string{}
	}
	live, err := registeredWorktrees(ctx, root)
	if err != nil {
		return []string{worktreesDenyAll}
	}
	entries, err := os.ReadDir(folder)
	if err != nil {
		return []string{worktreesDenyAll}
	}
	var denies []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		dir := filepath.Join(folder, e.Name())
		resolved, err := filepath.EvalSymlinks(dir)
		if err != nil {
			resolved = dir
		}
		if live[resolved] {
			continue
		}
		denies = append(denies, filepath.ToSlash(resolved), filepath.ToSlash(resolved)+"/**")
	}
	return denies
}

// registeredWorktrees maps each registered worktree's resolved path in
// `git worktree list --porcelain` output. Registration covers the path and
// everything under it.
func registeredWorktrees(ctx context.Context, root string) (map[string]bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := gitx.ReadOnly(ctx, root, "worktree", "list", "--porcelain").Output()
	if err != nil {
		return nil, err
	}
	live := map[string]bool{}
	for _, line := range strings.Split(string(bytes.TrimSpace(out)), "\n") {
		if rest, ok := strings.CutPrefix(line, "worktree "); ok {
			resolved, err := filepath.EvalSymlinks(rest)
			if err != nil {
				resolved = rest
			}
			live[filepath.Clean(resolved)] = true
		}
	}
	return live, nil
}
