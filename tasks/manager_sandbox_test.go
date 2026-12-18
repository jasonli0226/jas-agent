//go:build unix

package tasks

import (
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/jasonli0226/jas-agent/internal/assert"
)

// fakeSandbox swaps the command for one that prints "wrapped" and exits 1;
// WallNote returns note when the output shows the wrapped run.
type fakeSandbox struct{ note, scan string }

func (f fakeSandbox) Wrap(cmd *exec.Cmd) error {
	sh, err := exec.LookPath("sh")
	if err != nil {
		return err
	}
	cmd.Path = sh
	cmd.Args = []string{"sh", "-c", "echo wrapped; exit 1"}
	return nil
}

func (f fakeSandbox) ScanNote() string { return f.scan }

func (fakeSandbox) Env(env []string) []string { return env }

func (f fakeSandbox) WallNote(out string) string {
	if strings.Contains(out, "wrapped") {
		return f.note
	}
	return ""
}

func TestTaskShell_UsesPolicySandbox(t *testing.T) {
	m, log := newManager(t, func(c *Config) { c.Policy.Sandbox = fakeSandbox{note: "WALL"} })
	_, err := m.StartShell("echo plain", 0, "agent")
	assert.NoErr(t, err)
	waitIdle(t, m, 5*time.Second)
	fin := finished(t, log, 0)
	assert.Contains(t, fin.Result, "```\nwrapped\n```")
	assert.Contains(t, fin.Result, "[WALL]")
	assert.Eq(t, *fin.ExitCode, 1)
}

func TestTaskShell_NoWallNoteWhenSandboxOff(t *testing.T) {
	m, log := newManager(t)
	_, err := m.StartShell("echo 'Permission denied'; exit 1", 0, "agent")
	assert.NoErr(t, err)
	waitIdle(t, m, 5*time.Second)
	fin := finished(t, log, 0)
	head, _, _ := strings.Cut(fin.Result, "\n")
	if strings.Count(head, "[") != 1 {
		t.Fatalf("unexpected hint in header %q", head)
	}
}

func TestTaskShell_ScanNoteInHeader(t *testing.T) {
	m, log := newManager(t, func(c *Config) { c.Policy.Sandbox = fakeSandbox{note: "WALL", scan: "SCAN"} })
	_, err := m.StartShell("echo plain", 0, "agent")
	assert.NoErr(t, err)
	waitIdle(t, m, 5*time.Second)
	head, _, _ := strings.Cut(finished(t, log, 0).Result, "\n")
	assert.Contains(t, head, "[WALL; SCAN]")
}
