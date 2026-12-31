package core

import (
	"encoding/json"
	"maps"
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

	rerunRefusedOutput = "denied: this command was " + rerunNote +
		". No one is available to approve running it again. Inspect the current state; if you cannot continue without running it, stop and report that."
	rerunDeniedOutput = "denied: the user did not approve running this command again; it was " + rerunNote + ". Inspect the current state before going on."

	// cancelledRunOutput is the result of a command cancelled after it
	// started; plain cancelledOutput means the call had no effect.
	cancelledRunOutput = "cancelled: this command was stopped while it was running; it may have partly run. Inspect the current state before retrying."

	cancelledEditSubagentOutput   = "cancelled: this edit subagent was stopped while it was running; partial edits or commands may have been applied. Inspect the working-tree state before retrying."
	interruptedEditSubagentOutput = "interrupted: jas stopped while this edit subagent was running; partial edits or commands may have been applied. Inspect the working-tree state before retrying."
)

// CutOffCall is a shell call that started and never finished: jas stopped or
// was cancelled while it ran. Command is as logged, so redacted.
type CutOffCall struct{ ID, Command string }

// runsCommand reports whether a call to the named tool can be stopped with
// part of its effect done. write and edit replace a file whole.
func runsCommand(tool string) bool { return ShellTool(tool) || tool == "project" }

// isEditSubagent reports whether args call subagent in foreground edit mode.
func isEditSubagent(tool string, args json.RawMessage) bool {
	if tool != SubagentTool {
		return false
	}
	var a struct {
		Mode       string `json:"mode"`
		Background bool   `json:"background"`
	}
	return json.Unmarshal(args, &a) == nil && a.Mode == "edit" && !a.Background
}

// cancelledAfterStart is the output of a call to tool cancelled once it had
// started.
func cancelledAfterStart(tool string, args json.RawMessage) string {
	if runsCommand(tool) {
		return cancelledRunOutput
	}
	if isEditSubagent(tool, args) {
		return cancelledEditSubagentOutput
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
// and have not run again since. Unlike ReplayState.Interrupted it does not
// depend on a missing result: a cancelled call has one, and so does an
// interrupted call once a resume logged it.
//
// A background job is never cut off by itself, or every dev server would
// ask after a resume. One that reruns a cut-off command leaves the entry in
// place until the job ends on its own.
type cutOffTracker struct {
	running map[string]string // shell call id → command
	cut     []CutOffCall

	// The next call approved to repeat a cut-off command, and that command.
	approvedID, approvedCmd string

	starting string         // command of the task_shell call being run, if cut off
	jobs     map[int]string // task id → the cut-off command it reruns
}

// approved notes that call id may repeat the cut-off call interrupted. The
// repeat can be logged under other text (see reruns), so the approval is what
// links the two. An interrupted id that names two commands links nothing:
// asking again is the safe side. For the same reason an approval that links
// nothing also discards an earlier one whose call has not started.
func (c *cutOffTracker) approved(id, interrupted string) {
	c.approvedID, c.approvedCmd = "", ""
	cmd := ""
	for _, o := range c.cut {
		if o.ID != interrupted || o.Command == cmd {
			continue
		}
		if cmd != "" {
			return
		}
		cmd = o.Command
	}
	if cmd != "" {
		c.approvedID, c.approvedCmd = id, cmd
	}
}

func (c *cutOffTracker) started(id, tool string, args json.RawMessage) {
	if !ShellTool(tool) {
		return
	}
	c.stopped(id) // an id used again: its first call never logged a result
	cmd := commandArg(args)
	if c.approvedCmd != "" && c.approvedID == id {
		cmd = c.approvedCmd
	}
	c.approvedID, c.approvedCmd = "", ""
	if tool == TaskShellTool {
		if slices.ContainsFunc(c.cut, func(o CutOffCall) bool { return o.Command == cmd }) {
			c.starting = cmd
		}
		return
	}
	c.clear(cmd)
	if cmd != "" {
		if c.running == nil {
			c.running = map[string]string{}
		}
		c.running[id] = cmd
	}
}

// clear drops cmd, and any job that would clear it again later.
func (c *cutOffTracker) clear(cmd string) {
	c.cut = slices.DeleteFunc(c.cut, func(o CutOffCall) bool { return o.Command == cmd })
	maps.DeleteFunc(c.jobs, func(_ int, job string) bool { return job == cmd })
}

// taskStarted links a job to the task_shell call that logged it. The owner
// can start a job of their own at the same moment.
func (c *cutOffTracker) taskStarted(id int, by string) {
	if c.starting == "" || by != TaskByAgent {
		return
	}
	if c.jobs == nil {
		c.jobs = map[int]string{}
	}
	c.jobs[id] = c.starting
	c.starting = ""
}

func (c *cutOffTracker) taskFinished(id int, state string) {
	cmd, ok := c.jobs[id]
	delete(c.jobs, id)
	if ok && state != TaskStopped {
		c.clear(cmd)
	}
}

func (c *cutOffTracker) finished(id, status string) {
	c.starting = "" // no call overlaps a task_shell call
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

// cutOffBy returns the cut-off call that s would run again.
func (r *run) cutOffBy(s *slot) (CutOffCall, bool) {
	if len(r.e.cutOff) == 0 || !ShellTool(s.call.Name) {
		return CutOffCall{}, false
	}
	i := slices.IndexFunc(r.e.cutOff, r.reruns(s))
	if i < 0 {
		return CutOffCall{}, false
	}
	return r.e.cutOff[i], true
}

// reruns matches the cut-off calls whose command s repeats. The log holds
// only redacted commands, so s is compared redacted: two commands that
// differ only in a secret match, which asks once too often rather than too
// rarely. Redacting twice can differ from redacting once (a marker may hold
// an exact secret value), so both forms of the logged command count.
func (r *run) reruns(s *slot) func(CutOffCall) bool {
	cmd := r.e.redact(commandArg(s.call.Input))
	return func(c CutOffCall) bool { return c.Command == cmd || r.e.redact(c.Command) == cmd }
}

// rerunStarted ends the protection of the command s ran: how this run of it
// ends is known, or a later resume finds it cut off again.
func (r *run) rerunStarted(s *slot) {
	r.e.cutOff = slices.DeleteFunc(r.e.cutOff, r.reruns(s))
}

// logRerun records the decision on s, which repeats c. When the same command
// was cut off more than once, c is the first of those calls.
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
