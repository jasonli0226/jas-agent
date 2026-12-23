package core

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
)

func TestDeny_EnvTemplatesReadable(t *testing.T) {
	root := realpath(t, t.TempDir())
	p := ExecPolicy{Root: root}
	for _, ok := range []string{".env.example", "sub/.env.sample", ".env.template", ".ENV.Example"} {
		if _, err := p.Resolve(ok); err != nil {
			t.Errorf("%s: want allowed, got %v", ok, err)
		}
		assert.Eq(t, p.DeniedToken(ok), false)
	}
	for _, denied := range []string{".env", ".env.local", "sub/.env.production", ".env.example.local", ".env.examples", ".env.sample.bak", "secrets/.env.example"} {
		if _, err := p.Resolve(denied); err == nil {
			t.Errorf("%s: want denied", denied)
		}
	}
}

func TestDeny_EnvTemplateSymlinkToEnvDenied(t *testing.T) {
	root := realpath(t, t.TempDir())
	writeFile(t, filepath.Join(root, ".env"), "X=1")
	assert.NoErr(t, os.Symlink(".env", filepath.Join(root, ".env.example")))
	if _, err := (ExecPolicy{Root: root}).Resolve(".env.example"); err == nil {
		t.Fatal("a template that links to .env must stay denied")
	}
}

func TestDeny_ExtraPatternStillDeniesEnvTemplate(t *testing.T) {
	root := realpath(t, t.TempDir())
	p := ExecPolicy{Root: root, Deny: []string{"**/.env.example"}}
	if _, err := p.Resolve(".env.example"); err == nil {
		t.Fatal("a configured deny pattern must still deny a template")
	}
	if _, err := p.Resolve(".env.sample"); err != nil {
		t.Fatalf(".env.sample: want allowed, got %v", err)
	}
}
