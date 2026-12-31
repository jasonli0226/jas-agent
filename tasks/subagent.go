package tasks

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/providers"
)

// Subagent execution modes.
const (
	ModeReadOnly = "read_only"
	ModeEdit     = "edit"
)

// SubagentTokens is a chat subagent's default token budget.
const SubagentTokens = 200_000

// maxSubagentLabel bounds a subagent's label, in runes.
const maxSubagentLabel = 80

// ErrNoSubagents refuses a subagent when no factory is configured.
var ErrNoSubagents = errors.New("subagents are unavailable in this session")

// ProfileSummary describes one delegatable profile for the subagent tool
// description.
type ProfileSummary struct {
	Name        string
	Description string
	ReadOnly    bool
}

// SubagentPolicy supplies optional validation, spawn-time profile gating,
// and profile discovery hooks for the subagent tool.
type SubagentPolicy struct {
	// NoBackground refuses background: true subagents (e.g. jas run --subagents).
	NoBackground bool
	// Check validates (mode, background, profile) before gating or starting.
	// A non-empty return value refuses the call as an error result.
	Check func(mode string, background bool, profile string) string
	// ProfileAsk returns spawn-time approval metadata when delegating to a
	// different profile.
	ProfileAsk func(mode string, profile string) (core.ProfileAsk, bool)
	// Profiles lists delegatable profiles for the subagent tool description.
	Profiles func() []ProfileSummary
}

// SubagentSpec is what the factory receives to build one subagent session.
type SubagentSpec struct {
	ID         int
	Mode       string        // ModeReadOnly | ModeEdit
	Background bool
	Profile    string        // "" = active profile
	EventsPath string        // <Dir>/<n>.events.jsonl
	Activity   *ActivityFeed // bounded live activity ring buffer (wrap child EventLog with Activity.WrapEventLog)
	Waiting    func(bool)    // gate reports an approval prompt opening/closing
}

// Subagent is a started subagent session and how to close it.
type Subagent struct {
	Session *core.Session
	Profile string // resolved profile name when non-default/explicit
	Model   string // resolved model name
	Close   func(status string, code int) error
}

// SubagentRequest starts a foreground or background subagent.
type SubagentRequest struct {
	Prompt     string
	Mode       string // ModeReadOnly (default) | ModeEdit
	Background bool
	Profile    string
	By         string // core.TaskByAgent | "owner"
}

// SubagentResult is the outcome of a foreground subagent run.
type SubagentResult struct {
	Task        Task
	Output      string // formatted result text for the parent's tool_result
	Report      string // raw redacted report text
	Tainted     bool
	GuardDenied int
	InTokens    int
	OutTokens   int
}

// isSubagentKind reports whether kind is a subagent task (including
// historical "research" logs).
func isSubagentKind(kind string) bool {
	return kind == core.TaskKindSubagent || kind == core.TaskKindResearch
}

func normalizeMode(mode string) (string, error) {
	switch mode {
	case "", ModeReadOnly:
		return ModeReadOnly, nil
	case ModeEdit:
		return ModeEdit, nil
	default:
		return "", fmt.Errorf("invalid mode %q: want %q or %q", mode, ModeReadOnly, ModeEdit)
	}
}

// StartBackground starts a read-only background subagent and returns at once.
// It refuses with ErrLimit while MaxRunning background tasks run, and with
// ErrNoSubagents when the manager has no subagent factory.
func (m *Manager) StartBackground(req SubagentRequest) (Task, error) {
	if m.subagent == nil {
		return Task{}, ErrNoSubagents
	}
	mode, err := normalizeMode(req.Mode)
	if err != nil {
		return Task{}, err
	}
	if mode != ModeReadOnly {
		return Task{}, errors.New("background subagents must be read_only")
	}
	j, ctx, err := m.reserveBackground(core.TaskKindSubagent, req.Prompt, subagentLabel(req.Prompt, m.redact), req.By, 0)
	if err != nil {
		return Task{}, err
	}
	j.Mode = mode
	j.Profile = req.Profile
	j.EventsPath = filepath.Join(m.dir, strconv.Itoa(j.ID)+".events.jsonl")
	sub, err := m.openSubagent(j, req.Profile)
	if err == nil {
		m.mu.Lock()
		if sub.Profile != "" {
			j.Profile = sub.Profile
		}
		j.Model = sub.Model
		j.sess = sub.Session
		m.mu.Unlock()
		bg := true
		err = os.MkdirAll(m.dir, 0o700)
		if err == nil {
			err = m.log.Append(core.EvTaskStarted, core.TaskStarted{
				ID: j.ID, Kind: j.Kind, Label: j.Label, By: j.By, Log: j.LogPath,
				Mode: j.Mode, Profile: j.Profile, Model: j.Model, Background: &bg, Events: j.EventsPath,
			})
		}
		if err != nil {
			_ = sub.Close("failed", core.ExitFailure)
		}
	}
	if err != nil {
		m.unreserve(j)
		return Task{}, err
	}
	go m.runBackgroundSubagent(ctx, j, sub)
	return m.snapshot(j), nil
}

// StartForeground runs a subagent synchronously within ctx, returning its
// report directly without counting against MaxRunning or queuing into Deliver.
// Its ID, events log, report file, and StopAll lifecycle stay integrated with m.
func (m *Manager) StartForeground(ctx context.Context, req SubagentRequest) (SubagentResult, error) {
	if m.subagent == nil {
		return SubagentResult{}, ErrNoSubagents
	}
	mode, err := normalizeMode(req.Mode)
	if err != nil {
		return SubagentResult{}, err
	}
	j, childCtx := m.reserveForeground(ctx, core.TaskKindSubagent, req.Prompt, subagentLabel(req.Prompt, m.redact), req.By, mode, req.Profile)
	sub, err := m.openSubagent(j, req.Profile)
	if err == nil {
		m.mu.Lock()
		if sub.Profile != "" {
			j.Profile = sub.Profile
		}
		j.Model = sub.Model
		j.sess = sub.Session
		m.mu.Unlock()
		bg := false
		err = os.MkdirAll(m.dir, 0o700)
		if err == nil {
			err = m.log.Append(core.EvTaskStarted, core.TaskStarted{
				ID: j.ID, Kind: j.Kind, Label: j.Label, By: j.By, Log: j.LogPath,
				Mode: j.Mode, Profile: j.Profile, Model: j.Model, Background: &bg, Events: j.EventsPath,
			})
		}
		if err != nil {
			_ = sub.Close("failed", core.ExitFailure)
		}
	}
	if err != nil {
		m.unreserve(j)
		return SubagentResult{}, err
	}
	return m.runForegroundSubagent(childCtx, j, sub), nil
}

// openSubagent builds j's session through the factory.
func (m *Manager) openSubagent(j *job, profile string) (Subagent, error) {
	if err := os.MkdirAll(m.dir, 0o700); err != nil {
		return Subagent{}, fmt.Errorf("task log: %w", err)
	}
	feed := NewActivityFeed(j.Started, m.now, m.redact)
	m.mu.Lock()
	j.activity = feed
	m.mu.Unlock()
	sub, err := m.subagent(SubagentSpec{
		ID:         j.ID,
		Mode:       j.Mode,
		Background: j.Background,
		Profile:    profile,
		EventsPath: j.EventsPath,
		Activity:   feed,
		Waiting:    func(w bool) { m.setWaiting(j, w) },
	})
	if err != nil {
		return Subagent{}, fmt.Errorf("subagent: %w", err)
	}
	return sub, nil
}

// setWaiting moves a live subagent between running and waiting; once it has
// ended it does nothing.
func (m *Manager) setWaiting(j *job, waiting bool) {
	m.mu.Lock()
	var feed *ActivityFeed
	switch {
	case waiting && j.State == StateRunning:
		j.State = StateWaiting
		feed = j.activity
	case !waiting && j.State == StateWaiting:
		j.State = StateRunning
		feed = j.activity
	}
	m.mu.Unlock()
	if feed != nil {
		feed.SetWaiting(waiting)
	}
}

// Steer queues text for running subagent id (foreground or background); it
// reaches the model after its next tool results. It never blocks.
func (m *Manager) Steer(id int, text string) error {
	m.mu.Lock()
	j, ok := m.jobs[id]
	if !ok {
		m.mu.Unlock()
		return ErrUnknown
	}
	kind, sess, live := j.Kind, j.sess, j.live()
	m.mu.Unlock()
	if !isSubagentKind(kind) || sess == nil || !live {
		return fmt.Errorf("task %d is not a running subagent", id)
	}
	sess.Steer(text)
	return nil
}

// subagentLabel is the first non-empty line of prompt, redacted and cut.
func subagentLabel(prompt string, redact func(string) string) string {
	for _, line := range strings.Split(prompt, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		line = redact(line)
		if utf8.RuneCountInString(line) > maxSubagentLabel {
			line = string([]rune(line)[:maxSubagentLabel])
		}
		return line
	}
	return ""
}

// executeSubagent runs sub to completion, writes its report file, and updates
// j's final state. It returns the finished Task snapshot and metadata.
func (m *Manager) executeSubagent(ctx context.Context, j *job, sub Subagent) (Task, core.TaskFinished, string, int) {
	res, sendErr := sub.Session.Send(ctx, j.command)
	state, reason, stopReason, outcome := subagentState(ctx, res, sendErr)
	report := res.Final
	if report == "" {
		report = lastAssistantText(sub.Session.Messages())
	}
	tainted := subagentTainted(sub)
	guardDenied := subagentGuardDenials(sub)
	// Before the report file exists: task_output reads it without checking
	// the task's state, so the taint must already be visible.
	m.mu.Lock()
	j.tainted = tainted
	m.mu.Unlock()
	_ = sub.Close(res.Status, res.Code)
	j.cancel()
	report = m.redact(report)
	writeErr := os.WriteFile(j.LogPath, []byte(report), 0o600)

	t := m.snapshot(j)
	t.State, t.StopReason, t.Outcome, t.Ended = state, m.stopReason(j, stopReason), outcome, m.now()
	text := subagentResultText(t, reason, report, guardDenied, writeErr, tainted, m.policy.OutputLimit(), m.redact)
	m.mu.Lock()
	j.State, j.Ended = t.State, t.Ended
	j.StopReason, j.Outcome = t.StopReason, t.Outcome
	j.InTokens, j.OutTokens = res.Usage.PromptTokens, res.Usage.CompletionTokens
	m.mu.Unlock()
	fin := core.TaskFinished{
		ID: t.ID, Kind: t.Kind, State: string(t.State), Reason: reason,
		StopReason: t.StopReason, Outcome: t.Outcome,
		DurationMS: t.Ended.Sub(t.Started).Milliseconds(),
		InTokens:   res.Usage.PromptTokens, OutTokens: res.Usage.CompletionTokens,
		Result: text, Tainted: tainted,
	}
	return t, fin, report, guardDenied
}

// runBackgroundSubagent runs a background subagent, logs task_finished, and
// holds the result for Deliver.
func (m *Manager) runBackgroundSubagent(ctx context.Context, j *job, sub Subagent) {
	defer close(j.done)
	_, fin, report, _ := m.executeSubagent(ctx, j, sub)
	m.finish(fin, fin.Tainted, report)
}

// runForegroundSubagent runs a foreground subagent, logs task_finished
// directly (never queuing into m.held), and propagates taint to the parent.
func (m *Manager) runForegroundSubagent(ctx context.Context, j *job, sub Subagent) SubagentResult {
	defer close(j.done)
	t, fin, report, guardDenied := m.executeSubagent(ctx, j, sub)
	_ = m.log.Append(core.EvTaskFinished, fin)
	if fin.Tainted && m.Taint != nil {
		m.Taint(core.UntrustedHead{Source: core.ReportSource, Text: reportHead(report)}, false)
	}
	return SubagentResult{
		Task:        t,
		Output:      fin.Result,
		Report:      report,
		Tainted:     fin.Tainted,
		GuardDenied: guardDenied,
		InTokens:    fin.InTokens,
		OutTokens:   fin.OutTokens,
	}
}

func subagentExec(sub Subagent) *core.Executor {
	if sub.Session == nil {
		return nil
	}
	return sub.Session.Executor()
}

// subagentTainted reports whether sub's session read untrusted content. It
// must run before the session closes and before any later prompt could clear it.
func subagentTainted(sub Subagent) bool {
	ex := subagentExec(sub)
	return ex != nil && ex.Tainted()
}

// subagentGuardDenials counts the calls the guard denied in sub's session;
// like subagentTainted it must run before the session closes.
func subagentGuardDenials(sub Subagent) int {
	if ex := subagentExec(sub); ex != nil {
		return ex.GuardDenials()
	}
	return 0
}

// subagentState maps a subagent's turn to a task state, failure reason,
// stop reason and outcome.
func subagentState(ctx context.Context, res core.TurnResult, err error) (State, string, string, string) {
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return StateTimedOut, "", StopTimeout, core.OutcomeFailed
	case ctx.Err() != nil:
		return StateStopped, "", StopStopped, core.OutcomeUnconfirmed
	case err != nil:
		return StateFailed, "event log", "", core.OutcomeFailed
	case res.Status == "ok":
		return StateDone, "", "", core.OutcomeDone
	default:
		return StateFailed, res.Reason, "", core.OutcomeFailed
	}
}

// lastAssistantText is the text of the last assistant message that has any.
func lastAssistantText(msgs []providers.Message) string {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role != providers.RoleAssistant {
			continue
		}
		var parts []string
		for _, b := range msgs[i].Content {
			if b.Type == providers.BlockText && strings.TrimSpace(b.Text) != "" {
				parts = append(parts, b.Text)
			}
		}
		if len(parts) > 0 {
			return strings.Join(parts, "\n")
		}
	}
	return ""
}
