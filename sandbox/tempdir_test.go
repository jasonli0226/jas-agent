package sandbox

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
)

func TestPrivateTempDir(t *testing.T) {
	base := t.TempDir()
	a, err := PrivateTempDir(base)
	assert.NoErr(t, err)
	b, err := PrivateTempDir(base)
	assert.NoErr(t, err)
	if a == b {
		t.Fatalf("two sessions share %s", a)
	}
	for _, d := range []string{a, b} {
		assert.Eq(t, filepath.Dir(d), filepath.Join(base, "jas", "sandbox-tmp"))
		fi, err := os.Stat(d)
		assert.NoErr(t, err)
		assert.Eq(t, fi.IsDir(), true)
		if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o700 {
			t.Fatalf("%s mode %v, want 0700", d, fi.Mode().Perm())
		}
	}
}

func TestPrivateTempDir_NeedsCacheBase(t *testing.T) {
	if _, err := PrivateTempDir(""); err == nil {
		t.Fatal("empty cache base accepted")
	}
}
