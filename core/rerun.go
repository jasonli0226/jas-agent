package core

import (
	"encoding/json"
	"slices"
)

// Approval event fields of a call that repeats a cut-off command.
const (
	ReasonRerunInterrupted = "rerun_interrupted"
	SourcePolicy           = "policy" // denied with no one to ask
	SourceFlag             = "flag"   // let through by Executor.AllowRerun
)

const (
	rerunNote = "cut off before the session was resumed; it may have partly run and may still be running"

	rerunDeniedOutput = "denied: this command was " + rerunNote +
		". No one is available to approve running it again. Inspect the current state; if you cannot continue without running it, stop and report that."
	rerunRefusedOutput = "denied: the user did not approve running this command again; it was " + rerunNote + ". Inspect the current state before going on."

	// cancelledRunOutput is the result of a command cancelled after it
	// started; plain cancelledOutput means the call had no effect.
	cancelledRunOutput = "cancelled: this command was stopped while it was running; it may have partly run. Inspect the current state before retrying."
)

// CutOffCall is a shell call that started and never finished: jas stopped or
// was cancelled while it ran. Command is as logged, so redacted.
type CutOffCall struct{ ID, Command string }

// runsCommand reports whether a call to the named tool can be stopped with
// part of its effect done. write and edit replace a file whole.
func runsCommand(tool string) bool { return ShellTool(tool) || tool == "project" }

// cancelledAfterStart is the output of a call to tool cancelled once it had
// started.
func cancelledAfterStart(tool string) string {
	if runsCommand(tool) {
		return cancelledRunOutput
	}
	return cancelledOutput
}

func commandArg(args json.RawMessage) string {
	var a struct {
		Command string `json:"command"`
	}
	_ = json.Unmarshal(args, &a)
	return a.Command
}

// cutOffTracker folds a whole log into the shell commands that were cut off
// and not started again since. Unlike ReplayState.Interrupted it does not
// depend on a missing result: a cancelled call has one, and so does an
// interrupted call once a resume logged it.
type cutOffTracker struct {
	running map[string]string // call id → command
	cut     []CutOffCall
}

func (c *cutOffTracker) started(id, tool string, args json.RawMessage) {
	if !ShellTool(tool) {
		return
	}
	c.stopped(id) // an id used again: its first call never logged a result
	cmd := commandArg(args)
	c.cut = slices.DeleteFunc(c.cut, func(o CutOffCall) bool { return o.Command == cmd })
	// A task_shell call only starts a job, so it is never itself cut off.
	if tool == "shell" && cmd != "" {
		if c.running == nil {
			c.running = map[string]string{}
		}
		c.running[id] = cmd
	}
}

func (c *cutOffTracker) finished(id, status string) {
	if status == statusInterrupted || status == statusCancelled {
		c.stopped(id)
		return
	}
	delete(c.running, id)
}

func (c *cutOffTracker) stopped(id string) {
	if cmd, ok := c.running[id]; ok {
		delete(c.running, id)
		c.cut = append(c.cut, CutOffCall{ID: id, Command: cmd})
	}
}

// all is every cut-off call, those with no result at the end of the log
// included.
func (c *cutOffTracker) all() []CutOffCall {
	ids := make([]string, 0, len(c.running))
	for id := range c.running {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		c.stopped(id)
	}
	return c.cut
}

// cutOffBy returns the cut-off call that s would run again. Both commands
// are compared redacted, since the log holds no other form: two that differ
// only in a secret match, which asks once too often rather than too rarely.
func (r *run) cutOffBy(s *slot) (CutOffCall, bool) {
	if len(r.e.cutOff) == 0 || !ShellTool(s.call.Name) {
		return CutOffCall{}, false
	}
	cmd := r.e.redact(commandArg(s.call.Input))
	i := slices.IndexFunc(r.e.cutOff, func(c CutOffCall) bool { return r.e.redact(c.Command) == cmd })
	if i < 0 {
		return CutOffCall{}, false
	}
	return r.e.cutOff[i], true
}

// rerunStarted ends the protection of c's command: how this run of it ends
// will be known, or a later resume finds it cut off again.
func (r *run) rerunStarted(c CutOffCall) {
	cmd := r.e.redact(c.Command)
	r.e.cutOff = slices.DeleteFunc(r.e.cutOff, func(o CutOffCall) bool { return r.e.redact(o.Command) == cmd })
}

// logRerun records the decision on s, which repeats c.
func (r *run) logRerun(s *slot, c CutOffCall, d Decision, source string) {
	data := map[string]any{
		"call_id": s.call.ToolUseID, "tool": s.call.Name, "decision": string(d),
		"reason": ReasonRerunInterrupted, "interrupted_call_id": c.ID,
	}
	if source != "" {
		data["source"] = source
	}
	r.noteLogErr(r.e.Log.Append(EvApproval, data))
}
