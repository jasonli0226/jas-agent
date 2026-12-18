//go:build unix

package tools

import (
	"bytes"
	"context"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/internal/assert"
)

// fakeSandbox swaps the command for one that prints "wrapped" and exits 1,
// and records what it was handed.
type fakeSandbox struct {
	mu      sync.Mutex
	wrapped []*exec.Cmd
	note    string
	scan    string
}

func (f *fakeSandbox) Wrap(cmd *exec.Cmd) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.wrapped = append(f.wrapped, cmd)
	sh, err := exec.LookPath("sh")
	if err != nil {
		return err
	}
	cmd.Path = sh
	cmd.Args = []string{"sh", "-c", "echo wrapped; exit 1"}
	return nil
}

func (f *fakeSandbox) Env(env []string) []string { return append(env, "FAKE_SANDBOX=1") }

func (f *fakeSandbox) WallNote(string) string { return f.note }

func (f *fakeSandbox) ScanNote() string { return f.scan }

func TestRunCommand_UsesPolicySandbox(t *testing.T) {
	sb := &fakeSandbox{}
	p := core.ExecPolicy{Root: t.TempDir(), Sandbox: sb}
	r, err := RunCommand(context.Background(), p, "echo plain", 5*time.Second)
	assert.NoErr(t, err)
	assert.Contains(t, r.Output, "wrapped")
	if strings.Contains(r.Output, "plain") {
		t.Fatalf("command ran unwrapped: %q", r.Output)
	}
	assert.Eq(t, len(sb.wrapped), 1)
	assert.Eq(t, sb.wrapped[0].Dir, p.Root)
	assert.Contains(t, strings.Join(sb.wrapped[0].Env, "\n"), "FAKE_SANDBOX=1")
}

func TestRunShell_NeverSandboxed(t *testing.T) {
	var out bytes.Buffer
	code, err := RunShell(context.Background(), t.TempDir(), "echo plain", ShellEnv(nil), &out)
	assert.NoErr(t, err)
	assert.Eq(t, code, 0)
	assert.Eq(t, strings.TrimSpace(out.String()), "plain")
}

func TestRunCommand_AppendsWallNote(t *testing.T) {
	p := core.ExecPolicy{Root: t.TempDir(), Sandbox: &fakeSandbox{note: "N"}}
	r, err := RunCommand(context.Background(), p, "true", 5*time.Second)
	assert.NoErr(t, err)
	if !strings.HasSuffix(r.Output, "N") {
		t.Fatalf("output %q does not end with the wall note", r.Output)
	}
}

func TestRunCommand_SandboxNoWallNoNote(t *testing.T) {
	p := core.ExecPolicy{Root: t.TempDir(), Sandbox: &fakeSandbox{}}
	r, err := RunCommand(context.Background(), p, "true", 5*time.Second)
	assert.NoErr(t, err)
	assert.Eq(t, r.Output, "wrapped\n"+core.ExitStatusNote(1))
}

func TestRunCommand_NoNoteWhenSandboxOff(t *testing.T) {
	p := core.ExecPolicy{Root: t.TempDir()}
	r, err := RunCommand(context.Background(), p, "echo 'x: Permission denied'; exit 1", 5*time.Second)
	assert.NoErr(t, err)
	assert.Eq(t, r.Output, "x: Permission denied\n"+core.ExitStatusNote(1))
}

func TestRunCommand_AppendsScanNoteWithWallNote(t *testing.T) {
	p := core.ExecPolicy{Root: t.TempDir(), Sandbox: &fakeSandbox{note: "N", scan: "S"}}
	r, err := RunCommand(context.Background(), p, "true", 5*time.Second)
	assert.NoErr(t, err)
	if !strings.HasSuffix(r.Output, "N\nS") {
		t.Fatalf("output %q does not end with both notes", r.Output)
	}
}
