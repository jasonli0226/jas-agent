package tui

import (
	"fmt"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// spinnerFrames are the braille frames the loader cycles through while a
// run is active.
var spinnerFrames = []rune("⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏")

// spinnerInterval is how long one loader frame stays on screen.
const spinnerInterval = 130 * time.Millisecond

// tickMsg advances the loader one frame.
type tickMsg struct{}

// armTick arms the next loader frame while a run is active, at most one
// timer at a time (tickMsg clears tickPending again).
func (m *Model) armTick() tea.Cmd {
	if m.tickPend || !m.animating() {
		return nil
	}
	m.tickPend = true
	return tea.Tick(spinnerInterval, func(time.Time) tea.Msg { return tickMsg{} })
}

// onTick advances the loader frame and re-arms the next one while the run
// is still active; the loader freezes (and hides) once it ends.
func (m *Model) onTick() tea.Cmd {
	m.tickPend = false
	if !m.animating() {
		return nil
	}
	m.frame = (m.frame + 1) % len(spinnerFrames)
	m.refreshBranch()
	return m.armTick()
}

// animating reports whether the loader spins: a run is active.
func (m *Model) animating() bool { return m.running() }

// branchRefresh is how often a running chat re-reads the git branch, so a
// `git switch` mid-run shows without waiting for the run to end.
const branchRefresh = 2 * time.Second

func (m *Model) refreshBranch() {
	now := m.o.Now()
	if now.Sub(m.branchAt) < branchRefresh {
		return
	}
	m.branch, m.branchAt = gitBranch(m.o.Root), now
}

// loader is the dim line above the input while a run is active: a braille
// spinner, what the run is doing (the running tool call, else working or
// thinking), how long it has been running, and the
// prompt tokens it has sent so far, once there are any. Empty when idle.
func (m *Model) loader() string {
	if !m.running() {
		return ""
	}
	what := "working…"
	if m.tr.thinking {
		what = "thinking…"
	}
	if call := m.tr.RunningCall(); call != "" {
		what = call + " ·"
	}
	line := fmt.Sprintf("%c %s %s", spinnerFrames[m.frame], what, formatElapsed(m.o.Now().Sub(m.run.started)))
	if sent := m.usage.in - m.run.inAt; sent > 0 {
		line += " · ↑" + formatTokens(sent)
	}
	if m.width > 0 {
		line = ansi.Truncate(line, m.width, "…")
	}
	return dimStyle.Render(line)
}

// formatElapsed shortens a run duration for the loader: "3s", "1m 05s".
// Sub-second values round down to 0s; negative durations clamp to 0.
func formatElapsed(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	secs := int(d / time.Second)
	if secs < 60 {
		return fmt.Sprintf("%ds", secs)
	}
	return fmt.Sprintf("%dm %02ds", secs/60, secs%60)
}
