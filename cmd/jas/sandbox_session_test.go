package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/internal/assert"
	"github.com/jasonli0226/jas-agent/internal/testutil"
	"github.com/jasonli0226/jas-agent/providers/fake"
	"github.com/jasonli0226/jas-agent/sandbox"
	"github.com/jasonli0226/jas-agent/tasks"
	"github.com/jasonli0226/jas-agent/tui"
)

// fakeSandbox is a sandbox backend that confines nothing: it counts probes
// and wrapped commands, so a test sees which commands went through it.
type fakeSandbox struct {
	hides   sandbox.Coverage
	err     error
	mu      sync.Mutex
	probes  int
	wrapped []string
}

func (*fakeSandbox) Name() string              { return "fake" }
func (b *fakeSandbox) Hides() sandbox.Coverage { return b.hides }
func (*fakeSandbox) Surfaces() []string        { return nil }
func (*fakeSandbox) ContainsIPC() bool         { return true }
func (*fakeSandbox) Limits() []string          { return nil }
func (b *fakeSandbox) Available() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.probes++
	return b.err
}

func (b *fakeSandbox) Wrap(cmd *exec.Cmd, _ sandbox.Spec) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.wrapped = append(b.wrapped, strings.Join(cmd.Args, " "))
	return nil
}

func (b *fakeSandbox) counts() (probes, wrapped int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.probes, len(b.wrapped)
}

// useBackends makes every session in the test resolve against bs.
func useBackends(t *testing.T, bs ...sandbox.Backend) {
	t.Helper()
	old := backendsFor
	backendsFor = func(sandbox.Spec) []sandbox.Backend { return bs }
	t.Cleanup(func() { backendsFor = old })
}

// sandboxTempParent isolates the user cache dir and returns the folder the
// sessions' private temp folders are made in.
func sandboxTempParent(t *testing.T) string {
	t.Helper()
	user := t.TempDir()
	t.Setenv("HOME", user)
	t.Setenv("USERPROFILE", user)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(user, "cache"))
	t.Setenv("LocalAppData", filepath.Join(user, "AppData", "Local"))
	base, err := os.UserCacheDir()
	assert.NoErr(t, err)
	return filepath.Join(base, "jas", "sandbox-tmp")
}

// assertNoTempDirs fails when a private temp folder outlived its session.
func assertNoTempDirs(t *testing.T, parent string) {
	t.Helper()
	entries, err := os.ReadDir(parent)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if len(entries) > 0 {
		t.Fatalf("private temp folders left behind: %v", entries)
	}
}

// inProcessRun prepares an isolated jas home and working folder for a jas
// run called in this process, so backendsFor applies. It returns the jas
// home and the private temp parent.
func inProcessRun(t *testing.T, env ...string) (home, tmpParent string) {
	t.Helper()
	old, oldRed := isTerminal, reportRedactor
	isTerminal = func(int) bool { return false }
	t.Cleanup(func() { isTerminal, reportRedactor = old, oldRed })
	home = testutil.TempHome(t)
	tmpParent = sandboxTempParent(t)
	for _, k := range []string{"JAS_PROVIDER", "JAS_PROFILE", "JAS_SANDBOX", "JAS_SANDBOX_WRITABLE"} {
		t.Setenv(k, "")
	}
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		t.Setenv(k, v)
	}
	t.Chdir(t.TempDir())
	return home, tmpParent
}

// runInProcess runs jas run in this process and returns its stdout,
// stderr and exit code.
func runInProcess(t *testing.T, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "stdout")
	assert.NoErr(t, err)
	defer f.Close()
	oldOut := os.Stdout
	os.Stdout = f
	stderr = captureStderr(t, func() {
		defer func() { os.Stdout = oldOut }()
		code = report(runCmd(context.Background(), args))
	})
	b, err := os.ReadFile(f.Name())
	assert.NoErr(t, err)
	return string(b), stderr, code
}

func mustEvent(t *testing.T, evs []map[string]any, typ string) map[string]any {
	t.Helper()
	for _, ev := range evs {
		if ev["type"] == typ {
			return ev
		}
	}
	t.Fatalf("no %s event", typ)
	return nil
}

func TestRun_SandboxRequiredUnavailableExits2(t *testing.T) {
	home, tmpParent := inProcessRun(t, "JAS_MODEL=m", "JAS_API_KEY=sandbox-test-key-1", "JAS_BASE_URL=http://127.0.0.1:1/v1")
	useBackends(t)
	_, errOut, code := runInProcess(t, "--sandbox", "required", "task")
	assert.Eq(t, code, core.ExitUsage)
	assert.Contains(t, errOut, "jas: sandbox required unavailable: ")
	assert.Contains(t, errOut, "; run jas sandbox check")
	if _, err := os.Stat(filepath.Join(home, sessionsDir)); !os.IsNotExist(err) {
		t.Fatalf("a refused sandbox left a sessions dir (stat err %v)", err)
	}
	assertNoTempDirs(t, tmpParent)
}

func TestRun_SandboxStrictWeakerBackendExits2(t *testing.T) {
	_, tmpParent := inProcessRun(t, "JAS_MODEL=m", "JAS_API_KEY=sandbox-test-key-1", "JAS_BASE_URL=http://127.0.0.1:1/v1")
	useBackends(t, &fakeSandbox{hides: sandbox.CoverHome})
	_, errOut, code := runInProcess(t, "--sandbox", "strict", "task")
	assert.Eq(t, code, core.ExitUsage)
	assert.Contains(t, errOut, "sandbox strict unavailable: fake: hides home only; run jas sandbox check")
	assertNoTempDirs(t, tmpParent)
}

func TestRun_SandboxAutoFallbackWarnsAndRuns(t *testing.T) {
	url, _ := testutil.FakeOpenAI(t, []fake.Turn{{Text: "ok"}})
	_, tmpParent := inProcessRun(t, "JAS_MODEL=m", "JAS_API_KEY=sandbox-test-key-1", "JAS_BASE_URL="+url, "JAS_SANDBOX=auto")
	useBackends(t, &fakeSandbox{err: errFakeMissing})
	out, errOut, code := runInProcess(t, "--json", "task")
	assert.Eq(t, code, 0)
	assert.Contains(t, errOut, "jas: sandbox: no backend available (fake missing); commands run unsandboxed")
	rec := mustEvent(t, jsonEvents(t, out), core.EvSessionStarted)["sandbox"].(map[string]any)
	assert.Eq(t, rec["level"], any("auto"))
	assert.Eq(t, rec["backend"], any("none"))
	assert.Contains(t, rec["note"].(string), "fake missing")
	assertNoTempDirs(t, tmpParent)
}

var errFakeMissing = &fakeErr{"fake missing"}

type fakeErr struct{ s string }

func (e *fakeErr) Error() string { return e.s }

// An active backend wraps the model's shell commands, points their temp
// variables at the session's private folder, and the folder goes when the
// run ends.
func TestRun_SandboxActiveWrapsShellAndRemovesTemp(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the command expands $TMPDIR, which the windows shell does not")
	}
	url, _ := testutil.FakeOpenAI(t, []fake.Turn{
		{Calls: []fake.Call{{Name: "shell", Args: `{"command":"echo TMP=$TMPDIR"}`}}},
		{Text: "done"},
	})
	_, tmpParent := inProcessRun(t, "JAS_MODEL=m", "JAS_API_KEY=sandbox-test-key-1", "JAS_BASE_URL="+url, "JAS_APPROVE=never")
	fb := &fakeSandbox{hides: sandbox.CoverHomeProject}
	useBackends(t, fb)
	out, errOut, code := runInProcess(t, "--json", "--sandbox", "auto", "task")
	assert.Eq(t, code, 0)
	assert.NotContains(t, errOut, "sandbox")
	evs := jsonEvents(t, out)
	rec := mustEvent(t, evs, core.EvSessionStarted)["sandbox"].(map[string]any)
	assert.Eq(t, rec["backend"], any("fake"))
	assert.Eq(t, rec["note"], any(""))
	_, wrapped := fb.counts()
	assert.Eq(t, wrapped, 1)
	resolvedParent, err := filepath.EvalSymlinks(tmpParent)
	assert.NoErr(t, err)
	assert.Contains(t, mustEvent(t, evs, core.EvToolResult)["output"].(string), "TMP="+resolvedParent+string(filepath.Separator))
	assertNoTempDirs(t, tmpParent)
}

func TestRun_SessionStartedRecordsSandbox(t *testing.T) {
	url, _ := testutil.FakeOpenAI(t, []fake.Turn{{Text: "ok"}})
	out, errOut, code := runJas(t, []string{"JAS_MODEL=m", "JAS_BASE_URL=" + url, "JAS_API_KEY=sandbox-test-key-1"}, "run", "--json", "task")
	assert.Eq(t, code, 0)
	assert.NotContains(t, errOut, "sandbox")
	rec := mustEvent(t, jsonEvents(t, out), core.EvSessionStarted)["sandbox"].(map[string]any)
	assert.Eq(t, rec["level"], any("off"))
	assert.Eq(t, rec["backend"], any("none"))
	assert.Eq(t, len(rec["hides"].([]any)), 0)
	assert.Eq(t, len(rec["writable"].([]any)), 0)
}

// Setting the sandbox to off explicitly runs the shell exactly as the
// default does, with the inherited temp folder and no build cache moved.
func TestRun_SandboxOffShellMatchesDefault(t *testing.T) {
	shellOutput := func(extra ...string) string {
		url, _ := testutil.FakeOpenAI(t, []fake.Turn{
			{Calls: []fake.Call{{Name: "shell", Args: `{"command":"echo out-$TMPDIR-$GOCACHE"}`}}},
			{Text: "done"},
		})
		env := append([]string{"JAS_MODEL=m", "JAS_BASE_URL=" + url, "JAS_API_KEY=sandbox-test-key-1", "TMPDIR=/inherited"}, extra...)
		out, errOut, code := runJas(t, env, "run", "--json", "--approve=never", "task")
		assert.Eq(t, code, 0)
		assert.NotContains(t, errOut, "sandbox")
		return mustEvent(t, jsonEvents(t, out), core.EvToolResult)["output"].(string)
	}
	plain := shellOutput()
	if runtime.GOOS != "windows" { // the windows shell does not expand $TMPDIR
		assert.Contains(t, plain, "out-/inherited-")
	}
	assert.Eq(t, shellOutput("JAS_SANDBOX=off"), plain)
}

// chatSandboxEnv is a chat env whose sessions resolve the sandbox at level
// against backend b, with the user cache isolated.
func chatSandboxEnv(t *testing.T, level string, turns ...fake.Turn) (*env, string) {
	t.Helper()
	tmpParent := sandboxTempParent(t)
	e := testEnv(t)
	if len(turns) > 0 {
		url, _ := testutil.FakeOpenAI(t, turns)
		e.cfg.BaseURL = url
	}
	e.cfg.Sandbox = level
	return e, tmpParent
}

func TestChatSession_SandboxNoticeAndCleanup(t *testing.T) {
	e, tmpParent := chatSandboxEnv(t, "auto")
	useBackends(t, &fakeSandbox{hides: sandbox.CoverHomeProject})
	b := &chatBackend{e: e}
	live, err := b.NewSession("m", core.NewQuietUI(), core.AllowAll{})
	assert.NoErr(t, err)
	assert.Contains(t, strings.Join(live.Notices, "\n"), "sandbox: fake (home + project secrets hidden)")
	if e.policy.Sandbox == nil {
		t.Fatal("an active backend left the policy unsandboxed")
	}
	entries, err := os.ReadDir(tmpParent)
	assert.NoErr(t, err)
	assert.Eq(t, len(entries), 1)
	assert.NoErr(t, live.Close("ok", 0))
	assertNoTempDirs(t, tmpParent)
	rec := eventsOf(t, live.Path, core.EvSessionStarted)[0]["sandbox"].(map[string]any)
	assert.Eq(t, rec["backend"], any("fake"))
}

// /new on a machine that no longer meets required refuses the new session
// before its log opens and leaves the env's sandbox as it was.
func TestChatSession_NewRequiredUnavailableRefuses(t *testing.T) {
	e, tmpParent := chatSandboxEnv(t, "required")
	fb := &fakeSandbox{hides: sandbox.CoverHome}
	useBackends(t, fb)
	b := &chatBackend{e: e}
	live, err := b.NewSession("m", core.NewQuietUI(), core.AllowAll{})
	assert.NoErr(t, err)
	before := e.policy.Sandbox
	fb.err = errFakeMissing
	_, err = b.NewSession("m", core.NewQuietUI(), core.AllowAll{})
	if err == nil {
		t.Fatal("want the new session refused")
	}
	assert.Contains(t, err.Error(), "sandbox required unavailable: fake missing; run jas sandbox check")
	if e.policy.Sandbox != before {
		t.Fatal("a refused resolution changed the live sandbox")
	}
	dirs, err := os.ReadDir(filepath.Join(e.home, sessionsDir))
	assert.NoErr(t, err)
	assert.Eq(t, len(dirs), 1)
	assert.NoErr(t, live.Close("ok", 0))
	assertNoTempDirs(t, tmpParent)
}

// The chat's first session uses the resolution made at start; it does not
// probe again.
func TestChatSession_FirstSessionUsesStartResolution(t *testing.T) {
	e, tmpParent := chatSandboxEnv(t, "auto")
	fb := &fakeSandbox{hides: sandbox.CoverHomeProject}
	useBackends(t, fb)
	assert.NoErr(t, e.resolveSandbox())
	b := &chatBackend{e: e, sandboxFresh: true}
	live, err := b.NewSession("m", core.NewQuietUI(), core.AllowAll{})
	assert.NoErr(t, err)
	probes, _ := fb.counts()
	assert.Eq(t, probes, 1)
	assert.Contains(t, strings.Join(live.Notices, "\n"), "sandbox: fake")
	assert.NoErr(t, live.Close("ok", 0))
	assertNoTempDirs(t, tmpParent)
}

// A researcher's shell runs under the chat session's sandbox: it inherits
// the env's policy.
func TestResearch_ShellInheritsSandbox(t *testing.T) {
	e, tmpParent := chatSandboxEnv(t, "auto",
		fake.Turn{Calls: []fake.Call{{Name: "shell", Args: `{"command":"echo researched"}`}}},
		fake.Turn{Text: "research done"},
	)
	fb := &fakeSandbox{hides: sandbox.CoverHomeProject}
	useBackends(t, fb)
	b := &chatBackend{e: e}
	gate := tui.NewGate(core.Never, false, nil, func(tea.Msg) {})
	live, err := b.NewSession("m", core.NewQuietUI(), gate)
	assert.NoErr(t, err)
	task, err := live.Tasks.StartBackground(tasks.SubagentRequest{Prompt: "look around", Background: true, By: "owner"})
	assert.NoErr(t, err)
	waitTask(t, live.Tasks, task.ID)
	assert.NoErr(t, live.Close("ok", 0))
	_, wrapped := fb.counts()
	assert.Eq(t, wrapped, 1)
	assertNoTempDirs(t, tmpParent)
}

// With this machine's real backends, auto either confines the shell or
// says why not; either way the command runs. The weakest backend alone is
// Landlock on Linux, which re-executes the test binary as its helper
// (TestMain).
func TestRun_SandboxAutoRealBackends(t *testing.T) {
	for _, tc := range []struct {
		name string
		pick func([]sandbox.Backend) []sandbox.Backend
	}{
		{"all", func(bs []sandbox.Backend) []sandbox.Backend { return bs }},
		{"weakest", func(bs []sandbox.Backend) []sandbox.Backend { return bs[max(len(bs)-1, 0):] }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			url, _ := testutil.FakeOpenAI(t, []fake.Turn{
				{Calls: []fake.Call{{Name: "shell", Args: `{"command":"echo sandboxed-ok"}`}}},
				{Text: "done"},
			})
			_, tmpParent := inProcessRun(t, "JAS_MODEL=m", "JAS_API_KEY=sandbox-test-key-1", "JAS_BASE_URL="+url, "JAS_APPROVE=never")
			old := backendsFor
			backendsFor = func(spec sandbox.Spec) []sandbox.Backend { return tc.pick(sandbox.Backends(spec)) }
			t.Cleanup(func() { backendsFor = old })
			out, errOut, code := runInProcess(t, "--json", "--sandbox", "auto", "task")
			assert.Eq(t, code, 0)
			evs := jsonEvents(t, out)
			rec := mustEvent(t, evs, core.EvSessionStarted)["sandbox"].(map[string]any)
			if rec["backend"] == "none" {
				assert.Contains(t, errOut, "commands run unsandboxed")
			}
			assert.Contains(t, mustEvent(t, evs, core.EvToolResult)["output"].(string), "sandboxed-ok")
			assertNoTempDirs(t, tmpParent)
		})
	}
}

// A /new whose sandbox resolves but whose log then fails to open puts the
// env's sandbox back: the surviving session's researchers keep its
// resolution, and the new temp folder is gone.
func TestChatSession_NewOpenFailureRestoresSandbox(t *testing.T) {
	e, tmpParent := chatSandboxEnv(t, "auto")
	useBackends(t, &fakeSandbox{hides: sandbox.CoverHomeProject})
	b := &chatBackend{e: e}
	live, err := b.NewSession("m", core.NewQuietUI(), core.AllowAll{})
	assert.NoErr(t, err)
	before, beforeTemp, beforeRec := e.policy.Sandbox, e.sandboxTemp, e.sandbox

	home := t.TempDir()
	assert.NoErr(t, os.WriteFile(filepath.Join(home, sessionsDir), nil, 0o600)) // the log cannot open
	oldHome := e.home
	e.home = home
	_, err = b.NewSession("m", core.NewQuietUI(), core.AllowAll{})
	if err == nil {
		t.Fatal("want the new session's log open to fail")
	}
	e.home = oldHome
	if e.policy.Sandbox != before || e.sandboxTemp != beforeTemp || e.sandbox != beforeRec {
		t.Fatal("a failed open left env on a sandbox no session owns")
	}
	entries, err := os.ReadDir(tmpParent)
	assert.NoErr(t, err)
	assert.Eq(t, len(entries), 1)
	assert.Eq(t, filepath.Join(tmpParent, entries[0].Name()), beforeTemp)
	assert.NoErr(t, live.Close("ok", 0))
	assertNoTempDirs(t, tmpParent)
}

// auto falls back with the same notice when the private temp folder cannot
// be made; required refuses.
func TestResolveSandbox_TempDirFailure(t *testing.T) {
	e, _ := chatSandboxEnv(t, "auto")
	fb := &fakeSandbox{hides: sandbox.CoverHomeProject}
	useBackends(t, fb)
	blocker := filepath.Join(t.TempDir(), "file")
	assert.NoErr(t, os.WriteFile(blocker, nil, 0o600))
	t.Setenv("XDG_CACHE_HOME", blocker)
	t.Setenv("HOME", blocker)         // macOS caches live under the home
	t.Setenv("LocalAppData", blocker) // windows
	assert.NoErr(t, e.resolveSandbox())
	assert.Contains(t, e.sandboxNotice, "sandbox: no backend available (private temp folder: ")
	assert.Contains(t, e.sandboxNotice, "); commands run unsandboxed")
	if e.policy.Sandbox != nil {
		t.Fatal("a fallback left the policy sandboxed")
	}
	e.cfg.Sandbox = "required"
	err := e.resolveSandbox()
	if err == nil || !strings.Contains(err.Error(), "sandbox required unavailable: private temp folder: ") {
		t.Fatalf("want the usage error, got %v", err)
	}
	probes, _ := fb.counts()
	assert.Eq(t, probes, 0)
}

// With no backend on this OS (Windows) nothing builds a spec: a root or
// grant BuildSpec would refuse cannot block auto, and no temp folder is
// made for a session nothing confines.
func TestResolveSandbox_NoBackendSkipsSpec(t *testing.T) {
	e, tmpParent := chatSandboxEnv(t, "auto")
	useBackends(t)
	e.cfg.SandboxWritable = []string{"/"} // contains the shared temp folder: BuildSpec refuses it
	assert.NoErr(t, e.resolveSandbox())
	assert.Contains(t, e.sandboxNotice, "sandbox: no backend available (no sandbox backend for "+runtime.GOOS+")")
	if e.policy.Sandbox != nil || e.sandboxTemp != "" {
		t.Fatal("a session without a backend got a confining sandbox or a temp folder")
	}
	if _, err := os.Stat(tmpParent); !os.IsNotExist(err) {
		t.Fatalf("a session without a backend made the temp parent (stat err %v)", err)
	}
	for _, level := range []string{"required", "strict"} {
		e.cfg.Sandbox = level
		err := e.resolveSandbox()
		if err == nil || !strings.Contains(err.Error(), "sandbox "+level+" unavailable: no sandbox backend for ") {
			t.Fatalf("%s: want the no-backend usage error, got %v", level, err)
		}
	}
}
