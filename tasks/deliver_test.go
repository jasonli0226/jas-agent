//go:build unix

package tasks

import (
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
	mu    sync.Mutex
	heads []core.UntrustedHead
}

func (h *hookLog) taint(u core.UntrustedHead) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.heads = append(h.heads, u)
}

func (h *hookLog) got() []core.UntrustedHead {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]core.UntrustedHead(nil), h.heads...)
}

func TestDeliver_TaintedReportCallsHook(t *testing.T) {
	m, log := researchManager(t, taintedFactory("REPORT: leak", true))
	hook := &hookLog{}
	m.Taint = hook.taint
	_, err := m.StartResearch("look", "agent")
	assert.NoErr(t, err)
	waitIdle(t, m, 5*time.Second)
	m.WaitFinished(1)

	text, _ := m.Deliver("message")
	heads := hook.got()
	assert.Eq(t, len(heads), 1)
	assert.Eq(t, heads[0].Source, "research report")
	assert.Eq(t, heads[0].Host, "")
	assert.Contains(t, heads[0].Text, "REPORT: leak")
	assert.Contains(t, text, "REPORT: leak")
	ev := log.of(core.EvTaskDelivered)[0].(core.TaskDelivered)
	assert.Eq(t, ev.Tainted, true)
}

func TestDeliver_HeadCappedAt4096(t *testing.T) {
	m, _ := researchManager(t, taintedFactory(strings.Repeat("x", 6000), true))
	hook := &hookLog{}
	m.Taint = hook.taint
	_, err := m.StartResearch("look", "agent")
	assert.NoErr(t, err)
	waitIdle(t, m, 5*time.Second)
	m.WaitFinished(1)
	m.Deliver("inject")
	assert.Eq(t, len(hook.got()[0].Text), 4096)
}

func TestDeliver_CleanReportNoHook(t *testing.T) {
	m, log := researchManager(t, taintedFactory("REPORT: fine", false))
	hook := &hookLog{}
	m.Taint = hook.taint
	_, err := m.StartResearch("look", "agent")
	assert.NoErr(t, err)
	waitIdle(t, m, 5*time.Second)
	m.WaitFinished(1)

	m.Deliver("message")
	assert.Eq(t, len(hook.got()), 0)
	ev := log.of(core.EvTaskDelivered)[0].(core.TaskDelivered)
	assert.Eq(t, ev.Tainted, false)
}

func TestDeliver_TaintedWithoutHookIsSafe(t *testing.T) {
	m, _ := researchManager(t, taintedFactory("r", true))
	_, err := m.StartResearch("look", "agent")
	assert.NoErr(t, err)
	waitIdle(t, m, 5*time.Second)
	m.WaitFinished(1)
	text, _ := m.Deliver("message")
	assert.Contains(t, text, "r")
}
