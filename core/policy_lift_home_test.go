package core

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
)

// A profile memory dir linked to $HOME, or to a folder above it, would make
// every home file readable without a prompt, so it is refused even when the
// jas home lives elsewhere; a folder inside $HOME still lifts.
func TestLiftDir_RefusesHomeAndAbove(t *testing.T) {
	tmp := realpath(t, t.TempDir())
	home := filepath.Join(tmp, "home")
	jas := filepath.Join(tmp, "jashome")
	dotfiles := filepath.Join(home, "dotfiles", "memory")
	assert.NoErr(t, os.MkdirAll(dotfiles, 0o755))
	writeFile(t, filepath.Join(home, ".bashrc"), "rc")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	memory := filepath.Join(jas, "profiles", "ds", "memory")
	assert.NoErr(t, os.MkdirAll(filepath.Dir(memory), 0o755))
	for _, target := range []string{home, tmp} {
		assert.NoErr(t, os.RemoveAll(memory))
		symlinkOrSkip(t, target, memory)
		p := ExecPolicy{Root: realpath(t, t.TempDir()), ProfileMemory: memory}
		assert.Contains(t, p.ProfileMemoryIgnored(), "home folder")
		assert.Eq(t, p.ProfileMemoryLifted(), false)
	}
	assert.NoErr(t, os.RemoveAll(memory))
	symlinkOrSkip(t, dotfiles, memory)
	p := ExecPolicy{Root: realpath(t, t.TempDir()), ProfileMemory: memory}
	assert.Eq(t, p.ProfileMemoryIgnored(), "")
	assert.Eq(t, p.ProfileMemoryLifted(), true)
}
