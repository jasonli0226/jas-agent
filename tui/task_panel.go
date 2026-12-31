package tui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/tasks"
)

const (
	taskPanelMaxCap = 18
	taskPanelMinCap = 4
	defaultPrompt   = "› "
)

// toggleTaskPanel opens or closes the inline Ctrl+T task/subagent panel.
func (m *Model) toggleTaskPanel() tea.Cmd {
	if m.taskPanel {
		m.taskPanel = false
		m.taskInspectID = 0
		m.taskInspectOff = 0
		m.taskInspectTail = false
		if m.steerTaskID != 0 {
			m.exitSteer()
			return m.openPrompts()
		}
		return nil
	}
	m.taskPanel = true
	m.taskPanelCursor = 0
	m.taskInspectID = 0
	m.taskInspectOff = 0
	m.taskInspectTail = true
	return m.armTick()
}

// taskPanelMaxRows bounds the Ctrl+T live-region panel to min(height/2, 18),
// matching Ctrl+O's inline live-region cap.
func (m *Model) taskPanelMaxRows() int {
	if m.height <= 0 {
		return taskPanelMaxCap
	}
	return max(min(m.height/2, taskPanelMaxCap), taskPanelMinCap)
}

// taskPanelList returns all tasks newest first so cursor 0 highlights the
// newest task/subagent.
func (m *Model) taskPanelList() []tasks.Task {
	tk := m.liveTasks()
	if tk == nil {
		return nil
	}
	list := tk.List()
	slices.Reverse(list)
	return list
}

// taskPanelView renders the inline Ctrl+T live-region panel in either Task
// list mode or Process inspector mode.
func (m *Model) taskPanelView() string {
	if !m.taskPanel {
		return ""
	}
	if m.liveTasks() == nil {
		return dimStyle.Render(tasksOffHint + "  (Ctrl+T collapse)")
	}
	if m.taskInspectID > 0 {
		return m.taskProcessView()
	}
	return m.taskListView()
}

func (m *Model) taskListView() string {
	list := m.taskPanelList()
	if len(list) == 0 {
		return dimStyle.Render("no background tasks  (Ctrl+T collapse)")
	}
	cursor := min(max(m.taskPanelCursor, 0), len(list)-1)
	header := fmt.Sprintf("▸ tasks & subagents (%d)  [↑↓ select · Enter inspect · s steer · x stop · Ctrl+T close]", len(list))
	bodyCap := max(m.taskPanelMaxRows()-1, 1)

	start := 0
	if len(list) > bodyCap && cursor >= bodyCap {
		start = cursor - bodyCap + 1
	}
	end := min(start+bodyCap, len(list))
	visible := list[start:end]

	lines := make([]string, 0, len(visible)+1)
	lines = append(lines, m.renderPanelLine(header, true))
	for i, t := range visible {
		idx := start + i
		prefix := "  "
		if idx == cursor {
			prefix = "> "
		}
		row := prefix + m.formatPanelTaskRow(t)
		lines = append(lines, m.renderPanelLine(row, idx != cursor))
	}
	return strings.Join(lines, "\n")
}

func (m *Model) formatPanelTaskRow(t tasks.Task) string {
	kind := t.Kind + subagentInlineTag(t)
	state := strings.ReplaceAll(string(t.State), "_", " ")
	if t.State == tasks.StateFailed && t.ExitCode != nil {
		state += fmt.Sprintf(" exit %d", *t.ExitCode)
	}
	detail := t.Label
	if isSubagentKind(t.Kind) && (t.State == tasks.StateRunning || t.State == tasks.StateWaiting) && t.Phase != "" {
		detail = t.Phase
	}
	var parts []string
	parts = append(parts, fmt.Sprintf("#%d %s", t.ID, kind), state)
	if detail != "" {
		parts = append(parts, m.clean(detail))
	}
	if dur := taskElapsed(t, m.o.Now()); dur != "" {
		parts = append(parts, dur)
	}
	if tok := t.InTokens + t.OutTokens; tok > 0 {
		parts = append(parts, formatTokens(tok)+" tok")
	}
	return strings.Join(parts, "  ")
}

func (m *Model) taskProcessView() string {
	tk := m.liveTasks()
	t, ok := tk.Get(m.taskInspectID)
	if !ok {
		return m.taskListView()
	}
	kind := t.Kind + subagentInlineTag(t)
	state := strings.ReplaceAll(string(t.State), "_", " ")
	headParts := []string{fmt.Sprintf("▸ #%d %s", t.ID, kind), state}
	if dur := taskElapsed(t, m.o.Now()); dur != "" {
		headParts = append(headParts, dur)
	}
	if tok := t.InTokens + t.OutTokens; tok > 0 {
		headParts = append(headParts, formatTokens(tok)+" tok")
	}
	header := strings.Join(headParts, " · ") + "  [Tab switch · s steer · x stop · Esc list]"

	rawLines := m.inspectLines(t)
	bodyCap := max(m.taskPanelMaxRows()-1, 2)
	maxOff := max(len(rawLines)-bodyCap, 0)
	off := m.taskInspectOff
	if m.taskInspectTail || off > maxOff {
		off = maxOff
	}
	if off < 0 {
		off = 0
	}
	end := min(off+bodyCap, len(rawLines))
	out := make([]string, 0, end-off+1)
	out = append(out, m.renderPanelLine(header, true))
	for _, l := range rawLines[off:end] {
		out = append(out, m.renderPanelLine("  "+l, true))
	}
	return strings.Join(out, "\n")
}

func (m *Model) inspectLines(t tasks.Task) []string {
	tk := m.liveTasks()
	if tk == nil {
		return []string{"(unavailable)"}
	}
	if isSubagentKind(t.Kind) {
		if snap, ok := tk.Activity(t.ID); ok && len(snap.Entries) > 0 {
			return tasks.FormatActivity(t.Started, snap)
		}
		if t.State != tasks.StateRunning && t.State != tasks.StateWaiting {
			if out, err := tk.Output(t.ID, 0, core.DefaultMaxOutput); err == nil && strings.TrimSpace(out) != "" {
				return splitSanitizedLines(m.o.Redact(out))
			}
		}
		if t.State == tasks.StateRunning || t.State == tasks.StateWaiting {
			return []string{"(waiting for activity…)"}
		}
		return []string{"(no output)"}
	}
	out, err := tk.Output(t.ID, -1, core.DefaultMaxOutput)
	if err != nil {
		return []string{m.clean(err.Error())}
	}
	if strings.TrimSpace(out) == "" {
		return []string{"(no output yet)"}
	}
	return splitSanitizedLines(m.o.Redact(out))
}

func splitSanitizedLines(s string) []string {
	s = strings.TrimRight(s, "\n")
	raw := strings.Split(s, "\n")
	out := make([]string, len(raw))
	for i, line := range raw {
		out[i] = core.Sanitize(line)
	}
	return out
}

func (m *Model) renderPanelLine(s string, dim bool) string {
	s = core.SanitizeLine(s)
	if m.width > 0 {
		s = ansi.Truncate(s, m.width, "…")
	}
	if dim {
		return dimStyle.Render(s)
	}
	return s
}

func subagentInlineTag(t tasks.Task) string {
	if t.Kind != core.TaskKindSubagent {
		return ""
	}
	var parts []string
	if t.Mode != "" {
		parts = append(parts, core.Sanitize(t.Mode))
	}
	if t.Profile != "" {
		parts = append(parts, core.Sanitize(t.Profile))
	}
	if len(parts) == 0 {
		return ""
	}
	return " (" + strings.Join(parts, " · ") + ")"
}

func taskElapsed(t tasks.Task, now time.Time) string {
	if t.Started.IsZero() {
		return ""
	}
	end := t.Ended
	if end.IsZero() {
		end = now
	}
	return formatElapsed(end.Sub(t.Started))
}

// onTaskPanelKey handles Ctrl+T panel navigation when the panel is open and no
// higher-priority modal (approval, ask, picker, delivery, steer) holds input.
func (m *Model) onTaskPanelKey(msg tea.KeyPressMsg) (bool, tea.Cmd) {
	if !m.taskPanel || m.approval != nil || m.ask != nil || m.picker != nil || m.deliver != nil || m.steerTaskID != 0 {
		return false, nil
	}
	k := msg.String()
	if k == "esc" {
		if m.taskInspectID > 0 {
			m.taskInspectID = 0
			m.taskInspectOff = 0
			m.taskInspectTail = true
			return true, nil
		}
		m.taskPanel = false
		m.taskInspectOff = 0
		m.taskInspectTail = false
		return true, nil
	}
	// Once the user starts typing a chat draft, let ordinary keys reach m.input.
	if m.input.Value() != "" {
		return false, nil
	}
	list := m.taskPanelList()
	if len(list) == 0 {
		return false, nil
	}
	if m.taskInspectID > 0 {
		return m.onTaskProcessKey(k, list)
	}
	return m.onTaskListKey(k, list)
}

func (m *Model) onTaskListKey(k string, list []tasks.Task) (bool, tea.Cmd) {
	m.taskPanelCursor = min(max(m.taskPanelCursor, 0), len(list)-1)
	selected := list[m.taskPanelCursor]
	switch k {
	case "up":
		if m.taskPanelCursor > 0 {
			m.taskPanelCursor--
		}
		return true, nil
	case "down":
		if m.taskPanelCursor < len(list)-1 {
			m.taskPanelCursor++
		}
		return true, nil
	case "enter":
		m.taskInspectID = selected.ID
		m.taskInspectOff = 0
		m.taskInspectTail = true
		return true, m.armTick()
	case "s":
		return true, m.enterSteer(selected.ID)
	case "x":
		return true, m.stopPanelTask(selected.ID)
	}
	return false, nil
}

func (m *Model) onTaskProcessKey(k string, list []tasks.Task) (bool, tea.Cmd) {
	switch k {
	case "tab", "]":
		m.switchInspectTask(list, 1)
		return true, nil
	case "[":
		m.switchInspectTask(list, -1)
		return true, nil
	case "s":
		return true, m.enterSteer(m.taskInspectID)
	case "x":
		return true, m.stopPanelTask(m.taskInspectID)
	case "up", "down", "pgup", "pgdown":
		m.scrollTaskProcess(k)
		return true, nil
	}
	return false, nil
}

func (m *Model) switchInspectTask(list []tasks.Task, delta int) {
	idx := 0
	for i, t := range list {
		if t.ID == m.taskInspectID {
			idx = i
			break
		}
	}
	next := (idx + delta + len(list)) % len(list)
	m.taskInspectID = list[next].ID
	m.taskPanelCursor = next
	m.taskInspectOff = 0
	m.taskInspectTail = true
}

func (m *Model) scrollTaskProcess(k string) {
	tk := m.liveTasks()
	if tk == nil {
		return
	}
	t, ok := tk.Get(m.taskInspectID)
	if !ok {
		return
	}
	lines := m.inspectLines(t)
	bodyCap := max(m.taskPanelMaxRows()-1, 2)
	maxOff := max(len(lines)-bodyCap, 0)
	if m.taskInspectTail {
		m.taskInspectOff = maxOff
	}
	switch k {
	case "up":
		if m.taskInspectOff > 0 {
			m.taskInspectOff--
		}
		m.taskInspectTail = false
	case "pgup":
		m.taskInspectOff = max(m.taskInspectOff-bodyCap, 0)
		m.taskInspectTail = false
	case "down":
		m.taskInspectOff = min(m.taskInspectOff+1, maxOff)
		if m.taskInspectOff >= maxOff {
			m.taskInspectTail = true
		}
	case "pgdown":
		m.taskInspectOff = min(m.taskInspectOff+bodyCap, maxOff)
		if m.taskInspectOff >= maxOff {
			m.taskInspectTail = true
		}
	}
}

func (m *Model) stopPanelTask(id int) tea.Cmd {
	tk := m.liveTasks()
	if tk == nil {
		return nil
	}
	// Stop only cancels: never appends to the session log from Update.
	if err := tk.Stop(id); err != nil {
		m.hint = m.clean(err.Error())
		return nil
	}
	m.hint = fmt.Sprintf("stopping task #%d", id)
	return nil
}

// enterSteer enters inline steer mode for running subagent id, stashing any
// existing chat draft in m.stash.
func (m *Model) enterSteer(id int) tea.Cmd {
	tk := m.liveTasks()
	if tk == nil {
		m.hint = tasksOffHint
		return nil
	}
	t, ok := tk.Get(id)
	if !ok || !isSubagentKind(t.Kind) || (t.State != tasks.StateRunning && t.State != tasks.StateWaiting) {
		m.hint = "only running subagents can be steered"
		return nil
	}
	m.stashInput()
	m.steerTaskID = id
	m.input.Prompt = fmt.Sprintf("steer #%d> ", id)
	return nil
}

// exitSteer leaves steer mode and restores the stashed chat draft.
func (m *Model) exitSteer() {
	m.steerTaskID = 0
	m.input.Prompt = defaultPrompt
	m.input.Reset()
	m.restoreInput()
}

// cancelSteerForPrompt yields m.input to a higher-priority approval or ask
// prompt while preserving the user's original stashed draft in m.stash.
func (m *Model) cancelSteerForPrompt() {
	if m.steerTaskID == 0 {
		return
	}
	m.steerTaskID = 0
	m.input.Prompt = defaultPrompt
	m.input.Reset()
}

func (m *Model) submitSteer() tea.Cmd {
	id := m.steerTaskID
	text := strings.TrimSpace(m.submitText())
	m.exitSteer()
	open := m.openPrompts()
	if text == "" {
		return open
	}
	tk := m.liveTasks()
	if tk == nil {
		return tea.Batch(m.notice(tasksOffHint), open)
	}
	// Steer is non-blocking and never writes to the session log.
	if err := tk.Steer(id, text); err != nil {
		return tea.Batch(m.print(errStyle.Render(m.clean(err.Error()))), open)
	}
	m.hint = fmt.Sprintf("steered subagent #%d", id)
	return open
}
