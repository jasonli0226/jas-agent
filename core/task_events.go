package core

// Task kinds recorded in task_started and task_finished.
const (
	TaskKindShell    = "shell"
	TaskKindResearch = "research"
	TaskKindSubagent = "subagent"
)

// TaskStarted is the task_started payload: a background task or foreground
// subagent began. The id field is task_id because id is the event header's own field.
type TaskStarted struct {
	ID         int    `json:"task_id"`
	Kind       string `json:"kind"`  // TaskKindShell | TaskKindResearch | TaskKindSubagent
	Label      string `json:"label"` // the command or prompt's first line
	By         string `json:"by"`    // "agent" | "owner"
	Log        string `json:"log"`   // log or report file path
	Mode       string `json:"mode,omitempty"`
	Profile    string `json:"profile,omitempty"`
	Model      string `json:"model,omitempty"`
	Background *bool  `json:"background,omitempty"`
	Events     string `json:"events,omitempty"`
}

// TaskFinished is the task_finished payload: a background task ended.
// ExitCode is always written (null when the task ended without one, e.g.
// stopped or timed out), so consumers get one event shape.
type TaskFinished struct {
	ID         int    `json:"task_id"`
	Kind       string `json:"kind"`
	State      string `json:"state"` // done | failed | stopped | timed_out
	ExitCode   *int   `json:"exit_code"`
	StopReason string `json:"stop_reason,omitempty"` // why a task ended without an exit code: stopped-by-user, timeout, session-ended
	Outcome    string `json:"outcome"`               // done | failed | unconfirmed: whether the task reached a confirmed result
	DurationMS int64  `json:"duration_ms"`
	Reason     string `json:"reason,omitempty"`     // why a researcher failed: its session's free-text stop reason, e.g. "tokens"
	InTokens   int    `json:"in_tokens,omitempty"`  // a researcher's prompt tokens
	OutTokens  int    `json:"out_tokens,omitempty"` // a researcher's completion tokens
	Result     string `json:"result"`               // the text Deliver hands to the agent
	// Tainted marks a researcher that read untrusted content, or a shell job
	// whose command fetched from the network in a guarded session, so a
	// resume still taints the session when the result is delivered or read.
	Tainted bool `json:"tainted,omitempty"`
}

// TaskDelivered.Via values.
const (
	ViaInject  = "inject"  // after a tool-results message, mid-turn
	ViaMessage = "message" // with the next user message
)

// TaskDelivered is the task_delivered payload: a finished task's result
// reached the agent.
type TaskDelivered struct {
	ID  int    `json:"task_id"`
	Via string `json:"via"` // ViaInject | ViaMessage
	// Tainted marks a tainted task's result (see TaskFinished.Tainted): the
	// delivery taints the session, and replay restores that.
	Tainted bool `json:"tainted,omitempty"`
}

// PendingTask is a finished task whose result was never delivered to the
// agent (ReplayState.PendingTasks).
type PendingTask struct {
	ID      int
	Text    string
	Tainted bool // task_finished.tainted
}

// TaskEvent is one replayed task event, exactly as it appears in the log
// (ReplayState.TaskEvents); a task still running when the chat ended gets a
// synthesized task_finished with TaskStopped appended.
type TaskEvent struct {
	Type string // task_started | task_finished | task_delivered
	ID   int    // task_id
	// task_started payload
	Kind, Label, By, Log string
	Mode, Profile, Model string
	Background           *bool
	Events               string
	// task_finished payload
	State      string // done | failed | stopped | timed_out
	ExitCode   *int
	StopReason string // stopped-by-user | timeout | session-ended (empty when there is an exit code)
	Outcome    string // done | failed | unconfirmed
	Duration   int64  // milliseconds
	Reason     string
	InTokens   int
	OutTokens  int
	Tainted    bool
	// task_delivered payload
	Via string
}

// TaskByAgent is TaskStarted.By for a job the model started.
const TaskByAgent = "agent"

// ReportSource names a researcher's report in a taint head.
const ReportSource = "research report"

// TaskStopped is the state a replayed task gets when it was still running
// when its session's chat ended: its process was killed then, so it cannot
// be running now (docs/event-log.md, Resume rules).
const TaskStopped = "stopped"

// Task outcome values (task_finished.outcome): whether a task reached a
// confirmed result. State carries success/failure; outcome answers "did it
// answer at all". Shared with the tasks package, which logs them.
const (
	OutcomeDone        = "done"
	OutcomeFailed      = "failed"
	OutcomeUnconfirmed = "unconfirmed"
)

// OutcomeOf infers an old log's outcome from a task_finished's state and
// exit code, for logs written before task_finished carried one.
func OutcomeOf(st string, code *int) string {
	switch {
	case st == TaskStopped:
		return OutcomeUnconfirmed
	case st == "done":
		return OutcomeDone
	default:
		return OutcomeFailed
	}
}
