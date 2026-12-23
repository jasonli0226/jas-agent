package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/jasonli0226/jas-agent/core"
)

// Write creates or overwrites a file atomically.
type Write struct{}

func (Write) Name() string { return "write" }
func (Write) Description() string {
	return "Create or overwrite a file in the project with the given content. Parent directories are created. The write is atomic."
}
func (Write) Kind() core.Kind { return core.Mutating }
func (Write) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{` +
		`"path":{"type":"string","description":"File path, relative to the project root."},` +
		`"content":{"type":"string","description":"Full new content of the file."}},` +
		`"required":["path","content"]}`)
}

// writePlan is the validated, not yet applied, result of a write call.
type writePlan struct {
	path    string // as given by the model
	full    string
	mode    fs.FileMode
	content string
	change  *core.Change
}

// dirMode is the mode MkdirAll uses for the plan's directory: 0700 for a
// home-lifted path (a profile directory, like jas profile new; the manual
// advertises 0700), the usual 0755 inside the project.
func (pl writePlan) dirMode(p core.ExecPolicy) fs.FileMode {
	if p.InProfileHome(pl.full) {
		return 0o700
	}
	return newDirMode
}

// plan reads and validates a write call without changing anything. A non-nil
// result is the error to return to the model; a non-nil error is a cancellation.
func (Write) plan(ctx context.Context, p core.ExecPolicy, args json.RawMessage) (writePlan, *core.Result, error) {
	fail := func(format string, a ...any) (writePlan, *core.Result, error) {
		res, _ := errResult(format, a...)
		return writePlan{}, &res, nil
	}
	var a struct {
		Path    string  `json:"path"`
		Content *string `json:"content"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return fail("invalid arguments: %v", err)
	}
	if a.Content == nil {
		return fail("invalid arguments: content is required")
	}
	full, err := p.Resolve(a.Path)
	if err != nil {
		res := pathErrResult(err)
		return writePlan{}, &res, nil
	}
	if res, refused := protectResult(p, full); refused {
		return writePlan{}, &res, nil
	}
	if !p.WriteAllowed(full) {
		res := writeLimitResult(a.Path)
		return writePlan{}, &res, nil
	}
	if res, refused := refuseRedacted(p, full, *a.Content); refused {
		return writePlan{}, &res, nil
	}
	mode := newFileMode
	ch := diffChange(&core.Change{Path: a.Path, New: *a.Content})
	if info, err := os.Stat(full); err == nil {
		if !info.Mode().IsRegular() {
			return fail("write %s: not a regular file", a.Path)
		}
		mode = info.Mode().Perm()
		seen := p.Stamps.Seen(full)
		ch = nil
		if seen || info.Size() <= core.MaxDiffSource {
			old, err := readFileCtx(ctx, full)
			switch {
			case err != nil && seen:
				if ok, cerr := cancelled(ctx, "write"); ok {
					return writePlan{}, nil, cerr
				}
				return fail("write %s: %v", a.Path, err)
			case p.Stamps.Stale(full, old):
				return fail("%s", staleMsg(a.Path))
			// Without a stamp the old file is read only for the diff: a read
			// failure (ctx ending is caught below) just means no diff.
			case err == nil && info.Size() <= core.MaxDiffSource:
				ch = diffChange(&core.Change{Path: a.Path, Old: string(old), New: *a.Content, HideRemoved: true})
			}
		}
	} else if !os.IsNotExist(err) {
		return fail("write %s: %v", a.Path, err)
	}
	if ok, cerr := cancelled(ctx, "write"); ok {
		return writePlan{}, nil, cerr
	}
	return writePlan{path: a.Path, full: full, mode: mode, content: *a.Content, change: ch}, nil, nil
}

func (w Write) Call(ctx context.Context, p core.ExecPolicy, args json.RawMessage) (core.Result, error) {
	pl, res, err := w.plan(ctx, p, args)
	if err != nil {
		return core.Result{}, err
	}
	if res != nil {
		return *res, nil
	}
	if err := os.MkdirAll(filepath.Dir(pl.full), pl.dirMode(p)); err != nil {
		return errResult("write %s: %v", pl.path, err)
	}
	if err := atomicWrite(ctx, pl.full, []byte(pl.content), pl.mode); err != nil {
		if ok, cerr := cancelled(ctx, "write"); ok {
			return core.Result{}, cerr
		}
		return errResult("write %s: %v", pl.path, err)
	}
	p.Stamps.Record(pl.full, []byte(pl.content))
	return core.Result{Output: fmt.Sprintf("wrote %s (%d bytes)", pl.path, len(pl.content)), Change: pl.change}, nil
}

// Refuse implements core.Refuser: a stale overwrite is refused before the
// approval gate, so no one is asked to approve a write that cannot run.
// plan checks again, since the file can change while the prompt is open.
func (Write) Refuse(p core.ExecPolicy, args json.RawMessage) string {
	var a struct {
		Path string `json:"path"`
	}
	if json.Unmarshal(args, &a) != nil {
		return ""
	}
	full, err := p.Resolve(a.Path)
	if err != nil || !p.Stamps.Seen(full) {
		return ""
	}
	// Refuse runs without a ctx: opening a FIFO or device would block the
	// caller, so those are left to plan, which fails them.
	if info, err := os.Stat(full); err != nil || !info.Mode().IsRegular() {
		return ""
	}
	data, err := readFileCtx(context.Background(), full)
	if err != nil || !p.Stamps.Stale(full, data) {
		return ""
	}
	return staleMsg(a.Path)
}

func staleMsg(path string) string {
	return "write " + path + ": file changed on disk since this session last read, wrote or edited it; read it again and redo the change on the current content"
}

// Preview reports what Call would change, without writing.
func (w Write) Preview(ctx context.Context, p core.ExecPolicy, args json.RawMessage) (*core.Change, error) {
	pl, res, err := w.plan(ctx, p, args)
	if err != nil {
		return nil, err
	}
	if res != nil {
		return nil, errors.New(res.Output)
	}
	return pl.change, nil
}
