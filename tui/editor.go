package tui

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/jasonli0226/jas-agent/core"
)

// viewPageMsg asks the Model to open path in the owner's editor. The Model
// answers on done (buffered, 1) once the editor has exited.
type viewPageMsg struct {
	path string
	done chan<- error
}

// viewDoneMsg is the ExecProcess callback's result, on its way to done.
type viewDoneMsg struct {
	err  error
	done chan<- error
}

// editorCommand returns the editor argv: $VISUAL, then $EDITOR, then vi
// (notepad on Windows). The value is split on whitespace; no shell runs.
func editorCommand(getenv func(string) string, goos string) []string {
	for _, k := range []string{"VISUAL", "EDITOR"} {
		if f := strings.Fields(getenv(k)); len(f) > 0 {
			return f
		}
	}
	if goos == "windows" {
		return []string{"notepad"}
	}
	return []string{"vi"}
}

// onViewPage runs the editor on the page file. It only returns the exec
// command; the result comes back as viewDoneMsg.
func (m *Model) onViewPage(msg viewPageMsg) tea.Cmd {
	argv := editorCommand(os.Getenv, runtime.GOOS)
	cmd := exec.Command(argv[0], append(argv[1:], msg.path)...)
	done := msg.done
	return tea.ExecProcess(cmd, func(err error) tea.Msg { return viewDoneMsg{err: err, done: done} })
}

// onViewDone hands the editor's result to the waiting gate. done is
// buffered and written once, so the send never blocks Update.
func (m *Model) onViewDone(msg viewDoneMsg) {
	select {
	case msg.done <- msg.err:
	default:
	}
}

var errGateStopped = errors.New("chat is shutting down")

// viewPage writes the redacted, sanitized page to a private temp file, has
// the chat open it in the editor and waits for the editor to exit. When ctx
// ends while the editor is open it still waits for it, then returns
// ctx.Err(). The file is removed before returning.
func (g *Gate) viewPage(ctx context.Context, text string) error {
	f, err := os.CreateTemp("", "jas-page-*.txt") // mode 0600
	if err != nil {
		return err
	}
	path := f.Name()
	g.trackPath(path, true)
	defer func() {
		_ = os.Remove(path)
		g.trackPath(path, false)
	}()
	_, werr := f.WriteString(core.SanitizeText(g.redact(text)))
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		return werr
	}
	done := make(chan error, 1)
	g.send(viewPageMsg{path: path, done: done})
	select {
	case err := <-done:
		return err
	case <-g.stop:
		return errGateStopped
	case <-ctx.Done():
		// The editor is still open; do not pull the file from under it,
		// unless the chat is shutting down and no result will ever arrive.
		select {
		case <-done:
		case <-g.stop:
			return errGateStopped
		}
		return ctx.Err()
	}
}

// showPage views the page and reports an editor failure to the owner. It
// returns ctx.Err() when the call was cancelled meanwhile, else nil, so the
// caller re-sends the prompt.
func (g *Gate) showPage(ctx context.Context, text string) error {
	err := g.viewPage(ctx, text)
	if errors.Is(err, errGateStopped) {
		return err
	}
	if cerr := ctx.Err(); cerr != nil {
		return cerr
	}
	if err != nil {
		g.send(noticeMsg{g.redact("could not open editor: " + core.Sanitize(err.Error()))})
	}
	return nil
}

func (g *Gate) trackPath(path string, add bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if add {
		if g.viewed == nil {
			g.viewed = map[string]struct{}{}
		}
		g.viewed[path] = struct{}{}
		return
	}
	delete(g.viewed, path)
}

// Cleanup removes any page file left behind (the chat quit mid-view).
// It also stops the gate: no view waits on an editor result afterwards, as
// the program that would deliver it is gone. Safe to call twice.
func (g *Gate) Cleanup() {
	g.stopOnce.Do(func() { close(g.stop) })
	g.mu.Lock()
	paths := make([]string, 0, len(g.viewed))
	for p := range g.viewed {
		paths = append(paths, p)
	}
	g.viewed = nil
	g.mu.Unlock()
	for _, p := range paths {
		_ = os.Remove(p)
	}
}
