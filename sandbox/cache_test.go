package sandbox

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
)

func TestCacheDir_StablePerRoot(t *testing.T) {
	tmp := t.TempDir()
	a, b := filepath.Join(tmp, "a"), filepath.Join(tmp, "b")
	assert.NoErr(t, os.MkdirAll(a, 0o755))
	assert.NoErr(t, os.MkdirAll(b, 0o755))
	base := filepath.Join(tmp, "cache")

	assert.Eq(t, CacheDir(base, a), CacheDir(base, a))
	if CacheDir(base, a) == CacheDir(base, b) {
		t.Fatal("two roots share a cache dir")
	}
	dir := CacheDir(base, a)
	assert.Eq(t, filepath.Dir(dir), filepath.Join(base, "jas", "sandbox-cache"))
	id := filepath.Base(dir)
	assert.Eq(t, len(id), 12)
	if strings.Trim(id, "0123456789abcdef") != "" {
		t.Fatalf("id %q is not lower hex", id)
	}

	link := filepath.Join(tmp, "alink")
	assert.NoErr(t, os.Symlink(a, link))
	assert.Eq(t, CacheDir(base, link), CacheDir(base, a))
}
