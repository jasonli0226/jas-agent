package settings_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
	"github.com/jasonli0226/jas-agent/settings"
)

func writeMeta(t *testing.T, home, name, content string) {
	t.Helper()
	dir := settings.ProfileDir(home, name)
	assert.NoErr(t, os.MkdirAll(dir, 0o700))
	assert.NoErr(t, os.WriteFile(filepath.Join(dir, settings.ProfileMetaFile), []byte(content), 0o600))
}

func TestLoadProfileMeta_SubagentFields(t *testing.T) {
	home := t.TempDir()
	writeMeta(t, home, "reviewer", "extends: default\ndescription: Read-only PR reviewer\nread_only: true\nsubagent: false\n")

	m, err := settings.LoadProfileMeta(home, "reviewer")
	assert.NoErr(t, err)
	assert.Eq(t, m.Extends, "default")
	assert.Eq(t, m.Description, "Read-only PR reviewer")
	assert.Eq(t, m.ReadOnly, true)
	assert.Eq(t, m.SubagentAllowed(), false)

	// Missing profile.yaml defaults to subagent allowed and not read-only.
	empty, err := settings.LoadProfileMeta(home, "missing")
	assert.NoErr(t, err)
	assert.Eq(t, empty.SubagentAllowed(), true)
	assert.Eq(t, empty.ReadOnly, false)
}

func TestLoadProfileMeta_DescriptionValidation(t *testing.T) {
	home := t.TempDir()
	writeMeta(t, home, "multiline", "description: |\n  line one\n  line two\n")
	_, err := settings.LoadProfileMeta(home, "multiline")
	if err == nil {
		t.Fatal("expected error for multiline description")
	}
	assert.Contains(t, err.Error(), "single line")

	writeMeta(t, home, "toolong", "description: "+strings.Repeat("a", settings.MaxProfileDescription+1)+"\n")
	_, err = settings.LoadProfileMeta(home, "toolong")
	if err == nil {
		t.Fatal("expected error for overly long description")
	}
	assert.Contains(t, err.Error(), "100")
}

func TestChainReadOnly_MonotonicAcrossChain(t *testing.T) {
	home := t.TempDir()
	writeMeta(t, home, "base", "read_only: true\nsubagent: false\ndescription: base desc\n")
	writeMeta(t, home, "child", "extends: base\ndescription: child desc\n")

	chain, err := settings.ResolveChain(home, "child")
	assert.NoErr(t, err)
	assert.Eq(t, settings.ChainReadOnly(chain), true)
	// subagent: false and description are own-profile only, not inherited.
	active := chain[len(chain)-1].Meta
	assert.Eq(t, active.SubagentAllowed(), true)
	assert.Eq(t, active.Description, "child desc")
}
