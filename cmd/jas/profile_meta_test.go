package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
	"github.com/jasonli0226/jas-agent/settings"
)

func TestProfileShow_SubagentMetadata(t *testing.T) {
	env, home := profileEnv(t)
	baseDir := settings.ProfileDir(home, "base")
	assert.NoErr(t, os.MkdirAll(baseDir, 0o700))
	assert.NoErr(t, os.WriteFile(filepath.Join(baseDir, settings.ProfileMetaFile),
		[]byte("read_only: true\nsubagent: false\ndescription: Base reviewer\n"), 0o600))
	childDir := settings.ProfileDir(home, "child")
	assert.NoErr(t, os.MkdirAll(childDir, 0o700))
	assert.NoErr(t, os.WriteFile(filepath.Join(childDir, settings.ProfileMetaFile),
		[]byte("extends: base\ndescription: Go reviewer\n"), 0o600))

	out, se, code := runJas(t, env, "profile", "show", "base")
	assert.Eq(t, code, 0)
	assert.Eq(t, se, "")
	assert.Contains(t, out, "description: Base reviewer")
	assert.Contains(t, out, "read_only: true")
	assert.Contains(t, out, "subagent: false")

	resolved, se, code := runJas(t, env, "profile", "show", "child", "--resolved")
	assert.Eq(t, code, 0)
	assert.Eq(t, se, "")
	assert.Contains(t, resolved, "description: Go reviewer")
	assert.Contains(t, resolved, "read_only: true (base)")
	assert.NotContains(t, resolved, "subagent: false")
}
