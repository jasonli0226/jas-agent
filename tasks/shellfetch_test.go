//go:build unix

package tasks

import (
	"fmt"
	"os/exec"
	"testing"
	"time"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/internal/assert"
)

// Port 9 (discard) refuses at once on loopback, so curl fails fast offline.
const fetchCmd = "curl -s --max-time 1 http://127.0.0.1:9/; echo out"

func needCurl(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("curl not on PATH")
	}
}

func runShellJob(t *testing.T, m *Manager, cmd string) {
	t.Helper()
	_, err := m.StartShell(cmd, 10*time.Second, "agent")
	assert.NoErr(t, err)
	waitIdle(t, m, 10*time.Second)
	m.WaitFinished(1)
}

func TestManager_ShellFetchTaintsOnDeliver(t *testing.T) {
	needCurl(t)
	m, log := newManager(t)
	m.ShellFetchTaints = true
	hook := &hookLog{}
	m.Taint = hook.taint
	runShellJob(t, m, fetchCmd)
	assert.Eq(t, finished(t, log, 0).Tainted, true)

	m.Deliver(core.ViaMessage)
	heads := hook.got()
	assert.Eq(t, len(heads), 1)
	assert.Eq(t, heads[0].Source, core.ReportSource)
	assert.Contains(t, heads[0].Text, "out")
	assert.Eq(t, fmt.Sprint(hook.carriedAll()), "[true]")
	assert.Eq(t, log.of(core.EvTaskDelivered)[0].(core.TaskDelivered).Tainted, true)
}

func TestManager_ShellFetchNoTaintWithoutFlag(t *testing.T) {
	needCurl(t)
	m, log := newManager(t)
	hook := &hookLog{}
	m.Taint = hook.taint
	runShellJob(t, m, fetchCmd)
	assert.Eq(t, finished(t, log, 0).Tainted, false)
	m.Deliver(core.ViaMessage)
	assert.Eq(t, len(hook.got()), 0)
}

func TestManager_ShellNoFetchNoTaint(t *testing.T) {
	m, log := newManager(t)
	m.ShellFetchTaints = true
	runShellJob(t, m, "echo out")
	assert.Eq(t, finished(t, log, 0).Tainted, false)
}

func TestTaskOutput_TaintsFetchingShellJob(t *testing.T) {
	needCurl(t)
	m, _ := newManager(t)
	m.ShellFetchTaints = true
	hook := &hookLog{}
	m.Taint = hook.taint
	runShellJob(t, m, fetchCmd)
	callTool(t, m, "task_output", `{"id":1}`)
	assert.Eq(t, len(hook.got()), 1)
}
