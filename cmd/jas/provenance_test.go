package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
	"github.com/jasonli0226/jas-agent/providers/fake"
)

func TestWithGitProvenance(t *testing.T) {
	dir := gitRepo(t)
	meta := map[string]any{}
	withGitProvenance(meta, dir)
	head, _ := meta["git_head"].(string)
	assert.Eq(t, len(head), 40)
	assert.Eq(t, meta["git_dirty"], any(false))

	assert.NoErr(t, os.WriteFile(filepath.Join(dir, "new.txt"), []byte("x"), 0o644))
	meta = map[string]any{}
	withGitProvenance(meta, dir)
	assert.Eq(t, meta["git_dirty"], any(true))
}

func TestWithGitProvenance_NotARepo(t *testing.T) {
	meta := map[string]any{}
	withGitProvenance(meta, t.TempDir())
	if _, ok := meta["git_head"]; ok {
		t.Fatalf("git_head outside a repo: %v", meta)
	}
	if _, ok := meta["git_dirty"]; ok {
		t.Fatalf("git_dirty outside a repo: %v", meta)
	}
}

func TestCLI_RunRecordsProvenance(t *testing.T) {
	r := resumeRig{proj: gitRepo(t), userHome: t.TempDir()}
	out, errOut, code, _ := r.run(t, []fake.Turn{{Text: "a"}}, nil, "q")
	assert.Eq(t, code, 0)
	first := jsonEvents(t, out)[0]
	if v, _ := first["jas_version"].(string); v == "" {
		t.Fatalf("no jas_version in %v", first)
	}
	head, _ := first["git_head"].(string)
	if len(head) != 40 || strings.Contains(errOut, "git") {
		t.Fatalf("git_head = %q, stderr %q", head, errOut)
	}
}

func TestWithGitProvenance_IgnoresFsmonitor(t *testing.T) {
	dir := gitRepo(t)
	marker := filepath.Join(t.TempDir(), "ran")
	gitIn(t, dir, "config", "core.fsmonitor", "touch "+marker+"; false")
	withGitProvenance(map[string]any{}, dir)
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("core.fsmonitor ran during git status")
	}
}
