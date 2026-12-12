package core

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
)

func TestIsDenied(t *testing.T) {
	dir := t.TempDir()
	assert.NoErr(t, os.WriteFile(filepath.Join(dir, ".env"), []byte("x"), 0o644))
	p := ExecPolicy{Root: dir}
	_, err := p.ResolveRead(".env")
	if !IsDenied(err) {
		t.Fatalf("IsDenied(%v) = false", err)
	}
	if IsDenied(errors.New("nope")) || IsDenied(nil) || IsDenied(fmt.Errorf("outside: %w", errOutsideRoot)) {
		t.Fatal("IsDenied true for a non-denied error")
	}
}
