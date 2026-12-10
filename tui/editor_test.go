package tui

import (
	"context"
	"errors"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/internal/assert"
)

func envOf(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestEditorCommand(t *testing.T) {
	assert.Eq(t, strings.Join(editorCommand(envOf(map[string]string{"VISUAL": "code --wait"}), "linux"), "|"), "code|--wait")
	assert.Eq(t, strings.Join(editorCommand(envOf(map[string]string{"EDITOR": "nano"}), "linux"), "|"), "nano")
	assert.Eq(t, strings.Join(editorCommand(envOf(nil), "linux"), "|"), "vi")
	assert.Eq(t, strings.Join(editorCommand(envOf(nil), "windows"), "|"), "notepad")
	assert.Eq(t, strings.Join(editorCommand(envOf(map[string]string{"VISUAL": "vis", "EDITOR": "ed"}), "linux"), "|"), "vis")
	assert.Eq(t, strings.Join(editorCommand(envOf(map[string]string{"VISUAL": "  ", "EDITOR": "ed"}), "linux"), "|"), "ed")
}

func nextViewMsg(t *testing.T, msgs chan tea.Msg) viewPageMsg {
	t.Helper()
	select {
	case m := <-msgs:
		v, ok := m.(viewPageMsg)
		if !ok {
			t.Fatalf("got %T, want viewPageMsg", m)
		}
		return v
	case <-time.After(5 * time.Second):
		t.Fatal("no viewPageMsg")
	}
	return viewPageMsg{}
}

func TestViewPage_FileModeContentRemoved(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix modes")
	}
	g, msgs := newRecordingGate(core.ShellOnly)
	g.redact = func(s string) string { return strings.ReplaceAll(s, "sekret", "[redacted]") }
	errc := make(chan error, 1)
	go func() { errc <- g.viewPage(context.Background(), "hello sekret \x1b[31mred\x1b[0m") }()
	v := nextViewMsg(t, msgs)
	st, err := os.Stat(v.path)
	assert.NoErr(t, err)
	assert.Eq(t, st.Mode().Perm(), os.FileMode(0o600))
	b, err := os.ReadFile(v.path)
	assert.NoErr(t, err)
	assert.Contains(t, string(b), "hello [redacted]")
	assert.NotContains(t, string(b), "sekret")
	assert.NotContains(t, string(b), "\x1b")
	v.done <- nil
	assert.NoErr(t, <-errc)
	if _, err := os.Stat(v.path); !os.IsNotExist(err) {
		t.Fatalf("file still there: %v", err)
	}
}

func TestViewPage_EditorError(t *testing.T) {
	g, msgs := newRecordingGate(core.ShellOnly)
	res := reviewAsync(context.Background(), g, fetchTool, fetchArgs("https://b.example/"), pageResult("b.example", "x"))
	nextApproval(t, msgs).reply <- "v"
	v := nextViewMsg(t, msgs)
	v.done <- errors.New(`exec: "nope": not found`)
	n := (<-msgs).(noticeMsg)
	assert.Contains(t, n.s, "could not open editor:")
	assert.Contains(t, n.s, "not found")
	nextApproval(t, msgs).reply <- "n"
	assert.Eq(t, (<-res).d, core.Denied)
	if _, err := os.Stat(v.path); !os.IsNotExist(err) {
		t.Fatalf("file still there: %v", err)
	}
}

func TestViewPage_CtxDoneWaitsForEditor(t *testing.T) {
	g, msgs := newRecordingGate(core.ShellOnly)
	ctx, cancel := context.WithCancel(context.Background())
	res := reviewAsync(ctx, g, fetchTool, fetchArgs("https://b.example/"), pageResult("b.example", "x"))
	nextApproval(t, msgs).reply <- "v"
	v := nextViewMsg(t, msgs)
	cancel()
	select {
	case <-res:
		t.Fatal("returned while the editor was open")
	case <-time.After(50 * time.Millisecond):
	}
	v.done <- nil
	r := <-res
	assert.Eq(t, r.d, core.Denied)
	assert.Eq(t, errors.Is(r.err, context.Canceled), true)
	if _, err := os.Stat(v.path); !os.IsNotExist(err) {
		t.Fatalf("file still there: %v", err)
	}
}

func TestGate_CleanupRemovesLeftovers(t *testing.T) {
	g, msgs := newRecordingGate(core.ShellOnly)
	go func() { _ = g.viewPage(context.Background(), "x") }()
	v := nextViewMsg(t, msgs)
	if _, err := os.Stat(v.path); err != nil {
		t.Fatal(err)
	}
	g.Cleanup()
	if _, err := os.Stat(v.path); !os.IsNotExist(err) {
		t.Fatalf("file still there: %v", err)
	}
	v.done <- nil
}

func TestModel_ViewPageRunsExec(t *testing.T) {
	c := newTestChat(t, newTestBackend(t))
	done := make(chan error, 1)
	_, cmd := c.m.Update(viewPageMsg{path: "/tmp/jas-page-x.txt", done: done})
	if cmd == nil {
		t.Fatal("no exec cmd")
	}
	boom := errors.New("boom")
	_, cmd = c.m.Update(viewDoneMsg{err: boom, done: done})
	_ = cmd
	select {
	case err := <-done:
		assert.Eq(t, err, boom)
	default:
		t.Fatal("done not sent")
	}
}

func TestViewPage_StoppedGateNeverWaits(t *testing.T) {
	g, msgs := newRecordingGate(core.ShellOnly)
	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() { errc <- g.viewPage(ctx, "x") }()
	v := nextViewMsg(t, msgs)
	cancel()
	g.Cleanup() // shutdown: the editor's result will never be delivered
	select {
	case <-errc:
	case <-time.After(2 * time.Second):
		t.Fatal("viewPage still waiting on a stopped gate")
	}
	if _, err := os.Stat(v.path); !os.IsNotExist(err) {
		t.Fatalf("file still there: %v", err)
	}
}

func TestViewPage_StoppedGateNormalWait(t *testing.T) {
	g, msgs := newRecordingGate(core.ShellOnly)
	errc := make(chan error, 1)
	go func() { errc <- g.viewPage(context.Background(), "x") }()
	nextViewMsg(t, msgs)
	g.Cleanup()
	select {
	case <-errc:
	case <-time.After(2 * time.Second):
		t.Fatal("viewPage still waiting on a stopped gate")
	}
}

func TestGate_CleanupTwice(t *testing.T) {
	g, _ := newRecordingGate(core.ShellOnly)
	g.Cleanup()
	g.Cleanup()
}
