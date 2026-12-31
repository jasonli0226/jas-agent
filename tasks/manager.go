// Package tasks manages a session's background tasks (shell commands and
// read-only background subagents) and foreground subagents. A Manager allocates
// monotonic task IDs, keeps each task's output or report in a bounded file,
// logs task_started, task_finished and task_delivered events, and holds
// finished background results until Deliver hands each to the agent once.
package tasks

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/tools"
)

const (
	// MaxRunning is how many background tasks may run at once.
	MaxRunning = 4
	// DefaultShellTimeout is the timeout callers use for a shell task that
	// names none.
	DefaultShellTimeout = 30 * time.Minute
	// MaxLogBytes bounds each task's log file.
	MaxLogBytes = 10 << 20
)

// ErrLimit refuses a task while MaxRunning tasks run.
var ErrLimit = fmt.Errorf("%d background tasks are already running; stop one first (/tasks)", MaxRunning)

// ErrUnknown is the error for a task id the manager does not know.
var ErrUnknown = errors.New("no such task")

// State is where a task is in its life.
type State string

const (
	StateRunning  State = "running"
	StateWaiting  State = "waiting" // a subagent's approval prompt is open or parked
	StateDone     State = "done"
	StateFailed   State = "failed"
	StateStopped  State = "stopped"
	StateTimedOut State = "timed_out"
)

// Task is a snapshot of one background task or foreground subagent.
type Task struct {
	ID         int
	Kind       string // core.TaskKindShell | core.TaskKindResearch | core.TaskKindSubagent
	Label      string // the command or the prompt's first line, redacted
	By         string // "agent" | "owner"
	State      State
	Started    time.Time
	Ended      time.Time // zero while running
	ExitCode   *int
	StopReason string // why it ended with no exit code (see finishState)
	Outcome    string // done | failed | unconfirmed
	LogPath    string
	Mode       string // ModeReadOnly | ModeEdit (subagent only)
	Profile    string // resolved profile name when non-default/explicit (subagent only)
	Model      string // resolved model (subagent only)
	Background bool   // true for background tasks, false for foreground subagents
	EventsPath string // <Dir>/<n>.events.jsonl (subagent/research only)
	Phase      string // live subagent phase (e.g. "thinking…", "grep ...", "waiting approval")
	InTokens   int    // live or final subagent prompt tokens
	OutTokens  int    // live or final subagent completion tokens
}

// Config wires a Manager to its session.
type Config struct {
	Dir     string          // <session dir>/tasks
	Policy  core.ExecPolicy // Root, Env, MaxOutput
	Log     core.EventLog   // the session's (UI-forwarding) log
	Now     func() time.Time
	NextID  int                // 1 + ReplayState.MaxTaskID
	Pending []core.PendingTask // ReplayState.PendingTasks
	// Known lists a resumed session's replayed task events, so /tasks and
	// /tasks <n> know its pre-resume tasks (state + log path). Their log
	// files live on from before the resume; their times are unknown.
	Known []core.TaskEvent
	// Redact scrubs secrets from a result's output and label before it is
	// held, logged or delivered (the session's Redactor.Redact); nil keeps
	// the text as is.
	Redact func(string) string
	// Subagent builds a subagent session; nil disables subagents.
	Subagent func(SubagentSpec) (Subagent, error)
	// SubagentPolicy supplies optional preflight checks, profile asks, and
	// profile listings for the subagent tool.
	SubagentPolicy SubagentPolicy
}

// job is a task plus what stops and awaits it.
type job struct {
	Task
	command  string        // the command as run, or the subagent prompt; Label is its redacted form
	sess     *core.Session // a subagent's session; nil for shell
	activity *ActivityFeed // bounded live activity ring buffer for subagents; nil for shell
	cancel   context.CancelFunc
	done     chan struct{} // closed once the finish event is logged
	tainted  bool          // a subagent that read untrusted content, or a shell job that fetched
	ending   bool          // StopAll cancelled it: the session, not the user, stopped it
}

// Manager owns one session's background tasks and foreground subagents. One
// mutex guards jobs and held; it is never held across an event-log append or
// RunShell, since the log may block until the chat's event loop reads, and the
// event loop calls Stop.
type Manager struct {
	dir            string
	policy         core.ExecPolicy
	log            core.EventLog
	now            func() time.Time
	redact         func(string) string
	subagent       func(SubagentSpec) (Subagent, error)
	subagentPolicy SubagentPolicy

	// Taint, when set, is told of a report from a researcher that read
	// untrusted content, before the report reaches the main model. carried
	// is true when the report rides the next user message, which therefore
	// does not vouch for it; a report injected into tool results or read by
	// task_output is seen mid-turn, so the next prompt clears it as usual.
	// Set it before the first task starts.
	Taint func(h core.UntrustedHead, carried bool)
	// ShellFetchTaints marks a shell job whose command fetches from the
	// network (tools.ShellFetch) tainted like a researcher's report. The
	// chat sets it only when the session has a guard; set it before the
	// first task starts.
	ShellFetchTaints bool

	mu     sync.Mutex
	nextID int
	jobs   map[int]*job
	held   []heldResult
}

// heldResult is a finished result not yet delivered; logged closes once
// its task_finished is in the log.
type heldResult struct {
	core.PendingTask
	logged  <-chan struct{}
	tainted bool   // the researcher read untrusted content
	report  string // its redacted report, the taint head's text
}

// alreadyLogged is the logged channel of a result replayed from the log.
var alreadyLogged = func() chan struct{} { c := make(chan struct{}); close(c); return c }()

func replayHeld(pending []core.PendingTask) []heldResult {
	held := make([]heldResult, len(pending))
	for i, p := range pending {
		held[i] = heldResult{PendingTask: p, logged: alreadyLogged, tainted: p.Tainted}
	}
	return held
}

// New returns a Manager; c.Pending start out held for Deliver and c.Known
// becomes the read-only tasks of a resumed session.
func New(c Config) *Manager {
	m := &Manager{
		dir:            c.Dir,
		policy:         c.Policy,
		log:            c.Log,
		now:            c.Now,
		redact:         c.Redact,
		subagent:       c.Subagent,
		subagentPolicy: c.SubagentPolicy,
		nextID:         max(c.NextID, 1),
		jobs:           map[int]*job{},
		held:           replayHeld(c.Pending),
	}
	m.replayKnown(c.Known)
	for i, h := range m.held {
		if h.tainted {
			m.held[i].report = m.ReportHead(h.ID)
		}
	}
	if m.now == nil {
		m.now = time.Now
	}
	if m.redact == nil {
		m.redact = func(s string) string { return s }
	}
	return m
}

// replayKnown turns a resumed session's task events into finished jobs with
// no goroutine behind them: each task's last task_started fixes its label
// and log path, its last task_finished its state, and a task that was still
// running when the chat ended is stopped (the close killed it then).
func (m *Manager) replayKnown(evs []core.TaskEvent) {
	for _, ev := range evs {
		j := m.jobs[ev.ID]
		if j == nil {
			if ev.Type != core.EvTaskStarted {
				continue // a finish without a start: nothing to show
			}
			j = &job{}
			m.jobs[ev.ID] = j
		}
		switch ev.Type {
		case core.EvTaskStarted:
			bg := ev.Background == nil || *ev.Background
			j.Task = Task{
				ID: ev.ID, Kind: kindOf(ev), Label: ev.Label, By: ev.By,
				State: StateRunning, LogPath: ev.Log,
				Mode: ev.Mode, Profile: ev.Profile, Model: ev.Model,
				Background: bg, EventsPath: ev.Events,
			}
		case core.EvTaskFinished:
			j.State, j.ExitCode = State(ev.State), ev.ExitCode
			j.StopReason, j.Outcome = ev.StopReason, ev.Outcome
			j.InTokens, j.OutTokens = ev.InTokens, ev.OutTokens
			j.tainted = ev.Tainted
			if j.Outcome == "" { // an old log predates outcome
				j.Outcome = core.OutcomeOf(ev.State, ev.ExitCode)
			}
		}
	}
	for id, j := range m.jobs {
		if j.State == StateRunning {
			j.State = StateStopped // the chat's close killed it
			j.StopReason, j.Outcome = StopSessionEnded, core.OutcomeUnconfirmed
		}
		if j.ID == 0 {
			j.ID = id
		}
	}
}

// kindOf is a task event's kind; old logs carry none, and those were shell.
func kindOf(ev core.TaskEvent) string {
	if ev.Kind != "" {
		return ev.Kind
	}
	return core.TaskKindShell
}

// StartShell starts command in the platform shell in the policy root and
// returns at once. timeout 0 means none. It refuses with ErrLimit while
// MaxRunning background tasks run.
func (m *Manager) StartShell(command string, timeout time.Duration, by string) (Task, error) {
	j, ctx, err := m.reserveBackground(core.TaskKindShell, command, m.redact(command), by, timeout)
	if err != nil {
		return Task{}, err
	}
	if m.ShellFetchTaints {
		_, fetch := tools.ShellFetch(command)
		m.mu.Lock()
		j.tainted = fetch
		m.mu.Unlock()
	}
	lf, err := m.openLog(j)
	if err == nil {
		err = m.log.Append(core.EvTaskStarted, core.TaskStarted{
			ID: j.ID, Kind: j.Kind, Label: j.Label, By: j.By, Log: j.LogPath,
		})
		if err != nil {
			lf.Close()
		}
	}
	if err != nil {
		m.unreserve(j)
		return Task{}, err
	}
	go m.run(ctx, j, lf)
	return m.snapshot(j), nil
}

// reserveBackground takes the next id and a background running slot, under the
// mutex so MaxRunning holds against concurrent background starts.
func (m *Manager) reserveBackground(kind, command, label, by string, timeout time.Duration) (*job, context.Context, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.runningBackground() >= MaxRunning {
		return nil, nil, ErrLimit
	}
	id := m.nextID
	m.nextID++
	ext := ".log"
	if isSubagentKind(kind) {
		ext = ".md"
	}
	ctx, cancel := context.WithCancel(context.Background())
	if timeout > 0 {
		var cancelTimeout context.CancelFunc
		ctx, cancelTimeout = context.WithTimeout(ctx, timeout)
		parent := cancel
		cancel = func() { cancelTimeout(); parent() }
	}
	j := &job{
		Task: Task{
			ID: id, Kind: kind, Label: label, By: by, State: StateRunning,
			Started: m.now(), LogPath: filepath.Join(m.dir, strconv.Itoa(id)+ext),
			Background: true,
		},
		command: command,
		cancel:  cancel,
		done:    make(chan struct{}),
	}
	m.jobs[id] = j
	return j, ctx, nil
}

// reserveForeground allocates the next id for a foreground subagent without
// counting against MaxRunning. Its ctx derives from parentCtx so cancellation
// propagates from the parent tool call and from Stop/StopAll.
func (m *Manager) reserveForeground(parentCtx context.Context, kind, prompt, label, by, mode, profile string) (*job, context.Context) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := m.nextID
	m.nextID++
	ctx, cancel := context.WithCancel(parentCtx)
	j := &job{
		Task: Task{
			ID: id, Kind: kind, Label: label, By: by, State: StateRunning,
			Started: m.now(), LogPath: filepath.Join(m.dir, strconv.Itoa(id)+".md"),
			Mode: mode, Profile: profile, Background: false,
			EventsPath: filepath.Join(m.dir, strconv.Itoa(id)+".events.jsonl"),
		},
		command: prompt,
		cancel:  cancel,
		done:    make(chan struct{}),
	}
	m.jobs[id] = j
	return j, ctx
}

// unreserve forgets a job that never started.
func (m *Manager) unreserve(j *job) {
	j.cancel()
	m.mu.Lock()
	delete(m.jobs, j.ID)
	m.mu.Unlock()
	close(j.done)
}

func (m *Manager) openLog(j *job) (*logFile, error) {
	if err := os.MkdirAll(m.dir, 0o700); err != nil {
		return nil, fmt.Errorf("task log: %w", err)
	}
	lf, err := openLogFile(j.LogPath, MaxLogBytes)
	if err != nil {
		return nil, fmt.Errorf("task log: %w", err)
	}
	return lf, nil
}

// run runs the job to its end, logs task_finished with the result text, and
// holds the result for Deliver.
func (m *Manager) run(ctx context.Context, j *job, lf *logFile) {
	defer close(j.done)
	code, runErr := tools.RunShellIn(ctx, m.policy.Root, j.command, tools.ShellEnv(m.policy.Env), lf, m.policy.Sandbox)
	lf.Close()
	j.cancel()

	t := m.snapshot(j)
	t.State, t.ExitCode, t.StopReason, t.Outcome = finishState(code, runErr)
	t.StopReason = m.stopReason(j, t.StopReason)
	t.Ended = m.now()
	text := resultText(t, m.policy.OutputLimit(), m.redact, m.resultHint(t, j.command))
	// The state changes before task_finished is logged, so a UI rendering
	// that event already sees the task as ended (Running, Get).
	m.mu.Lock()
	j.State, j.ExitCode, j.Ended = t.State, t.ExitCode, t.Ended
	j.StopReason, j.Outcome = t.StopReason, t.Outcome
	m.mu.Unlock()
	m.finish(core.TaskFinished{
		ID: t.ID, Kind: t.Kind, State: string(t.State), ExitCode: t.ExitCode,
		StopReason: t.StopReason, Outcome: t.Outcome,
		DurationMS: t.Ended.Sub(t.Started).Milliseconds(), Result: text,
	}, m.taskTainted(t.ID), text)
}

// finish holds f's result, then logs task_finished. Held comes first: the
// log forwards the event to the chat, which arms delivery from Held at
// once. deliver waits on logged, so task_delivered never precedes
// task_finished in the log. The append is best effort, like the other
// background appends: there is no caller to report to, and the result is
// still held and delivered.
func (m *Manager) finish(f core.TaskFinished, tainted bool, report string) {
	f.Tainted = tainted
	logged := make(chan struct{})
	m.mu.Lock()
	m.held = append(m.held, heldResult{
		PendingTask: core.PendingTask{ID: f.ID, Text: f.Result}, logged: logged,
		tainted: tainted, report: report,
	})
	m.mu.Unlock()
	_ = m.log.Append(core.EvTaskFinished, f)
	close(logged)
}

// Task stop reasons: why a task ended with no exit code.
const (
	StopStopped      = "stopped-by-user"
	StopTimeout      = "timeout"
	StopSessionEnded = "session-ended"
)

// finishState maps RunShell's outcome to a task state, exit code, stop
// reason and outcome. Outcome values are core's (done | failed |
// unconfirmed).
func finishState(code int, err error) (State, *int, string, string) {
	var exitErr *exec.ExitError
	switch {
	case err == nil:
		return StateDone, &code, "", core.OutcomeDone
	case errors.Is(err, context.DeadlineExceeded):
		return StateTimedOut, nil, StopTimeout, core.OutcomeFailed
	case errors.Is(err, context.Canceled):
		return StateStopped, nil, StopStopped, core.OutcomeUnconfirmed
	case errors.As(err, &exitErr):
		return StateFailed, &code, "", core.OutcomeFailed
	default:
		return StateFailed, nil, "", core.OutcomeFailed
	}
}

// stopReason turns a cancel into session-ended when StopAll, not Stop,
// cancelled j.
func (m *Manager) stopReason(j *job, reason string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if reason == StopStopped && j.ending {
		return StopSessionEnded
	}
	return reason
}

func (m *Manager) snapshot(j *job) Task {
	m.mu.Lock()
	t, feed := j.Task, j.activity
	m.mu.Unlock()
	return withLiveActivity(t, feed)
}

func withLiveActivity(t Task, feed *ActivityFeed) Task {
	if feed == nil {
		return t
	}
	snap := feed.Snapshot()
	if t.State == StateRunning || t.State == StateWaiting {
		t.Phase = snap.Phase
	}
	if snap.InTokens > t.InTokens {
		t.InTokens = snap.InTokens
	}
	if snap.OutTokens > t.OutTokens {
		t.OutTokens = snap.OutTokens
	}
	return t
}

// List returns every task, by id.
func (m *Manager) List() []Task {
	m.mu.Lock()
	jobs := make([]struct {
		t    Task
		feed *ActivityFeed
	}, 0, len(m.jobs))
	for _, j := range m.jobs {
		jobs = append(jobs, struct {
			t    Task
			feed *ActivityFeed
		}{j.Task, j.activity})
	}
	m.mu.Unlock()
	out := make([]Task, len(jobs))
	for i, item := range jobs {
		out[i] = withLiveActivity(item.t, item.feed)
	}
	sort.Slice(out, func(a, b int) bool { return out[a].ID < out[b].ID })
	return out
}

// Get returns the task with id.
func (m *Manager) Get(id int) (Task, bool) {
	m.mu.Lock()
	j, ok := m.jobs[id]
	if !ok {
		m.mu.Unlock()
		return Task{}, false
	}
	t, feed := j.Task, j.activity
	m.mu.Unlock()
	return withLiveActivity(t, feed), true
}

// Activity returns the live/recent activity feed snapshot for subagent id.
func (m *Manager) Activity(id int) (ActivitySnapshot, bool) {
	m.mu.Lock()
	j, ok := m.jobs[id]
	var feed *ActivityFeed
	if ok {
		feed = j.activity
	}
	m.mu.Unlock()
	if !ok || feed == nil {
		return ActivitySnapshot{}, false
	}
	return feed.Snapshot(), true
}

// ActiveForeground returns live foreground subagents ordered by id.
func (m *Manager) ActiveForeground() []Task {
	m.mu.Lock()
	var live []struct {
		t    Task
		feed *ActivityFeed
	}
	for _, j := range m.jobs {
		if j.live() && !j.Background && isSubagentKind(j.Kind) {
			live = append(live, struct {
				t    Task
				feed *ActivityFeed
			}{j.Task, j.activity})
		}
	}
	m.mu.Unlock()
	out := make([]Task, len(live))
	for i, item := range live {
		out[i] = withLiveActivity(item.t, item.feed)
	}
	sort.Slice(out, func(a, b int) bool { return out[a].ID < out[b].ID })
	return out
}

// live reports whether the job has not ended (running, or a researcher
// waiting on an approval).
func (j *job) live() bool { return j.State == StateRunning || j.State == StateWaiting }

// Output reads up to limit bytes of task id's log from offset; offset < 0
// reads the last limit bytes. limit <= 0 means the policy's output limit.
func (m *Manager) Output(id int, offset, limit int) (string, error) {
	t, ok := m.Get(id)
	if !ok {
		return "", ErrUnknown
	}
	if limit <= 0 {
		limit = m.policy.OutputLimit()
	}
	f, err := os.Open(t.LogPath)
	if errors.Is(err, os.ErrNotExist) && isSubagentKind(t.Kind) {
		// A live subagent writes its report only at the end; show its live
		// activity feed while running, or note a missing pre-resume file.
		if t.State == StateRunning || t.State == StateWaiting {
			if snap, ok := m.Activity(id); ok && len(snap.Entries) > 0 {
				text := strings.Join(FormatActivity(t.Started, snap), "\n")
				if len(text) > limit {
					text = lastBytes(text, limit)
				}
				return text, nil
			}
			return fmt.Sprintf("task #%d is still running", id), nil
		}
		return fmt.Sprintf("task #%d finished but its report file is gone", id), nil
	}
	if err != nil {
		return "", err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return "", err
	}
	start := int64(offset)
	if offset < 0 {
		start = max(fi.Size()-int64(limit), 0)
	}
	b, err := io.ReadAll(io.NewSectionReader(f, start, int64(limit)))
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// WaitFinished blocks until task id has logged its finish event and its
// result is held for Deliver (or the task never started). It also returns
// for a task stopped by Stop. It blocks, so it must not run on the chat's
// event loop; tests use it where reading the finish event from the log
// directly is racy: the state flips before the event is written.
func (m *Manager) WaitFinished(id int) {
	m.mu.Lock()
	j, ok := m.jobs[id]
	m.mu.Unlock()
	if ok {
		<-j.done
	}
}

// Stop cancels running task id. It only cancels: it never logs or waits, so
// the chat's event loop may call it; the task's goroutine logs the finish.
func (m *Manager) Stop(id int) error {
	m.mu.Lock()
	j, ok := m.jobs[id]
	if !ok {
		m.mu.Unlock()
		return ErrUnknown
	}
	running, cancel := j.live(), j.cancel
	m.mu.Unlock()
	if !running {
		return fmt.Errorf("task %d is not running", id)
	}
	cancel()
	return nil
}

// StopAll cancels every running task and returns once each has logged its
// finish event. It blocks, so it must not run on the chat's event loop.
func (m *Manager) StopAll() {
	m.mu.Lock()
	var running []*job
	for _, j := range m.jobs {
		if j.live() {
			j.ending = true
			running = append(running, j)
		}
	}
	m.mu.Unlock()
	for _, j := range running {
		j.cancel()
	}
	for _, j := range running {
		<-j.done
	}
}

// Running counts the tasks still running.
func (m *Manager) Running() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.running()
}

// Waiting counts the researchers parked on an approval.
func (m *Manager) Waiting() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, j := range m.jobs {
		if j.State == StateWaiting {
			n++
		}
	}
	return n
}

func (m *Manager) running() int {
	n := 0
	for _, j := range m.jobs {
		if j.live() {
			n++
		}
	}
	return n
}

func (m *Manager) runningBackground() int {
	n := 0
	for _, j := range m.jobs {
		if j.live() && j.Background {
			n++
		}
	}
	return n
}

// taskTainted reports whether task id is a researcher that read untrusted
// content or a shell job that fetched; a task from before a resume knows it
// from its task_finished.
func (m *Manager) taskTainted(id int) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	j, ok := m.jobs[id]
	return ok && j.tainted
}

// ReportHead is the taint head of known task id's report file; "" when the
// task is unknown or its file cannot be read.
func (m *Manager) ReportHead(id int) string {
	m.mu.Lock()
	j, ok := m.jobs[id]
	var path string
	if ok {
		path = j.LogPath
	}
	m.mu.Unlock()
	if !ok {
		return ""
	}
	return readReportHead(path)
}
