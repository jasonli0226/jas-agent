package core_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/internal/assert"
	"github.com/jasonli0226/jas-agent/internal/testutil"
	"github.com/jasonli0226/jas-agent/providers"
)

func cmdArgs(cmd string) map[string]any { return map[string]any{"command": cmd} }

func useEv(id, tool, cmd string) [2]any {
	return [2]any{core.EvAssistantMessage, map[string]any{"text": "", "final": false, "content": []map[string]any{
		{"type": "tool_use", "tool_use_id": id, "name": tool, "input": cmdArgs(cmd)}}}}
}

func startEv(id, tool, cmd string) [2]any {
	return [2]any{core.EvToolStarted, map[string]any{"call_id": id, "tool": tool, "args": cmdArgs(cmd), "mutating": true}}
}

func resultEv(id, tool, status, out string) [2]any {
	return [2]any{core.EvToolResult, map[string]any{"call_id": id, "tool": tool, "status": status, "output": out}}
}

func cutIDs(st core.ReplayState) string {
	var ids []string
	for _, c := range st.CutOff {
		ids = append(ids, c.ID+"="+c.Command)
	}
	return strings.Join(ids, ",")
}

func taskStartEv(by string) [2]any {
	return [2]any{core.EvTaskStarted, map[string]any{"task_id": 1, "kind": "shell", "label": "x", "by": by}}
}

func taskEndEv(state string) [2]any {
	return [2]any{core.EvTaskFinished, map[string]any{"task_id": 1, "kind": "shell", "state": state, "result": ""}}
}

// backgroundRerun is a cut-off shell command started again as task 1.
func backgroundRerun() [][2]any {
	return [][2]any{startEv("a", "shell", "x"), resultEv("a", "shell", "cancelled", "c"),
		startEv("b", "task_shell", "x"), taskStartEv("agent"), resultEv("b", "task_shell", "ok", "")}
}

// cutThenRerun is call a running x, cut off, then call b logged as "x2" with
// a decision that names the cut-off call it repeats.
func cutThenRerun(decision, interrupted, tool string) [][2]any {
	return [][2]any{startEv("a", "shell", "x"), resultEv("a", "shell", "cancelled", "c"),
		{core.EvApproval, map[string]any{"call_id": "b", "tool": tool, "decision": decision,
			"reason": core.ReasonRerunInterrupted, "interrupted_call_id": interrupted}},
		startEv("b", tool, "x2")}
}

func TestReplay_CutOff(t *testing.T) {
	resumed := [2]any{core.EvSessionResumed, map[string]any{"model": "m", "kind": "run"}}
	for _, tc := range []struct {
		name string
		evs  [][2]any
		want string
	}{
		{"started, no result", [][2]any{useEv("a", "shell", "x"), startEv("a", "shell", "x")}, "a=x"},
		{"interrupted, logged by an earlier resume", [][2]any{useEv("a", "shell", "x"), startEv("a", "shell", "x"), resumed, resultEv("a", "shell", "interrupted", "i")}, "a=x"},
		{"started then cancelled", [][2]any{useEv("a", "shell", "x"), startEv("a", "shell", "x"), resultEv("a", "shell", "cancelled", "cancelled")}, "a=x"},
		{"cancelled before it started", [][2]any{useEv("a", "shell", "x"), resultEv("a", "shell", "cancelled", "cancelled")}, ""},
		{"never started", [][2]any{useEv("a", "shell", "x")}, ""},
		{"finished", [][2]any{useEv("a", "shell", "x"), startEv("a", "shell", "x"), resultEv("a", "shell", "ok", "")}, ""},
		{"rerun finished", [][2]any{startEv("a", "shell", "x"), resultEv("a", "shell", "cancelled", "c"), startEv("b", "shell", "x"), resultEv("b", "shell", "ok", "")}, ""},
		{"background rerun finished", append(backgroundRerun(), taskEndEv("done")), ""},
		{"background rerun failed", append(backgroundRerun(), taskEndEv("failed")), ""},
		{"background rerun stopped when the chat closed", append(backgroundRerun(), taskEndEv("stopped")), "a=x"},
		{"background rerun still running at a crash", backgroundRerun(), "a=x"},
		{"background rerun never started its job", [][2]any{startEv("a", "shell", "x"), resultEv("a", "shell", "cancelled", "c"),
			startEv("b", "task_shell", "x"), resultEv("b", "task_shell", "error", "limit")}, "a=x"},
		{"foreground rerun after a killed background one", append(backgroundRerun(), startEv("c", "shell", "x"), resultEv("c", "shell", "ok", "")), ""},
		{"owner's job does not count as the rerun", [][2]any{startEv("a", "shell", "x"), resultEv("a", "shell", "cancelled", "c"),
			taskStartEv("owner"), taskEndEv("done")}, "a=x"},
		{"unprotected background job killed", [][2]any{startEv("b", "task_shell", "x"), taskStartEv("agent"), resultEv("b", "task_shell", "ok", ""), taskEndEv("stopped")}, ""},
		{"rerun cut off too", [][2]any{startEv("a", "shell", "x"), resultEv("a", "shell", "cancelled", "c"), startEv("b", "shell", "x")}, "b=x"},
		{"approved rerun logged under other text", append(cutThenRerun("granted", "a", "shell"), resultEv("b", "shell", "ok", "")), ""},
		{"approved rerun under other text cut off too", cutThenRerun("granted", "a", "shell"), "b=x"},
		{"approved background rerun under other text", append(cutThenRerun("granted", "a", "task_shell"),
			taskStartEv("agent"), resultEv("b", "task_shell", "ok", ""), taskEndEv("done")), ""},
		{"approved background rerun under other text stopped", append(cutThenRerun("granted", "a", "task_shell"),
			taskStartEv("agent"), resultEv("b", "task_shell", "ok", ""), taskEndEv("stopped")), "a=x"},
		{"approval of an unknown call clears nothing", append(cutThenRerun("granted", "z", "shell"), resultEv("b", "shell", "ok", "")), "a=x"},
		{"approval naming an ambiguous call id clears nothing", append([][2]any{startEv("a", "shell", "w"), resultEv("a", "shell", "cancelled", "c")},
			append(cutThenRerun("granted", "a", "shell"), resultEv("b", "shell", "ok", ""))...), "a=w,a=x"},
		{"rerun denied", [][2]any{startEv("a", "shell", "x"), resultEv("a", "shell", "cancelled", "c"), resultEv("b", "shell", "denied", "d")}, "a=x"},
		{"call id reused", [][2]any{startEv("a", "shell", "x"), resultEv("a", "shell", "cancelled", "c"), startEv("a", "shell", "y"), resultEv("a", "shell", "ok", "")}, "a=x"},
		{"write is not tracked", [][2]any{startEv("a", "write", "x")}, ""},
		{"survives compaction", [][2]any{startEv("a", "shell", "x"), resultEv("a", "shell", "cancelled", "c"),
			{core.EvUserMessage, userMsg("more", nil)}, {core.EvCompaction, map[string]any{"summary": "s", "first_kept_id": "e000004"}}}, "a=x"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := replayEvents(t, "run", tc.evs...)
			assert.Eq(t, len(st.Notices), 0)
			assert.Eq(t, cutIDs(st), tc.want)
		})
	}
}

func TestReplay_OldCancelledCommandSaysItMayHaveRun(t *testing.T) {
	last := func(evs ...[2]any) string {
		st := replayEvents(t, "run", evs...)
		return st.Messages[len(st.Messages)-1].Content[0].Text
	}
	assert.Contains(t, last(useEv("a", "shell", "x"), startEv("a", "shell", "x"), resultEv("a", "shell", "cancelled", "cancelled")), "may have partly run")
	assert.Eq(t, last(useEv("a", "shell", "x"), resultEv("a", "shell", "cancelled", "cancelled")), "cancelled")
	assert.Eq(t, last(useEv("a", "write", "x"), startEv("a", "write", "x"), resultEv("a", "write", "cancelled", "cancelled")), "cancelled")
}

// countTool is a shell stand-in that counts its runs.
type countTool struct {
	name string
	runs int
	call func(context.Context) error
}

func (c *countTool) Name() string            { return c.name }
func (c *countTool) Description() string     { return "" }
func (c *countTool) Schema() json.RawMessage { return json.RawMessage(`{"type":"object"}`) }
func (c *countTool) Kind() core.Kind         { return core.Mutating }
func (c *countTool) Call(ctx context.Context, _ core.ExecPolicy, _ json.RawMessage) (core.Result, error) {
	c.runs++
	if c.call != nil {
		return core.Result{}, c.call(ctx)
	}
	return core.Result{Output: "ran"}, nil
}

type rerunRig struct {
	exec  *core.Executor
	shell *countTool
	path  string
	log   core.EventLog
	out   strings.Builder
	t     *testing.T
}

// newRerunRig resumes a session whose shell call "old" ran cmd and was cut off.
func newRerunRig(t *testing.T, cmd string, level core.Level, answers string, redact func(string) string) *rerunRig {
	t.Helper()
	r := newRig(t, nil)
	log, err := core.OpenEventLog(r.logPath+".rerun", nil, redact)
	assert.NoErr(t, err)
	t.Cleanup(func() { _ = log.Close() }) // Windows cannot remove an open file
	for _, e := range [][2]any{
		{core.EvSessionStarted, map[string]any{"model": "m", "root": r.root}},
		useEv("old", "shell", cmd), startEv("old", "shell", cmd),
	} {
		assert.NoErr(t, log.Append(e[0].(string), e[1]))
	}
	st, err := core.Replay(r.logPath + ".rerun")
	assert.NoErr(t, err)
	rr := &rerunRig{t: t, shell: &countTool{name: "shell"}, path: r.logPath + ".rerun", log: log}
	rr.exec = &core.Executor{
		Reg: core.NewRegistry(rr.shell, &countTool{name: "task_shell"}), Log: log, Redact: redact,
		Gate: &core.Approver{Level: level, In: strings.NewReader(answers), Out: &rr.out, Interactive: answers != ""},
	}
	c := r.sessionConfig()
	c.Log, c.Exec = log, rr.exec
	_, err = core.ResumeSession(c, st)
	assert.NoErr(t, err)
	return rr
}

func (r *rerunRig) call(id, tool, cmd string) (providers.ContentBlock, error) {
	raw, _ := json.Marshal(map[string]any{"command": cmd, "timeout_seconds": 7})
	out, err := r.exec.Run(context.Background(), []providers.ContentBlock{
		{Type: providers.BlockToolUse, ToolUseID: id, Name: tool, Input: raw}})
	return out[0], err
}

func (r *rerunRig) approvals() []map[string]any {
	r.t.Helper()
	var out []map[string]any
	for _, e := range testutil.ReadEvents(r.t, r.path) {
		if e["type"] == core.EvApproval {
			out = append(out, e)
		}
	}
	return out
}

func (r *rerunRig) assertApproval(i int, callID, decision, source string) {
	r.t.Helper()
	a := r.approvals()[i]
	assert.Eq(r.t, a["call_id"], any(callID))
	assert.Eq(r.t, a["decision"], any(decision))
	assert.Eq(r.t, a["reason"], any("rerun_interrupted"))
	assert.Eq(r.t, a["interrupted_call_id"], any("old"))
	if source == "" {
		assert.Eq(r.t, a["source"], nil)
		return
	}
	assert.Eq(r.t, a["source"], any(source))
}

func TestRerun_UnattendedNeverIsDeniedAndRunContinues(t *testing.T) {
	r := newRerunRig(t, "./migrate.sh", core.Never, "", nil)
	for _, tool := range []string{"shell", "task_shell"} {
		res, err := r.call("new", tool, "./migrate.sh")
		assert.NoErr(t, err)
		assert.Contains(t, res.Text, "may still be running")
		if strings.Contains(res.Text, "user") {
			t.Fatalf("denial blames the user: %s", res.Text)
		}
	}
	assert.Eq(t, r.shell.runs, 0)
	r.assertApproval(0, "new", "denied", "policy")

	res, err := r.call("other", "shell", "./migrate.sh --status")
	assert.NoErr(t, err)
	assert.Eq(t, res.Text, "ran")
	assert.Eq(t, len(r.approvals()), 2)

	// The denied rerun never started, so the next resume still protects it.
	st, err := core.Replay(r.path)
	assert.NoErr(t, err)
	assert.Eq(t, len(st.Interrupted), 0)
	assert.Eq(t, cutIDs(st), "old=./migrate.sh")
}

func TestRerun_UnattendedGatedLevelStops(t *testing.T) {
	r := newRerunRig(t, "./migrate.sh", core.ShellOnly, "", nil)
	_, err := r.call("new", "shell", "./migrate.sh")
	assert.Eq(t, exitCode(t, err), core.ExitApprovalNeeded)
	r.assertApproval(0, "new", "unavailable", "")
}

func TestRerun_PromptApprovalCoversOneRun(t *testing.T) {
	r := newRerunRig(t, "./migrate.sh", core.Never, "n\ny\n", nil)
	res, err := r.call("n1", "shell", "./migrate.sh")
	assert.NoErr(t, err)
	assert.Contains(t, res.Text, "did not approve")
	assert.Contains(t, res.Text, "Inspect the current state")
	assert.Contains(t, r.out.String(), "approve shell: ./migrate.sh (")
	assert.Contains(t, r.out.String(), "may still be running")
	r.assertApproval(0, "n1", "denied", "human")

	_, err = r.call("n2", "shell", "./migrate.sh")
	assert.NoErr(t, err)
	assert.Eq(t, r.shell.runs, 1)
	r.assertApproval(1, "n2", "granted", "human")

	// Its outcome is known now: the level (never) decides again.
	_, err = r.call("n3", "shell", "./migrate.sh")
	assert.NoErr(t, err)
	assert.Eq(t, r.shell.runs, 2)
	assert.Eq(t, len(r.approvals()), 2)
}

func TestRerun_NoGateFailsClosed(t *testing.T) {
	r := newRerunRig(t, "x", core.Never, "", nil)
	r.exec.Gate = nil
	_, err := r.call("new", "shell", "x")
	assert.NoErr(t, err)
	assert.Eq(t, r.shell.runs, 0)
}

func TestRerun_MatchesThroughRedaction(t *testing.T) {
	redact := (&core.Redactor{Exact: []string{"s3cret-one", "s3cret-two"}}).Redact
	r := newRerunRig(t, "TOK=s3cret-one ./pay.sh", core.Never, "", redact)
	for _, cmd := range []string{"TOK=s3cret-one ./pay.sh", "TOK=s3cret-two ./pay.sh", "TOK=[REDACTED:exact] ./pay.sh"} {
		_, err := r.call("new", "shell", cmd)
		assert.NoErr(t, err)
	}
	assert.Eq(t, r.shell.runs, 0)
	for _, e := range testutil.ReadEvents(t, r.path) {
		raw, _ := json.Marshal(e)
		if strings.Contains(string(raw), "s3cret") {
			t.Fatalf("secret in the log: %s", raw)
		}
	}
}

// Redacting a logged command again can change it, so the logged text itself
// has to match too.
func TestRerun_MatchesWhenRedactionIsNotIdempotent(t *testing.T) {
	redact := (&core.Redactor{Exact: []string{"password"}}).Redact
	const cmd = "./migrate.sh postgres://app:hunter22@db/x"
	if once := redact(cmd); redact(once) == once {
		t.Fatal("the command no longer shows the problem")
	}
	r := newRerunRig(t, cmd, core.Never, "", redact)
	for _, c := range []string{cmd, redact(cmd)} { // redact(cmd) is what a resumed model reads back
		_, err := r.call("new", "shell", c)
		assert.NoErr(t, err)
	}
	assert.Eq(t, r.shell.runs, 0)
	assert.Eq(t, len(r.approvals()), 2)

	r = newRerunRig(t, cmd, core.Never, "y\n", redact)
	for range 2 { // the approved run ends the protection
		_, err := r.call("new", "shell", cmd)
		assert.NoErr(t, err)
	}
	assert.Eq(t, r.shell.runs, 2)
	assert.Eq(t, len(r.approvals()), 1)

	// A resumed model repeats the logged text, which the log redacts again.
	r = newRerunRig(t, cmd, core.Never, "y\n", redact)
	_, err := r.call("new", "shell", redact(cmd))
	assert.NoErr(t, err)
	assert.Eq(t, r.shell.runs, 1)
	st, err := core.Replay(r.path)
	assert.NoErr(t, err)
	assert.Eq(t, cutIDs(st), "")
}

func TestRerun_BackgroundJobThatDidNotStartKeepsAsking(t *testing.T) {
	r := newRerunRig(t, "x", core.Never, "y\nn\n", nil)
	r.exec.Reg = core.NewRegistry(r.shell, &countTool{name: "task_shell", call: func(context.Context) error { return errors.New("too many tasks") }})
	_, err := r.call("b", "task_shell", "x")
	assert.NoErr(t, err)
	_, err = r.call("c", "shell", "x")
	assert.NoErr(t, err)
	assert.Eq(t, r.shell.runs, 0)
	assert.Eq(t, len(r.approvals()), 2)
}

func TestRerun_AllowRerunKeepsTheLevel(t *testing.T) {
	r := newRerunRig(t, "x", core.Never, "", nil)
	r.exec.AllowRerun = true
	_, err := r.call("new", "shell", "x")
	assert.NoErr(t, err)
	assert.Eq(t, r.shell.runs, 1)
	r.assertApproval(0, "new", "granted", "flag")

	r = newRerunRig(t, "x", core.ShellOnly, "", nil)
	r.exec.AllowRerun = true
	_, err = r.call("new", "shell", "x")
	assert.Eq(t, exitCode(t, err), core.ExitApprovalNeeded)
	assert.Eq(t, r.shell.runs, 0)
}

func TestExec_CancelledCommandSaysItMayHaveRun(t *testing.T) {
	for tool, want := range map[string]string{"shell": "may have partly run", "write": "cancelled"} {
		ctx, cancel := context.WithCancel(context.Background())
		r := newRerunRig(t, "x", core.Never, "", nil)
		r.exec.Reg = core.NewRegistry(&countTool{name: tool, call: func(ctx context.Context) error { cancel(); return ctx.Err() }})
		out, _ := r.exec.Run(ctx, []providers.ContentBlock{
			{Type: providers.BlockToolUse, ToolUseID: "c", Name: tool, Input: json.RawMessage(`{"command":"other"}`)}})
		assert.Contains(t, out[0].Text, want)
		evs := testutil.ReadEvents(t, r.path)
		assert.Eq(t, evs[len(evs)-1]["status"], any("cancelled"))
	}
}
