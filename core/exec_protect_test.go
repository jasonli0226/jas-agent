package core

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
	"github.com/jasonli0226/jas-agent/providers"
)

func TestExecutor_ProtectRefusedBeforeGate(t *testing.T) {
	for _, name := range []string{"write", "edit"} {
		t.Run(name, func(t *testing.T) {
			root := protectRoot(t)
			log := &fakeLog{}
			gated := 0
			tl := &fakeTool{name: name, kind: Mutating}
			e := newExec(log, gateFunc(func(Tool) (Decision, error) { gated++; return Granted, nil }), tl)
			e.Policy = ExecPolicy{Root: root, Protect: migrations}
			rel := "prisma/migrations/2026_init/migration.sql"
			in := providers.ContentBlock{Type: providers.BlockToolUse, ToolUseID: "1", Name: name,
				Input: []byte(`{"path":"` + rel + `"}`)}
			res, err := e.Run(context.Background(), []providers.ContentBlock{in})
			assert.NoErr(t, err)
			assert.Eq(t, res[0].IsError, true)
			assert.Eq(t, res[0].Text, ProtectMessage(rel, migrations[0]))
			assert.Eq(t, gated, 0)
			assert.Eq(t, tl.calls, 0)
			assert.Eq(t, statuses(log)[0], "denied")
			n := 0
			for _, r := range log.snapshot() {
				if r.Typ == EvProtectDenied {
					n++
					assert.Eq(t, r.Data["path"], any(rel))
					assert.Eq(t, r.Data["rule"], any("prisma/migrations/**"))
					assert.Eq(t, r.Data["call_id"], any("1"))
					assert.Eq(t, r.Data["tool"], any(name))
				}
			}
			assert.Eq(t, n, 1)
		})
	}
}

// A symlink inside the root that points at a protected file is refused like
// the file itself: the rule matches the resolved path.
func TestExecutor_ProtectFollowsSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	root := protectRoot(t)
	target := filepath.Join(root, "prisma", "migrations", "2026_init", "migration.sql")
	assert.NoErr(t, os.MkdirAll(filepath.Dir(target), 0o755))
	assert.NoErr(t, os.WriteFile(target, []byte("create table x;"), 0o644))
	assert.NoErr(t, os.Symlink(target, filepath.Join(root, "link.sql")))
	log := &fakeLog{}
	tl := &fakeTool{name: "write", kind: Mutating}
	e := newExec(log, gateFunc(func(Tool) (Decision, error) { return Granted, nil }), tl)
	e.Policy = ExecPolicy{Root: root, Protect: migrations}
	in := providers.ContentBlock{Type: providers.BlockToolUse, ToolUseID: "1", Name: "write",
		Input: []byte(`{"path":"link.sql"}`)}
	res, err := e.Run(context.Background(), []providers.ContentBlock{in})
	assert.NoErr(t, err)
	assert.Eq(t, res[0].IsError, true)
	assert.Eq(t, tl.calls, 0)
	assert.Eq(t, statuses(log)[0], "denied")
}
