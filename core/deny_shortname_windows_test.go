package core

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
)

// An 8.3 short name (SECRE~1) reaches the deny floor as its long name:
// Denied and Resolve go through filepath.EvalSymlinks, which rebuilds each
// element from FindFirstFile's long name (#491).
func TestDenied_ShortNameMatchesLongPattern(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	assert.NoErr(t, err)
	secret := filepath.Join(root, "secrets", "key.txt")
	assert.NoErr(t, os.MkdirAll(filepath.Dir(secret), 0o755))
	assert.NoErr(t, os.WriteFile(secret, []byte("k"), 0o600))
	long, err := syscall.UTF16PtrFromString(secret)
	assert.NoErr(t, err)
	buf := make([]uint16, syscall.MAX_PATH)
	n, err := syscall.GetShortPathName(long, &buf[0], uint32(len(buf)))
	if err != nil || n == 0 {
		t.Skipf("no short name: %v", err)
	}
	short := syscall.UTF16ToString(buf[:n])
	if short == secret {
		t.Skip("8.3 names are disabled on this volume")
	}
	p := ExecPolicy{Root: root}
	if !p.Denied(short) {
		t.Fatalf("Denied(%s) = false", short)
	}
	if _, err := p.ResolveRead(short); err == nil {
		t.Fatalf("ResolveRead(%s) allowed", short)
	}
}
