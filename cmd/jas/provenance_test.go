package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
	"github.com/jasonli0226/jas-agent/providers/fake"
)

func TestWithGitProvenance(t *testing.T) {
	dir := gitRepo(t)
	meta := map[string]any{}
	withGitProvenance(meta, dir)
	assertCommitID(t, meta["git_head"])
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
	assertCommitID(t, first["git_head"])
	if strings.Contains(errOut, "git") {
		t.Fatalf("stderr %q", errOut)
	}
}

// commitID is a full SHA-1 or SHA-256 object id.
var commitID = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

func assertCommitID(t *testing.T, v any) {
	t.Helper()
	if s, _ := v.(string); !commitID.MatchString(s) {
		t.Fatalf("git_head = %v, want a commit id", v)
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
