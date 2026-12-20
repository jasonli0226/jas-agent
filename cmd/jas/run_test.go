package main

import (
	"bytes"
	"debug/buildinfo"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/internal/assert"
	"github.com/jasonli0226/jas-agent/internal/testutil"
	"github.com/jasonli0226/jas-agent/providers"
	"github.com/jasonli0226/jas-agent/providers/fake"
)

// runJas runs the shared test binary with a clean JAS_* environment.
func runJas(t *testing.T, env []string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	return runJasIn(t, t.TempDir(), env, args...)
}

// runJasIn is runJas with an explicit working directory.
func runJasIn(t *testing.T, dir string, env []string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	cmd := exec.Command(testutil.JasBinary(t), args...)
	cmd.Dir = dir
	home := t.TempDir() // isolated from the real user skills on every OS
	cmd.Env = append([]string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "USERPROFILE=" + home,
		// AppData and LocalAppData so os.UserConfigDir and os.UserCacheDir
		// (Windows) resolve inside the temp home; a stray name on the other
		// platforms is harmless.
		"AppData=" + filepath.Join(home, "AppData"), "LocalAppData=" + filepath.Join(home, "AppData", "Local"),
		"JAS_HOME=" + testutil.TempHome(t)}, env...)
	var so, se bytes.Buffer
	cmd.Stdout, cmd.Stderr = &so, &se
	err := cmd.Run()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatalf("run: %v", err)
	}
	return so.String(), se.String(), code
}

func TestCLI_RunJSONSessionID(t *testing.T) {
	url, _ := testutil.FakeOpenAI(t, []fake.Turn{{Text: "hi"}})
	home := testutil.TempHome(t)
	out, errOut, code := runJas(t, []string{"JAS_MODEL=m", "JAS_BASE_URL=" + url, "JAS_API_KEY=test", "JAS_HOME=" + home}, "run", "--json", "say hi")
	assert.Eq(t, code, 0)
	first, _, _ := strings.Cut(out, "\n")
	var ev map[string]any
	assert.NoErr(t, json.Unmarshal([]byte(first), &ev))
	assert.Eq(t, ev["type"].(string), core.EvSessionStarted)
	id, _ := ev["session_id"].(string)
	if !regexp.MustCompile(`^\d{8}T\d{6}-[0-9a-f]{6}$`).MatchString(id) {
		t.Fatalf("session_id = %q; stderr: %s", id, errOut)
	}
	_, err := os.Stat(filepath.Join(home, sessionsDir, id, eventsFile))
	assert.NoErr(t, err)
}

func TestCLI_RunJSONEmitsEvents(t *testing.T) {
	url, _ := testutil.FakeOpenAI(t, []fake.Turn{{Text: "hi there", Usage: providers.Usage{PromptTokens: 3, CompletionTokens: 2}}})
	out, errOut, code := runJas(t, []string{"JAS_MODEL=m", "JAS_BASE_URL=" + url, "JAS_API_KEY=test"}, "run", "--json", "say hi")
	assert.Eq(t, code, 0)
	lines := strings.Split(strings.TrimSpace(out), "\n")
	var last map[string]any
	for _, l := range lines {
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("stdout line is not JSON: %q (stderr %q)", l, errOut)
		}
		last = m
	}
	assert.Eq(t, last["type"].(string), "session_ended")
	assert.Eq(t, last["exit_code"].(float64), 0.0)
}

func TestCLI_PlainRunStreamsText(t *testing.T) {
	url, _ := testutil.FakeOpenAI(t, []fake.Turn{{Text: "plain answer"}})
	out, _, code := runJas(t, []string{"JAS_MODEL=m", "JAS_BASE_URL=" + url, "JAS_API_KEY=test"}, "run", "q")
	assert.Eq(t, code, 0)
	assert.Contains(t, out, "plain answer")
}

func TestCLI_PlainRunRedactsStreamedText(t *testing.T) {
	const key = "zq9plainrunkeyvalue42"
	const token = "ghp_abcdefghijklmnopqrstuvwxyz0123456789"
	url, _ := testutil.FakeOpenAI(t, []fake.Turn{{Text: "key " + key + " token " + token}})
	out, _, code := runJas(t, []string{"JAS_MODEL=m", "JAS_BASE_URL=" + url, "JAS_API_KEY=" + key}, "run", "q")
	assert.Eq(t, code, 0)
	assert.NotContains(t, out, key)
	assert.NotContains(t, out, token)
	assert.Contains(t, out, "[REDACTED")
}

func TestCLI_MissingModelIsUsageError(t *testing.T) {
	_, errOut, code := runJas(t, []string{"JAS_BASE_URL=http://127.0.0.1:1", "JAS_API_KEY=k"}, "run", "task")
	assert.Eq(t, code, 2)
	assert.Contains(t, errOut, "JAS_MODEL")
}

func TestCLI_MaxTurnsFromEnv(t *testing.T) {
	call := fake.Turn{Calls: []fake.Call{{Name: "ls", Args: `{}`}}}
	url, _ := testutil.FakeOpenAI(t, []fake.Turn{call, call})
	_, _, code := runJas(t, []string{"JAS_MODEL=m", "JAS_BASE_URL=" + url, "JAS_API_KEY=k", "JAS_MAX_TURNS=1"}, "run", "task")
	assert.Eq(t, code, 4)
}

func TestCLI_SigintExits130(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("os.Process.Signal cannot send SIGINT on windows")
	}
	url, _ := testutil.FakeOpenAI(t, []fake.Turn{{Text: "partial", Block: true}})
	cmd := exec.Command(testutil.JasBinary(t), "run", "--json", "task")
	cmd.Dir = t.TempDir()
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "JAS_HOME=" + testutil.TempHome(t), "JAS_MODEL=m", "JAS_BASE_URL=" + url, "JAS_API_KEY=k"}
	stdout, err := cmd.StdoutPipe()
	assert.NoErr(t, err)
	assert.NoErr(t, cmd.Start())
	// Wait until the run is under way (session_started is on stdout), then interrupt.
	buf := make([]byte, 1)
	if _, err := stdout.Read(buf); err != nil {
		t.Fatalf("read stdout: %v", err)
	}
	assert.NoErr(t, cmd.Process.Signal(syscall.SIGINT))
	_, _ = io.Copy(io.Discard, stdout)
	var ee *exec.ExitError
	if !errors.As(cmd.Wait(), &ee) || ee.ExitCode() != 130 {
		t.Fatalf("want exit 130, got %v", ee)
	}
}

func TestCLI_Version(t *testing.T) {
	out, _, code := runJas(t, nil, "--version")
	assert.Eq(t, code, 0)
	// The test binary is built without -ldflags, so the version is the one Go
	// stamps from the checkout (or "dev" outside one).
	info, err := buildinfo.ReadFile(testutil.JasBinary(t))
	if err != nil {
		t.Fatal(err)
	}
	assert.Eq(t, strings.TrimSpace(out), "jas "+buildVersion("dev", info))
}

func TestCLI_ApproveNoTTYExits5(t *testing.T) {
	url, _ := testutil.FakeOpenAI(t, []fake.Turn{{Calls: []fake.Call{{Name: "shell", Args: `{"command":"echo hi"}`}}}})
	out, errOut, code := runJas(t, []string{"JAS_MODEL=m", "JAS_BASE_URL=" + url, "JAS_API_KEY=k"}, "run", "--json", "--approve=shell", "task")
	assert.Eq(t, code, 5)
	var sawUnavailable, startedApprove bool
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("bad line %q (stderr %q)", l, errOut)
		}
		if m["type"] == "approval" && m["decision"] == "unavailable" {
			sawUnavailable = true
		}
		if m["type"] == "session_started" && m["approve"] == "shell" {
			startedApprove = true
		}
	}
	if !sawUnavailable || !startedApprove {
		t.Fatalf("unavailable=%v approve-in-session_started=%v\n%s", sawUnavailable, startedApprove, out)
	}
}

func TestCLI_ApproveInvalidIsUsageError(t *testing.T) {
	_, errOut, code := runJas(t, []string{"JAS_MODEL=m", "JAS_BASE_URL=http://127.0.0.1:1", "JAS_API_KEY=k", "JAS_APPROVE=bogus"}, "run", "task")
	assert.Eq(t, code, 2)
	assert.Contains(t, errOut, "never|shell|mutating")
}

// A prompt over the compaction threshold would compact in the chat; jas run
// has compaction off, so the run goes on with no compaction event.
func TestRunCmd_NoCompaction(t *testing.T) {
	url, bodies := testutil.FakeOpenAI(t, []fake.Turn{
		{Calls: []fake.Call{{Name: "ls", Args: `{}`}}, Usage: providers.Usage{PromptTokens: 120000}},
		{Text: "done"},
	})
	out, errOut, code := runJas(t, []string{"JAS_MODEL=m", "JAS_BASE_URL=" + url, "JAS_API_KEY=k", "JAS_COMPACT_KEEP_TOKENS=1"}, "run", "--json", "task")
	assert.Eq(t, code, 0)
	assert.Contains(t, out, `"type":"session_ended"`)
	assert.NotContains(t, out, `"type":"compaction"`)
	assert.Eq(t, len(bodies()), 2)
	assert.NotContains(t, errOut, "compact")
}

func TestCLI_RunNameTitlesSession(t *testing.T) {
	url, _ := testutil.FakeOpenAI(t, []fake.Turn{{Text: "ok"}})
	out, errOut, code := runJas(t, []string{"JAS_MODEL=m", "JAS_BASE_URL=" + url, "JAS_API_KEY=k"}, "run", "--json", "--name", " nightly  lint ", "task")
	assert.Eq(t, code, 0)
	first, _, _ := strings.Cut(out, "\n")
	var m map[string]any
	if err := json.Unmarshal([]byte(first), &m); err != nil {
		t.Fatalf("bad line %q (stderr %q)", first, errOut)
	}
	assert.Eq(t, m["type"], any("session_started"))
	assert.Eq(t, m["title"], any("nightly lint"))
}

func TestCLI_RunPipedOutputHasNoDiff(t *testing.T) {
	dir := t.TempDir()
	url, _ := testutil.FakeOpenAI(t, []fake.Turn{
		{Calls: []fake.Call{{Name: "write", Args: `{"path":"new.txt","content":"one\ntwo\n"}`}}},
		{Text: "done"},
	})
	out, errOut, code := runJasIn(t, dir, []string{"JAS_MODEL=m", "JAS_BASE_URL=" + url, "JAS_API_KEY=test"}, "run", "--approve=never", "write a file")
	assert.Eq(t, code, 0)
	if strings.Contains(out, " + ") {
		t.Fatalf("piped stdout has a diff row: %q (stderr %q)", out, errOut)
	}
}

func TestRunCmd_MaxTokensFlag(t *testing.T) {
	ra, err := parseRun([]string{"--max-tokens", "5000", "task"})
	assert.NoErr(t, err)
	assert.Eq(t, ra.maxTokens, 5000)
	for _, bad := range []string{"-1", "0", "lots"} {
		if _, err := parseRun([]string{"--max-tokens", bad, "task"}); err == nil {
			t.Errorf("--max-tokens %s: want usage error", bad)
		}
	}
}

func TestRunCmd_TimeoutFlag(t *testing.T) {
	ra, err := parseRun([]string{"--timeout", "30m", "task"})
	assert.NoErr(t, err)
	assert.Eq(t, ra.timeout, 30*time.Minute)
	for _, bad := range []string{"0", "-1s", "soon"} {
		if _, err := parseRun([]string{"--timeout", bad, "task"}); err == nil {
			t.Errorf("--timeout %s: want usage error", bad)
		}
	}
}

// With --compact the same over-threshold run compacts before its next request.
func TestRunCmd_CompactFlagCompacts(t *testing.T) {
	url, bodies := testutil.FakeOpenAI(t, []fake.Turn{
		{Calls: []fake.Call{{Name: "ls", Args: `{}`}}, Usage: providers.Usage{PromptTokens: 120000}},
		{Text: "## Goal\nsummary"},
		{Text: "done"},
	})
	out, errOut, code := runJas(t, []string{"JAS_MODEL=m", "JAS_BASE_URL=" + url, "JAS_API_KEY=k", "JAS_COMPACT_KEEP_TOKENS=1"}, "run", "--json", "--compact", "task")
	assert.Eq(t, code, 0)
	assert.Contains(t, out, `"type":"compaction"`)
	assert.Eq(t, len(bodies()), 3)
	_ = errOut
}

// TestRun_WrapUpAnswersAtTurnCap: with --wrap-up and --max-turns 2, the
// second request asks for the answer and the run exits 0 with it (#195).
// That request sends the same tools and no tool_choice, so the provider
// renders the same prompt prefix and the cache still hits (#335).
func TestRun_WrapUpAnswersAtTurnCap(t *testing.T) {
	userHome := t.TempDir()
	url, bodies := testutil.FakeOpenAI(t, []fake.Turn{
		{Calls: []fake.Call{{Name: "ls", Args: `{"path":"."}`}}},
		{Text: "WRAPPED-ANSWER"},
	})
	out, _, code := runJas(t, jasEnv(userHome, url), "run", "--wrap-up", "--max-turns", "2", "q")
	assert.Eq(t, code, 0)
	assert.Contains(t, out, "WRAPPED-ANSWER")
	got := bodies()
	assert.Eq(t, len(got), 2)
	for _, b := range got {
		assert.NotContains(t, string(b), `"tool_choice"`)
	}
	var first, wrap struct {
		Tools json.RawMessage `json:"tools"`
	}
	assert.NoErr(t, json.Unmarshal(got[0], &first))
	assert.NoErr(t, json.Unmarshal(got[1], &wrap))
	assert.Eq(t, string(wrap.Tools), string(first.Tools))
	assert.Contains(t, string(got[1]), "turn limit")
}

// requestTools is the tool names a recorded chat-completions request sent.
func requestTools(t *testing.T, body []byte) []string {
	t.Helper()
	var req struct {
		Tools []struct {
			Function struct{ Name string } `json:"function"`
		} `json:"tools"`
	}
	assert.NoErr(t, json.Unmarshal(body, &req))
	var names []string
	for _, tl := range req.Tools {
		names = append(names, tl.Function.Name)
	}
	return names
}

// TestRun_ReadOnlyTools: --read-only sends only read, ls and grep, even with
// a trusted scenario naming project tools, records read_only on
// session_started and tells the model (#433).
func TestRun_ReadOnlyTools(t *testing.T) {
	proj := t.TempDir()
	writeScenario(t, proj, "tools:\n  build:\n    run: go build\n")
	url, bodies := testutil.FakeOpenAI(t, []fake.Turn{{Text: "a"}})
	out, errOut, code := runJasIn(t, proj, runEnv(t, url), "run", "--json", "--trust-project", "--read-only", "q")
	assert.Eq(t, code, 0)
	assert.Eq(t, strings.Join(requestTools(t, bodies()[0]), ","), "grep,ls,read")
	assert.Contains(t, systemPrompt(t, bodies()[0]), "This run is read-only")
	assert.Eq(t, jsonEvents(t, out)[0]["read_only"], true)
	assert.Contains(t, errOut, "not registered")
}

// Web tools stay under --read-only when web_tools is on: a vulnerability
// scan needs advisory lookups, and they do not write the tree.
func TestRun_ReadOnlyKeepsWebTools(t *testing.T) {
	url, bodies := testutil.FakeOpenAI(t, []fake.Turn{{Text: "a"}})
	_, _, code := runJas(t, append(runEnv(t, url), "JAS_WEB_TOOLS=true"), "run", "--read-only", "q")
	assert.Eq(t, code, 0)
	assert.Eq(t, strings.Join(requestTools(t, bodies()[0]), ","), "grep,ls,read,web_fetch,web_search")
}

// The scenario check never runs under --read-only: it may write, and a fix
// round would have no tools to fix with.
func TestRun_ReadOnlySkipsCheck(t *testing.T) {
	proj := t.TempDir()
	writeScenario(t, proj, "check: echo ran > checked\n")
	url, _ := testutil.FakeOpenAI(t, []fake.Turn{{Text: "a"}, {Text: "b"}})
	for _, extra := range [][]string{nil, {"--no-check"}} {
		args := append([]string{"run", "--json", "--trust-project", "--read-only"}, extra...)
		out, _, code := runJasIn(t, proj, runEnv(t, url), append(args, "q")...)
		assert.Eq(t, code, 0)
		for _, ev := range jsonEvents(t, out) {
			if ev["type"] == "check_ran" {
				t.Fatalf("check ran under --read-only: %v", ev)
			}
		}
		if _, err := os.Stat(filepath.Join(proj, "checked")); err == nil {
			t.Fatal("check command ran")
		}
	}
}

// Without the flag the toolset and receipt are unchanged.
func TestRun_NotReadOnlyByDefault(t *testing.T) {
	url, bodies := testutil.FakeOpenAI(t, []fake.Turn{{Text: "a"}})
	out, _, code := runJas(t, runEnv(t, url), "run", "--json", "q")
	assert.Eq(t, code, 0)
	names := strings.Join(requestTools(t, bodies()[0]), ",")
	for _, n := range []string{"write", "edit", "shell"} {
		assert.Contains(t, names, n)
	}
	if _, ok := jsonEvents(t, out)[0]["read_only"]; ok {
		t.Fatal("read_only set without --read-only")
	}
	assert.NotContains(t, systemPrompt(t, bodies()[0]), "This run is read-only")
}
