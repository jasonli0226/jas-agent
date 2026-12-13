package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/internal/assert"
	"github.com/jasonli0226/jas-agent/internal/testutil"
	"github.com/jasonli0226/jas-agent/providers/fake"
	"github.com/jasonli0226/jas-agent/skills"
)

func TestMain_FarmAndAttachUnknown(t *testing.T) {
	for _, args := range [][]string{{"farm", "status"}, {"attach"}} {
		_, errOut, code := runJas(t, nil, args...)
		assert.Eq(t, code, core.ExitUsage)
		assert.Contains(t, errOut, `unknown command "`+args[0]+`"`)
	}
}

// A leftover .jas/farm.yaml is not read: it neither changes the trust bundle
// nor drops a project's recorded trust.
func TestTrust_FarmYAMLIgnored(t *testing.T) {
	root, home := t.TempDir(), t.TempDir()
	assert.NoErr(t, os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte("rules\n"), 0o644))
	never := func(string) bool { return false }
	before := currentTrustBundle(root, never)
	assert.NoErr(t, trustStore(home).Trust(root, before))
	assert.NoErr(t, os.MkdirAll(filepath.Join(root, ".jas"), 0o755))
	assert.NoErr(t, os.WriteFile(filepath.Join(root, ".jas", "farm.yaml"), []byte("check: make\n"), 0o644))
	assert.Eq(t, string(currentTrustBundle(root, never)), string(before))
	assert.Eq(t, loadCtx(t, root, home, false, false, "").trusted, true)
}

// The bundle layout of every remaining section is what older builds hashed,
// so trust recorded by them still holds.
func TestTrust_BundleStableWithoutFarm(t *testing.T) {
	b := trustBundle([]byte("rules\n"), []skills.Skill{{Location: "/r/.agents/skills/x/SKILL.md", Content: []byte("skill body")}},
		[]byte("check: go test ./...\n"), []projectFile{{name: ".jas/config.json", content: []byte(`{"approve":"never"}`)}})
	assert.Eq(t, core.ContentHash(b), "26e26057a0331914aa7277a1d63b82cdce89ef1bd8e51f8f1f48d1955f3274a3")
}

// A worktree directory git does not register stays out of the file tools, so
// the agent never reads or edits a stale copy of the code.
func TestCLI_FileToolsDenyStaleWorktrees(t *testing.T) {
	dir := t.TempDir()
	worktreesTestRepo(t, dir)
	wt := filepath.Join(dir, ".jas", "worktrees", "f1", "a")
	assert.NoErr(t, os.MkdirAll(wt, 0o700))
	assert.NoErr(t, os.WriteFile(filepath.Join(wt, "x.go"), []byte("package a"), 0o600))
	url, _ := testutil.FakeOpenAI(t, []fake.Turn{
		{Calls: []fake.Call{{Name: "read", Args: `{"path":".jas/worktrees/f1/a/x.go"}`}}},
		{Text: "done"},
	})
	env := []string{"JAS_MODEL=m", "JAS_BASE_URL=" + url, "JAS_API_KEY=test-key-0123456789", "GIT_CEILING_DIRECTORIES=" + filepath.Dir(dir)}
	out, _, code := runJasIn(t, dir, env, "run", "--json", "task")
	assert.Eq(t, code, 0)
	var result string
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(l, `"type":"tool_result"`) {
			result = l
		}
	}
	assert.Contains(t, result, "denied")
}

// A live worktree under .jas/worktrees/ is readable: the deny applies only to
// stale directories. A secret inside it is still denied by the floor.
func TestCLI_FileToolsAllowLiveWorktrees(t *testing.T) {
	dir := t.TempDir()
	worktreesTestRepo(t, dir)
	runGit(t, dir, "worktree", "add", "--no-track", filepath.Join(".jas", "worktrees", "wt"), "-b", "wtbranch")
	live := filepath.Join(dir, ".jas", "worktrees", "wt")
	assert.NoErr(t, os.WriteFile(filepath.Join(live, "a.go"), []byte("package wt"), 0o600))
	assert.NoErr(t, os.WriteFile(filepath.Join(live, ".env"), []byte("K=V"), 0o600))
	url, _ := testutil.FakeOpenAI(t, []fake.Turn{
		{Calls: []fake.Call{
			{Name: "read", Args: `{"path":".jas/worktrees/wt/a.go"}`},
			{Name: "read", Args: `{"path":".jas/worktrees/wt/.env"}`},
		}},
		{Text: "done"},
	})
	env := []string{"JAS_MODEL=m", "JAS_BASE_URL=" + url, "JAS_API_KEY=test", "GIT_CEILING_DIRECTORIES=" + filepath.Dir(dir)}
	out, _, code := runJasIn(t, dir, env, "run", "--json", "task")
	assert.Eq(t, code, 0)
	var denied, allowed bool
	for _, l := range strings.Split(out, "\n") {
		if !strings.Contains(l, `"type":"tool_result"`) {
			continue
		}
		if strings.Contains(l, "denied") {
			denied = true
		}
		if strings.Contains(l, "package wt") {
			allowed = true
		}
	}
	assert.Eq(t, allowed, true)
	assert.Eq(t, denied, true)
}

// A stale worktree stays out of the shell filter too: the manual documents
// "hidden from the file tools and the shell filter", and the filter denies
// the directory itself as well as everything under it.
func TestCLI_ShellDeniesStaleWorktrees(t *testing.T) {
	dir := t.TempDir()
	worktreesTestRepo(t, dir)
	wt := filepath.Join(dir, ".jas", "worktrees", "f1")
	assert.NoErr(t, os.MkdirAll(filepath.Join(wt, "a"), 0o700))
	url, _ := testutil.FakeOpenAI(t, []fake.Turn{
		{Calls: []fake.Call{{Name: "shell", Args: `{"command":"cat .jas/worktrees/f1/a/x.go"}`}}},
		{Text: "done"},
	})
	env := []string{"JAS_MODEL=m", "JAS_BASE_URL=" + url, "JAS_API_KEY=test", "GIT_CEILING_DIRECTORIES=" + filepath.Dir(dir)}
	out, _, code := runJasIn(t, dir, env, "run", "--json", "task")
	assert.Eq(t, code, 0)
	var result string
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(l, `"type":"tool_result"`) {
			result = l
		}
	}
	assert.Contains(t, result, "denied")
}

// The trust bundle does not change when a stale worktree appears: the stale
// deny is session-scoped, not part of the hashed bundle.
func TestTrust_StaleWorktreesOutOfBundle(t *testing.T) {
	root := t.TempDir()
	assert.NoErr(t, os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte("rules\n"), 0o644))
	never := func(string) bool { return false }
	before := currentTrustBundle(root, never)
	assert.NoErr(t, os.MkdirAll(filepath.Join(root, ".jas", "worktrees", "f1"), 0o755))
	assert.Eq(t, string(currentTrustBundle(root, never)), string(before))
}

// worktreesTestRepo makes root a git repo with one commit, so a worktree can
// be added in tests.
func worktreesTestRepo(t *testing.T, dir string) {
	t.Helper()
	runGit(t, dir, "init", "-q")
	runGit(t, dir, "commit", "--allow-empty", "-m", "base")
}

func runGit(t *testing.T, dir string, args ...string) {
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

// Records an older jas wrote for farm workers still list.
func TestSessions_ListsOldFarmWorkerRecord(t *testing.T) {
	dir := t.TempDir()
	recs := filepath.Join(dir, ".jas", "sessions")
	assert.NoErr(t, os.MkdirAll(recs, 0o700))
	old := `{"v":1,"session_id":"fw1","pid":1,"host":"x","state":"ended","mode":"farm-worker",` +
		`"farm":{"id":"f1","part":"a"},"heartbeat":"2099-01-01T00:00:00Z","started":"2099-01-01T00:00:00Z","touched":[]}`
	assert.NoErr(t, os.WriteFile(filepath.Join(recs, "fw1.json"), []byte(old), 0o600))
	env := []string{"GIT_CEILING_DIRECTORIES=" + filepath.Dir(dir)}
	out, errOut, code := runJasIn(t, dir, env, "sessions")
	assert.Eq(t, code, 0)
	assert.Eq(t, errOut, "")
	assert.Contains(t, out, "fw1")
}
