package tasks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/tools"
)

const agentBy = core.TaskByAgent

// Tools returns the agent-facing background task and subagent tools backed by
// m; subagent is included only when m has a subagent factory.
func Tools(m *Manager) []core.Tool {
	out := []core.Tool{taskShell{m}}
	if m.subagent != nil {
		out = append(out, subagentTool{m})
	}
	return append(out, taskStatus{m}, taskOutput{m}, taskStop{m})
}

// SubagentTool returns the standalone subagent tool backed by m (nil when m
// has no subagent factory), for runs that enable subagents without background
// shell tasks.
func SubagentTool(m *Manager) core.Tool {
	if m == nil || m.subagent == nil {
		return nil
	}
	return subagentTool{m}
}

func errRes(format string, a ...any) (core.Result, error) {
	return core.Result{Output: fmt.Sprintf(format, a...), IsError: true}, nil
}

// taskErr turns a manager error into an error result naming the task.
func taskErr(id int, err error) (core.Result, error) {
	if errors.Is(err, ErrUnknown) {
		return errRes("unknown task #%d", id)
	}
	return errRes("%v", err)
}

type taskShell struct{ m *Manager }

func (taskShell) Name() string { return core.TaskShellTool }
func (taskShell) Description() string {
	return "Run a shell command in the background in the project root. Prefer this over shell for a command that runs long or that the owner wants in the background, such as a server, a watch or a slow test run. Its result is sent to you automatically when it ends: do not poll task_status. Use task_output to see output so far."
}
func (taskShell) Kind() core.Kind { return core.Mutating }
func (taskShell) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{` +
		`"command":{"type":"string","description":"The command line to run."},` +
		`"timeout_seconds":{"type":"integer","description":"Timeout in seconds (default 1800; 0 means no timeout)."}},` +
		`"required":["command"]}`)
}

func (t taskShell) Call(_ context.Context, p core.ExecPolicy, args json.RawMessage) (core.Result, error) {
	timeoutSecs := int(DefaultShellTimeout / time.Second)
	var a struct {
		Command string `json:"command"`
		Timeout *int   `json:"timeout_seconds"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return errRes("invalid arguments: %v", err)
	}
	if a.Timeout != nil {
		timeoutSecs = *a.Timeout
	}
	if strings.TrimSpace(a.Command) == "" {
		return errRes("command is required")
	}
	if timeoutSecs < 0 {
		return errRes("timeout_seconds must not be negative")
	}
	if tools.BlockedCommand(p, a.Command) {
		return core.Result{Output: tools.BlockedMessage, IsError: true, Denied: true}, nil
	}
	task, err := t.m.StartShell(a.Command, time.Duration(timeoutSecs)*time.Second, agentBy)
	if errors.Is(err, ErrLimit) {
		return errRes("%v", err)
	}
	if err != nil {
		return errRes("could not start task: %v", err)
	}
	return core.Result{Output: fmt.Sprintf("started task #%d (shell): %s. Its result is sent to you when it ends; do not poll. task_output %d shows output so far.", task.ID, a.Command, task.ID)}, nil
}

type subagentArgs struct {
	Prompt     string `json:"prompt"`
	Mode       string `json:"mode"`
	Background bool   `json:"background"`
	Profile    string `json:"profile"`
}

type subagentTool struct{ m *Manager }

var (
	_ core.Tool         = subagentTool{}
	_ core.SerialTool   = subagentTool{}
	_ core.Refuser      = subagentTool{}
	_ core.ProfileAsker = subagentTool{}
)

func (subagentTool) Name() string { return core.SubagentTool }

func (t subagentTool) Description() string {
	var b strings.Builder
	b.WriteString("Delegate a self-contained task to a subagent with its own clean context window. ")
	b.WriteString("Use mode read_only (default) for research, audits or parallel lookups (runs in parallel within one batch, or asynchronously when background is true in chat). ")
	b.WriteString("Use mode edit for bounded file edits and test loops (foreground only; serialized so edits never race). ")
	b.WriteString("Subagents cannot spawn nested subagents or write memory.")
	if t.m.subagentPolicy.Profiles != nil {
		if profs := t.m.subagentPolicy.Profiles(); len(profs) > 0 {
			b.WriteString("\nAvailable profiles:")
			for _, p := range profs {
				b.WriteString("\n- " + core.Sanitize(p.Name))
				if p.ReadOnly {
					b.WriteString(" (read-only)")
				}
				if desc := core.Sanitize(p.Description); desc != "" {
					b.WriteString(": " + desc)
				}
			}
		}
	}
	return b.String()
}

// Inner mutating calls are gated by the subagent's own executor, and
// cross-profile delegation uses ProfileAsker at spawn time.
func (subagentTool) Kind() core.Kind { return core.ReadOnly }

func (subagentTool) Serial(args json.RawMessage) bool {
	var a subagentArgs
	return json.Unmarshal(args, &a) == nil && a.Mode == ModeEdit
}

func (subagentTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{` +
		`"prompt":{"type":"string","description":"Self-contained instructions and context for the subagent."},` +
		`"mode":{"type":"string","enum":["read_only","edit"],"description":"read_only (default): read, ls, grep, shell (subject to approval level), optional web tools. edit: adds write and edit; foreground only. Refused if the target profile is marked read_only."},` +
		`"background":{"type":"boolean","description":"Run asynchronously and deliver the report later (chat only; requires mode read_only). Default false."},` +
		`"profile":{"type":"string","description":"Optional user profile name from ~/.jas/profiles/ to specialize instructions, skills or model."}},` +
		`"required":["prompt"]}`)
}

func (t subagentTool) parseAndValidate(args json.RawMessage) (subagentArgs, string) {
	var a subagentArgs
	if err := json.Unmarshal(args, &a); err != nil {
		return a, fmt.Sprintf("invalid arguments: %v", err)
	}
	if strings.TrimSpace(a.Prompt) == "" {
		return a, "prompt is required"
	}
	mode, err := normalizeMode(a.Mode)
	if err != nil {
		return a, err.Error()
	}
	a.Mode = mode
	if a.Background && a.Mode != ModeReadOnly {
		return a, "background subagents must be read_only"
	}
	if a.Background && t.m.subagentPolicy.NoBackground {
		return a, "background subagents are only available in chat; omit background or set it to false"
	}
	if t.m.subagentPolicy.Check != nil {
		if msg := t.m.subagentPolicy.Check(a.Mode, a.Background, a.Profile); msg != "" {
			return a, msg
		}
	}
	return a, ""
}

func (t subagentTool) Refuse(_ core.ExecPolicy, args json.RawMessage) string {
	_, msg := t.parseAndValidate(args)
	return msg
}

func (t subagentTool) ProfileAsk(_ core.ExecPolicy, args json.RawMessage) (core.ProfileAsk, bool) {
	if t.m.subagentPolicy.ProfileAsk == nil {
		return core.ProfileAsk{}, false
	}
	var a subagentArgs
	if json.Unmarshal(args, &a) != nil {
		return core.ProfileAsk{}, false
	}
	mode, err := normalizeMode(a.Mode)
	if err != nil {
		return core.ProfileAsk{}, false
	}
	return t.m.subagentPolicy.ProfileAsk(mode, a.Profile)
}

func (t subagentTool) Call(ctx context.Context, _ core.ExecPolicy, args json.RawMessage) (core.Result, error) {
	a, msg := t.parseAndValidate(args)
	if msg != "" {
		return errRes("%s", msg)
	}
	req := SubagentRequest{
		Prompt:     a.Prompt,
		Mode:       a.Mode,
		Background: a.Background,
		Profile:    a.Profile,
		By:         agentBy,
	}
	if a.Background {
		task, err := t.m.StartBackground(req)
		if err != nil {
			if errors.Is(err, ErrLimit) || errors.Is(err, ErrNoSubagents) {
				return errRes("%v", err)
			}
			return errRes("could not start subagent: %v", err)
		}
		return core.Result{Output: fmt.Sprintf("started background subagent #%d; its report arrives on its own", task.ID)}, nil
	}
	res, err := t.m.StartForeground(ctx, req)
	if err != nil {
		if ctx.Err() != nil {
			return core.Result{}, ctx.Err()
		}
		if errors.Is(err, ErrNoSubagents) {
			return errRes("%v", err)
		}
		return errRes("could not start subagent: %v", err)
	}
	if ctx.Err() != nil {
		return core.Result{}, ctx.Err()
	}
	return core.Result{Output: res.Output, IsError: res.Task.State != StateDone}, nil
}

type taskStatus struct{ m *Manager }

func (taskStatus) Name() string { return core.TaskStatusTool }
func (taskStatus) Description() string {
	return "List background tasks with their state. Results of finished tasks arrive on their own; do not poll this."
}
func (taskStatus) Kind() core.Kind { return core.ReadOnly }
func (taskStatus) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{` +
		`"id":{"type":"integer","description":"Show only this task."}}}`)
}

func (t taskStatus) Call(_ context.Context, _ core.ExecPolicy, args json.RawMessage) (core.Result, error) {
	var a struct {
		ID *int `json:"id"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return errRes("invalid arguments: %v", err)
	}
	var list []Task
	if a.ID != nil {
		task, ok := t.m.Get(*a.ID)
		if !ok {
			return taskErr(*a.ID, ErrUnknown)
		}
		list = []Task{task}
	} else {
		list = t.m.List()
	}
	if len(list) == 0 {
		return core.Result{Output: "no background tasks"}, nil
	}
	lines := make([]string, len(list))
	for i, task := range list {
		lines[i] = StatusLine(task)
	}
	return core.Result{Output: strings.Join(lines, "\n")}, nil
}

type taskOutput struct{ m *Manager }

func (taskOutput) Name() string { return core.TaskOutputTool }
func (taskOutput) Description() string {
	return "Show a background task's output so far. Without offset it returns the tail; with offset it returns that byte range of the log."
}
func (taskOutput) Kind() core.Kind { return core.ReadOnly }
func (taskOutput) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{` +
		`"id":{"type":"integer","description":"The task number."},` +
		`"offset":{"type":"integer","description":"Byte offset to start from (default: the tail)."},` +
		`"limit":{"type":"integer","description":"Maximum bytes to return (default and max: the output limit)."}},` +
		`"required":["id"]}`)
}

func (t taskOutput) Call(_ context.Context, p core.ExecPolicy, args json.RawMessage) (core.Result, error) {
	var a struct {
		ID     *int `json:"id"`
		Offset *int `json:"offset"`
		Limit  int  `json:"limit"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return errRes("invalid arguments: %v", err)
	}
	if a.ID == nil {
		return errRes("id is required")
	}
	maxOut := p.OutputLimit()
	limit := a.Limit
	if limit <= 0 || limit > maxOut {
		limit = maxOut
	}
	offset := -1
	if a.Offset != nil {
		if *a.Offset < 0 {
			return errRes("offset must not be negative")
		}
		offset = *a.Offset
	}
	out, err := t.m.Output(*a.ID, offset, limit)
	if err != nil {
		return taskErr(*a.ID, err)
	}
	if t.m.Taint != nil && t.m.taskTainted(*a.ID) {
		t.m.Taint(core.UntrustedHead{Source: core.ReportSource, Text: out}, false)
	}
	// A slice can cut a rune in half; keep the text valid UTF-8 like shell does.
	return core.Result{Output: strings.ToValidUTF8(out, "�")}, nil
}

type taskStop struct{ m *Manager }

func (taskStop) Name() string { return "task_stop" }
func (taskStop) Description() string {
	return "Stop a running background task. A finished or unknown task is an error."
}

// Stopping a job changes the world (it may be the owner's dev server), so
// task_stop is gated like any other mutating tool.
func (taskStop) Kind() core.Kind { return core.Mutating }
func (taskStop) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{` +
		`"id":{"type":"integer","description":"The task number."}},` +
		`"required":["id"]}`)
}

func (t taskStop) Call(_ context.Context, _ core.ExecPolicy, args json.RawMessage) (core.Result, error) {
	var a struct {
		ID *int `json:"id"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return errRes("invalid arguments: %v", err)
	}
	if a.ID == nil {
		return errRes("id is required")
	}
	if err := t.m.Stop(*a.ID); err != nil {
		return taskErr(*a.ID, err)
	}
	return core.Result{Output: fmt.Sprintf("stopping task #%d", *a.ID)}, nil
}
