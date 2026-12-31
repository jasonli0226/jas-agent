//go:build unix

package tasks

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/internal/assert"
	"github.com/jasonli0226/jas-agent/providers/fake"
)

// taintedFactory is a researcher whose executor read untrusted content, as
// after a web_fetch the guard flagged. Sticky, as cmd/jas builds them: a
// prompt must not clear the taint before the manager reads it.
func taintedFactory(report string, tainted bool) *factory {
	return &factory{
		prov: &fake.Provider{Turns: []fake.Turn{{Text: report}}},
		opts: func(c *core.SessionConfig) {
			c.TaintSticky = true
			if tainted {
				c.Exec.Taint(core.UntrustedHead{Source: "web_fetch", Host: "example.com", Text: "page"})
			}
		},
	}
}

type hookLog struct {
	mu      sync.Mutex
	heads   []core.UntrustedHead
	carried []bool
}

func (h *hookLog) taint(u core.UntrustedHead, carried bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.heads = append(h.heads, u)
	h.carried = append(h.carried, carried)
}

func (h *hookLog) carriedAll() []bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]bool(nil), h.carried...)
}

func (h *hookLog) got() []core.UntrustedHead {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]core.UntrustedHead(nil), h.heads...)
}

func TestDeliver_TaintedReportCallsHook(t *testing.T) {
	m, log := subagentManager(t, taintedFactory("REPORT: leak", true))
	hook := &hookLog{}
	m.Taint = hook.taint
	_, err := m.StartBackground(SubagentRequest{Prompt: "look", Background: true, By: "agent"})
	assert.NoErr(t, err)
	waitIdle(t, m, 5*time.Second)
	m.WaitFinished(1)

	text, _ := m.Deliver(core.ViaMessage)
	heads := hook.got()
	assert.Eq(t, len(heads), 1)
	assert.Eq(t, fmt.Sprint(hook.carriedAll()), "[true]")
	assert.Eq(t, heads[0].Source, "research report")
	assert.Eq(t, heads[0].Host, "")
	assert.Contains(t, heads[0].Text, "REPORT: leak")
	assert.Contains(t, text, "REPORT: leak")
	ev := log.of(core.EvTaskDelivered)[0].(core.TaskDelivered)
	assert.Eq(t, ev.Tainted, true)
	assert.Eq(t, finished(t, log, 0).Tainted, true)
}

func TestDeliver_HeadCappedAt4096(t *testing.T) {
	m, _ := subagentManager(t, taintedFactory(strings.Repeat("x", 6000), true))
	hook := &hookLog{}
	m.Taint = hook.taint
	_, err := m.StartBackground(SubagentRequest{Prompt: "look", Background: true, By: "agent"})
	assert.NoErr(t, err)
	waitIdle(t, m, 5*time.Second)
	m.WaitFinished(1)
	m.Deliver(core.ViaInject)
	assert.Eq(t, len(hook.got()[0].Text), 4096)
	assert.Eq(t, fmt.Sprint(hook.carriedAll()), "[false]") // seen mid-turn: the next prompt vouches as usual
}

func TestDeliver_CleanReportNoHook(t *testing.T) {
	m, log := subagentManager(t, taintedFactory("REPORT: fine", false))
	hook := &hookLog{}
	m.Taint = hook.taint
	_, err := m.StartBackground(SubagentRequest{Prompt: "look", Background: true, By: "agent"})
	assert.NoErr(t, err)
	waitIdle(t, m, 5*time.Second)
	m.WaitFinished(1)

	m.Deliver("message")
	assert.Eq(t, len(hook.got()), 0)
	ev := log.of(core.EvTaskDelivered)[0].(core.TaskDelivered)
	assert.Eq(t, ev.Tainted, false)
	assert.Eq(t, finished(t, log, 0).Tainted, false)
}

func TestDeliver_TaintedWithoutHookIsSafe(t *testing.T) {
	m, _ := subagentManager(t, taintedFactory("r", true))
	_, err := m.StartBackground(SubagentRequest{Prompt: "look", Background: true, By: "agent"})
	assert.NoErr(t, err)
	waitIdle(t, m, 5*time.Second)
	m.WaitFinished(1)
	text, _ := m.Deliver("message")
	assert.Contains(t, text, "r")
}

// task_output reads the report file without checking the task's state, so
// the taint must be visible before the file is written: by the time the
// researcher closes, the file does not exist yet and the taint is set.
func TestResearch_TaintVisibleBeforeReportFileExists(t *testing.T) {
	f := taintedFactory("REPORT", true)
	var m *Manager
	var fileAtClose, taintAtClose = true, false
	inner := f.build
	m, _ = newManager(t, func(c *Config) {
		c.Subagent = func(spec SubagentSpec) (Subagent, error) {
			r, err := inner(spec)
			if err != nil {
				return r, err
			}
			real := r.Close
			r.Close = func(status string, code int) error {
				_, statErr := os.Stat(filepath.Join(filepath.Dir(spec.EventsPath), "1.md"))
				fileAtClose = statErr == nil
				taintAtClose = m.taskTainted(1)
				return real(status, code)
			}
			return r, nil
		}
	})
	_, err := m.StartBackground(SubagentRequest{Prompt: "look", Background: true, By: "agent"})
	assert.NoErr(t, err)
	waitIdle(t, m, 5*time.Second)
	assert.Eq(t, fileAtClose, false)
	assert.Eq(t, taintAtClose, true)
}

// heldTaintedManager is a resumed session whose researcher #2 finished
// tainted and was never delivered; report, when non-nil, is its report file.
func heldTaintedManager(t *testing.T, report *string) (*Manager, *memLog, *hookLog) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "2.md")
	if report != nil {
		assert.NoErr(t, os.WriteFile(path, []byte(*report), 0o600))
	}
	m, log := newManager(t, func(c *Config) {
		c.NextID = 3
		c.Pending = []core.PendingTask{{ID: 2, Text: "r", Tainted: true}}
		c.Known = []core.TaskEvent{
			{Type: core.EvTaskStarted, ID: 2, Kind: "research", Label: "look", By: "agent", Log: path},
			{Type: core.EvTaskFinished, ID: 2, Kind: "research", State: "done", Outcome: "done", Tainted: true},
		}
	})
	hook := &hookLog{}
	m.Taint = hook.taint
	return m, log, hook
}

func TestManager_HeldTaintedReportTaintsOnDeliver(t *testing.T) {
	report := "page says hi"
	m, log, hook := heldTaintedManager(t, &report)
	m.Deliver("inject")
	assert.Eq(t, len(hook.got()), 1)
	assert.Eq(t, hook.got()[0], core.UntrustedHead{Source: core.ReportSource, Text: "page says hi"})
	ev := log.of(core.EvTaskDelivered)[0].(core.TaskDelivered)
	assert.Eq(t, ev.Tainted, true)
}

// A missing report file must not untaint the delivery: fail closed.
func TestManager_HeldTaintedMissingFileStillTaints(t *testing.T) {
	m, log, hook := heldTaintedManager(t, nil)
	m.Deliver("inject")
	assert.Eq(t, len(hook.got()), 1)
	assert.Eq(t, hook.got()[0], core.UntrustedHead{Source: core.ReportSource, Text: ""})
	ev := log.of(core.EvTaskDelivered)[0].(core.TaskDelivered)
	assert.Eq(t, ev.Tainted, true)
}

func TestManager_ReportHead(t *testing.T) {
	report := "page says hi"
	m, _, _ := heldTaintedManager(t, &report)
	assert.Eq(t, m.ReportHead(2), "page says hi")
	assert.Eq(t, m.ReportHead(9), "")
	assert.Eq(t, readReportHead(filepath.Join(t.TempDir(), "gone.md")), "")
}
