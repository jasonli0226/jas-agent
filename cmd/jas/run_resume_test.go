package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/internal/assert"
	"github.com/jasonli0226/jas-agent/internal/testutil"
	"github.com/jasonli0226/jas-agent/providers"
	"github.com/jasonli0226/jas-agent/providers/fake"
)

func TestParseRun_ResumeArgs(t *testing.T) {
	ra, err := parseRun([]string{"--resume", "latest"})
	assert.NoErr(t, err)
	assert.Eq(t, ra.resume, "latest")
	assert.Eq(t, ra.prompt, "")

	ra, err = parseRun([]string{"--resume", "latest", "--allow-drift", "more"})
	assert.NoErr(t, err)
	assert.Eq(t, ra.prompt, "more")
	assert.Eq(t, ra.allowDrift, true)
	assert.Eq(t, len(ra.flags), 0)

	_, err = parseRun([]string{"--resume", "x", "--name", "y"})
	assert.Eq(t, exitCodeOf(err), core.ExitUsage)
	_, err = parseRun([]string{"--resume", "x", "a", "b"})
	assert.Eq(t, exitCodeOf(err), core.ExitUsage)
	_, err = parseRun([]string{"--allow-drift", "task"})
	assert.Eq(t, exitCodeOf(err), core.ExitUsage)
	_, err = parseRun([]string{"--allow-rerun", "task"})
	assert.Eq(t, exitCodeOf(err), core.ExitUsage)
	ra, err = parseRun([]string{"--resume", "x", "--allow-rerun"})
	assert.NoErr(t, err)
	assert.Eq(t, ra.allowRerun, true)
	assert.Eq(t, len(ra.flags), 0)
	_, err = parseRun(nil)
	assert.Eq(t, exitCodeOf(err), core.ExitUsage)
}

// exitCodeOf is err's exit code, -1 when it carries none.
func exitCodeOf(err error) int {
	var ee *core.ExitError
	if errors.As(err, &ee) {
		return ee.Code
	}
	return -1
}

// resumeRig is a project and a jas home shared by successive jas run calls.
type resumeRig struct {
	proj, userHome string
}

func newResumeRig(t *testing.T) resumeRig {
	return resumeRig{proj: t.TempDir(), userHome: t.TempDir()}
}

// run runs jas run --json in the project against a fresh fake server.
func (r resumeRig) run(t *testing.T, turns []fake.Turn, env []string, args ...string) (out, errOut string, code int, bodies func() [][]byte) {
	t.Helper()
	url, bodies := testutil.FakeOpenAI(t, turns)
	out, errOut, code = runJasIn(t, r.proj, append(jasEnv(r.userHome, url), env...), append([]string{"run", "--json", "--approve=never"}, args...)...)
	return out, errOut, code, bodies
}

func (r resumeRig) logPath(id string) string {
	return filepath.Join(r.userHome, ".jas", sessionsDir, id, eventsFile)
}

// sessionID is the session_id on the first event of a jas run --json output.
func sessionID(t *testing.T, out string) string {
	t.Helper()
	evs := jsonEvents(t, out)
	id, _ := evs[0]["session_id"].(string)
	if id == "" {
		t.Fatalf("no session_id in %v", evs[0])
	}
	return id
}

// fileEvents reads every event of a log file.
func fileEvents(t *testing.T, path string) []map[string]any {
	t.Helper()
	b, err := os.ReadFile(path)
	assert.NoErr(t, err)
	return jsonEvents(t, string(b))
}

// rewriteLog keeps the log's first n lines (all when n < 0) and applies edit
// to its session_started payload.
func rewriteLog(t *testing.T, path string, n int, edit func(map[string]any)) {
	t.Helper()
	b, err := os.ReadFile(path)
	assert.NoErr(t, err)
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if n >= 0 {
		lines = lines[:n]
	}
	var first map[string]any
	assert.NoErr(t, json.Unmarshal([]byte(lines[0]), &first))
	edit(first)
	nb, err := json.Marshal(first)
	assert.NoErr(t, err)
	lines[0] = string(nb)
	assert.NoErr(t, os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600))
}

func countType(evs []map[string]any, typ string) int {
	n := 0
	for _, e := range evs {
		if e["type"] == typ {
			n++
		}
	}
	return n
}

func TestCLI_RunResumeAfterTurnCap(t *testing.T) {
	r := newResumeRig(t)
	out, errOut, code, _ := r.run(t, []fake.Turn{writeX}, []string{"JAS_MAX_TURNS=1"}, "q")
	assert.Eq(t, code, core.ExitTurnCap)
	id := sessionID(t, out)

	out, errOut, code, bodies := r.run(t, []fake.Turn{{Text: "finished"}}, []string{"JAS_MAX_TURNS=1"}, "--resume", "latest")
	assert.Eq(t, code, 0)
	if !strings.Contains(out, "finished") {
		t.Fatalf("no final answer: %s %s", out, errOut)
	}
	evs := fileEvents(t, r.logPath(id))
	assert.Eq(t, countType(evs, core.EvSessionStarted), 1)
	assert.Eq(t, countType(evs, core.EvSessionResumed), 1)
	body := string(bodies()[0])
	nudge, _ := json.Marshal(resumeNudge)
	for _, want := range []string{`"q"`, string(nudge)} {
		if !strings.Contains(body, want) {
			t.Fatalf("request lacks %s: %s", want, body)
		}
	}
}

func TestCLI_RunResumeJSON(t *testing.T) {
	r := newResumeRig(t)
	out, _, code, _ := r.run(t, []fake.Turn{{Text: "a"}}, nil, "q")
	assert.Eq(t, code, 0)
	id := sessionID(t, out)

	out, _, code, _ = r.run(t, []fake.Turn{{Text: "b"}}, nil, "--resume", id, "more")
	assert.Eq(t, code, 0)
	first := jsonEvents(t, out)[0]
	assert.Eq(t, first["type"], any(core.EvSessionResumed))
	assert.Eq(t, first["session_id"], any(id))
}

func TestCLI_RunResumeEndedOK(t *testing.T) {
	r := newResumeRig(t)
	out, _, code, _ := r.run(t, []fake.Turn{{Text: "a"}}, nil, "q")
	assert.Eq(t, code, 0)
	id := sessionID(t, out)

	_, _, code, _ = r.run(t, []fake.Turn{{Text: "b"}}, nil, "--resume", id, "next")
	assert.Eq(t, code, 0)
	evs := fileEvents(t, r.logPath(id))
	var codes []float64
	for _, e := range evs {
		if e["type"] == core.EvSessionEnded {
			codes = append(codes, e["exit_code"].(float64))
		}
	}
	assert.Eq(t, len(codes), 2)
	assert.Eq(t, codes[1], 0.0)
}

func TestCLI_RunResumePathRef(t *testing.T) {
	r := newResumeRig(t)
	out, _, code, _ := r.run(t, []fake.Turn{{Text: "a"}}, nil, "q")
	assert.Eq(t, code, 0)
	path := r.logPath(sessionID(t, out))

	_, errOut, code, _ := r.run(t, []fake.Turn{{Text: "b"}}, nil, "--resume", path, "next")
	assert.Eq(t, code, 0)
	assert.Eq(t, strings.Contains(errOut, "error"), false)
}

func TestCLI_RunResumeInterruptedWriteNotRerun(t *testing.T) {
	r := newResumeRig(t)
	write := fake.Turn{Calls: []fake.Call{{Name: "write", Args: `{"path":"f.txt","content":"x"}`}}}
	out, _, code, _ := r.run(t, []fake.Turn{write, {Text: "done"}}, nil, "q")
	assert.Eq(t, code, 0)
	path := r.logPath(sessionID(t, out))
	// Cut the log right after the write's tool_started, as a crash would,
	// and undo the write so a re-run would show.
	evs := fileEvents(t, path)
	cut, callID := -1, ""
	for i, e := range evs {
		if e["type"] == core.EvToolStarted {
			cut, callID = i+1, e["call_id"].(string)
			break
		}
	}
	if cut < 0 {
		t.Fatal("no tool_started in the log")
	}
	rewriteLog(t, path, cut, func(map[string]any) {})
	assert.NoErr(t, os.Remove(filepath.Join(r.proj, "f.txt")))

	_, errOut, code, _ := r.run(t, []fake.Turn{{Text: "checked"}}, nil, "--resume", "latest")
	assert.Eq(t, code, 0)
	if _, err := os.Stat(filepath.Join(r.proj, "f.txt")); !os.IsNotExist(err) {
		t.Fatalf("the interrupted write ran again (stderr %s)", errOut)
	}
	resumedAt := -1
	for i, e := range fileEvents(t, path) {
		switch {
		case e["type"] == core.EvSessionResumed:
			resumedAt = i
		case e["type"] == core.EvToolResult && e["call_id"] == callID:
			assert.Eq(t, e["status"], any("interrupted"))
			if resumedAt < 0 {
				t.Fatal("tool_result logged before session_resumed")
			}
			return
		}
	}
	t.Fatal("no tool_result for the interrupted call")
}

func TestCLI_RunResumeRefusesChatSession(t *testing.T) {
	r := newResumeRig(t)
	out, _, _, _ := r.run(t, []fake.Turn{{Text: "a"}}, nil, "q")
	id := sessionID(t, out)
	rewriteLog(t, r.logPath(id), -1, func(m map[string]any) { delete(m, "kind") })

	_, errOut, code, _ := r.run(t, []fake.Turn{{Text: "b"}}, nil, "--resume", id)
	assert.Eq(t, code, core.ExitUsage)
	assert.Contains(t, errOut, "not a jas run session")
}

func TestCLI_RunResumeRefusesSideSession(t *testing.T) {
	r := newResumeRig(t)
	out, _, _, _ := r.run(t, []fake.Turn{{Text: "a"}}, nil, "q")
	id := sessionID(t, out)
	rewriteLog(t, r.logPath(id), -1, func(m map[string]any) { m["dream"] = map[string]any{} })

	_, errOut, code, _ := r.run(t, []fake.Turn{{Text: "b"}}, nil, "--resume", id)
	assert.Eq(t, code, core.ExitUsage)
	assert.Contains(t, errOut, "cannot be resumed")
}

func TestCLI_RunResumeLockedIsUsage(t *testing.T) {
	r := newResumeRig(t)
	out, _, _, _ := r.run(t, []fake.Turn{{Text: "a"}}, nil, "q")
	id := sessionID(t, out)
	held, err := core.OpenEventLog(r.logPath(id), nil, nil)
	assert.NoErr(t, err)
	defer held.Close()

	_, errOut, code, _ := r.run(t, []fake.Turn{{Text: "b"}}, nil, "--resume", id)
	assert.Eq(t, code, core.ExitUsage)
	assert.Contains(t, errOut, "open in another jas process")
}

func TestCLI_RunResumeOtherRootRefused(t *testing.T) {
	r := newResumeRig(t)
	out, _, _, _ := r.run(t, []fake.Turn{{Text: "a"}}, nil, "q")
	id := sessionID(t, out)

	other := r
	other.proj = t.TempDir()
	_, errOut, code, _ := other.run(t, []fake.Turn{{Text: "b"}}, nil, "--resume", id)
	assert.Eq(t, code, core.ExitUsage)
	assert.Contains(t, errOut, "run jas from that directory")
}

func TestCLI_RunResumeLatestSkipsOtherSessions(t *testing.T) {
	r := newResumeRig(t)
	out, _, code, _ := r.run(t, []fake.Turn{{Text: "a"}}, nil, "q")
	assert.Eq(t, code, 0)
	want := sessionID(t, out)
	time.Sleep(20 * time.Millisecond) // distinct mtimes
	out, _, _, _ = r.run(t, []fake.Turn{{Text: "a"}}, nil, "chat-like")
	rewriteLog(t, r.logPath(sessionID(t, out)), -1, func(m map[string]any) { delete(m, "kind") })
	time.Sleep(20 * time.Millisecond)
	other := r
	other.proj = t.TempDir()
	_, _, code, _ = other.run(t, []fake.Turn{{Text: "a"}}, nil, "elsewhere")
	assert.Eq(t, code, 0)

	out, errOut, code, _ := r.run(t, []fake.Turn{{Text: "b"}}, nil, "--resume", "latest")
	assert.Eq(t, code, 0)
	if got := sessionID(t, out); got != want {
		t.Fatalf("latest resumed %s, want %s (stderr %s)", got, want, errOut)
	}
}

func TestCLI_RunResumeDirRefIsUsage(t *testing.T) {
	r := newResumeRig(t)
	out, _, _, _ := r.run(t, []fake.Turn{{Text: "a"}}, nil, "q")
	dir := filepath.Dir(r.logPath(sessionID(t, out)))

	_, _, code, _ := r.run(t, []fake.Turn{{Text: "b"}}, nil, "--resume", dir)
	assert.Eq(t, code, core.ExitUsage)
}

func TestCLI_RunResumeScenarioDrift(t *testing.T) {
	r := newResumeRig(t)
	out, _, code, _ := r.run(t, []fake.Turn{{Text: "a"}}, nil, "q")
	assert.Eq(t, code, 0)
	id := sessionID(t, out)
	writeScenario(t, r.proj, "check: \"true\"\n")

	_, errOut, code, _ := r.run(t, []fake.Turn{{Text: "b"}}, nil, "--trust-project", "--resume", id)
	assert.Eq(t, code, core.ExitUsage)
	assert.Contains(t, errOut, "--allow-drift")

	out, errOut, code, _ = r.run(t, []fake.Turn{{Text: "b"}}, nil, "--trust-project", "--no-check", "--allow-drift", "--resume", id)
	assert.Eq(t, code, 0)
	first := jsonEvents(t, out)[0]
	drift, _ := first["drift"].(map[string]any)
	sh, _ := drift["scenario_hash"].(map[string]any)
	sc, _ := first["scenario"].(map[string]any)
	if sh == nil || sh["from"] != "" || sh["to"] != sc["hash"] {
		t.Fatalf("drift = %v, scenario = %v (stderr %s)", first["drift"], sc, errOut)
	}
}

func TestCLI_RunResumeProfileDrift(t *testing.T) {
	r := newResumeRig(t)
	out, _, code, _ := r.run(t, []fake.Turn{{Text: "a"}}, nil, "q")
	assert.Eq(t, code, 0)
	id := sessionID(t, out)
	rewriteLog(t, r.logPath(id), -1, func(m map[string]any) { m["profile_hash"] = "recorded" })

	_, errOut, code, _ := r.run(t, []fake.Turn{{Text: "b"}}, nil, "--resume", id)
	assert.Eq(t, code, core.ExitUsage)
	assert.Contains(t, errOut, "different profile (recorded → ")
	assert.Contains(t, errOut, "--allow-drift")

	out, errOut, code, _ = r.run(t, []fake.Turn{{Text: "b"}}, nil, "--allow-drift", "--resume", id)
	assert.Eq(t, code, 0)
	drift, _ := jsonEvents(t, out)[0]["drift"].(map[string]any)
	ph, _ := drift["profile_hash"].(map[string]any)
	if ph == nil || ph["from"] != "recorded" || ph["to"] == "" || ph["to"] == "recorded" {
		t.Fatalf("drift = %v (stderr %s)", drift, errOut)
	}
	if _, ok := drift["scenario_hash"]; ok {
		t.Fatalf("scenario_hash drift without a scenario change: %v", drift)
	}
}

func TestResumeTitle(t *testing.T) {
	st := core.ReplayState{Messages: []providers.Message{
		{Role: providers.RoleUser, Content: []providers.ContentBlock{{Type: providers.BlockText, Text: "fix the   build"}}},
		{Role: providers.RoleUser, Content: []providers.ContentBlock{{Type: providers.BlockText, Text: "later"}}},
	}}
	assert.Eq(t, resumeTitle(st, ""), "fix the build")
	assert.Eq(t, resumeTitle(st, "new task"), "new task")
	st.Title = "named"
	assert.Eq(t, resumeTitle(st, "new task"), "named")
	assert.Eq(t, resumeTitle(core.ReplayState{}, ""), "")
}

// plainRun is r.run without --json.
func (r resumeRig) plainRun(t *testing.T, turns []fake.Turn, env []string, args ...string) (out, errOut string, code int) {
	t.Helper()
	url, _ := testutil.FakeOpenAI(t, turns)
	return runJasIn(t, r.proj, append(jasEnv(r.userHome, url), env...), append([]string{"run", "--approve=never"}, args...)...)
}

// sessionLine is the id on the `jas: session <id>` stderr line, "" when absent.
func sessionLine(errOut string) string {
	for _, l := range strings.Split(errOut, "\n") {
		if id, ok := strings.CutPrefix(l, "jas: session "); ok {
			return id
		}
	}
	return ""
}

func TestCLI_RunPlainPrintsSessionID(t *testing.T) {
	r := newResumeRig(t)
	out, errOut, code := r.plainRun(t, []fake.Turn{writeX}, []string{"JAS_MAX_TURNS=1"}, "q")
	assert.Eq(t, code, core.ExitTurnCap)
	id := sessionLine(errOut)
	if id == "" {
		t.Fatalf("no session line on stderr: %q", errOut)
	}
	if strings.Contains(out, id) {
		t.Fatalf("session id leaked to stdout: %q", out)
	}
	_, err := os.Stat(r.logPath(id))
	assert.NoErr(t, err)

	out, errOut, code = r.plainRun(t, []fake.Turn{{Text: "finished"}}, nil, "--resume", id)
	assert.Eq(t, code, 0)
	assert.Eq(t, sessionLine(errOut), id)
	if !strings.Contains(out, "finished") {
		t.Fatalf("no final answer: %s %s", out, errOut)
	}
}

func TestCLI_RunJSONOmitsSessionLine(t *testing.T) {
	r := newResumeRig(t)
	_, errOut, code, _ := r.run(t, []fake.Turn{{Text: "a"}}, nil, "q")
	assert.Eq(t, code, 0)
	assert.Eq(t, sessionLine(errOut), "")
}
