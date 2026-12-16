package sandbox

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jasonli0226/jas-agent/internal/assert"
)

func mkTree(t *testing.T, root string, files ...string) {
	t.Helper()
	for _, f := range files {
		p := filepath.Join(root, filepath.FromSlash(f))
		assert.NoErr(t, os.MkdirAll(filepath.Dir(p), 0o755))
		assert.NoErr(t, os.WriteFile(p, []byte("x"), 0o600))
	}
}

func TestWalkDeny_FilesAndDirs(t *testing.T) {
	root := t.TempDir()
	mkTree(t, root, ".env", "secrets/a", "secrets/deep/b.pem", "a/b/k.PEM", ".git/x.pem", "sub/.git/y.pem", "src/main.go")
	got, partial := walkDeny(root, []string{".env*", "secrets/**", "**/*.pem"}, walkMaxEntries, walkMaxTime)
	assert.Eq(t, partial, false)
	want := []denyMatch{
		{Path: filepath.Join(root, ".env")},
		{Path: filepath.Join(root, "a", "b", "k.PEM")},
		{Path: filepath.Join(root, "secrets"), Dir: true},
	}
	slices.SortFunc(got, func(a, b denyMatch) int { return strings.Compare(a.Path, b.Path) })
	if !slices.Equal(got, want) {
		t.Fatalf("matches:\n got %v\nwant %v", got, want)
	}
}

func TestWalkDeny_SymlinkMatchUsesTarget(t *testing.T) {
	tmp := t.TempDir()
	root := filepath.Join(tmp, "proj")
	mkTree(t, tmp, "outside/real.env", "outside/dir/f")
	assert.NoErr(t, os.MkdirAll(root, 0o755))
	assert.NoErr(t, os.Symlink(filepath.Join(tmp, "outside", "real.env"), filepath.Join(root, ".env")))
	assert.NoErr(t, os.Symlink(filepath.Join(tmp, "outside", "dir"), filepath.Join(root, "secrets")))
	assert.NoErr(t, os.Symlink(filepath.Join(tmp, "missing"), filepath.Join(root, ".env.local")))
	got, _ := walkDeny(root, []string{".env*", "secrets/**"}, walkMaxEntries, walkMaxTime)
	slices.SortFunc(got, func(a, b denyMatch) int { return strings.Compare(a.Path, b.Path) })
	want := []denyMatch{
		{Path: filepath.Join(tmp, "outside", "dir"), Dir: true},
		{Path: filepath.Join(tmp, "outside", "real.env")},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("matches:\n got %v\nwant %v", got, want)
	}
}

func TestWalkDeny_Cap(t *testing.T) {
	root := t.TempDir()
	for i := range 10 {
		mkTree(t, root, "f"+strconv.Itoa(i))
	}
	_, partial := walkDeny(root, []string{".env*"}, 3, walkMaxTime)
	assert.Eq(t, partial, true)
	_, partial = walkDeny(root, []string{".env*"}, walkMaxEntries, time.Nanosecond)
	assert.Eq(t, partial, true)
	_, partial = walkDeny(root, []string{".env*"}, walkMaxEntries, walkMaxTime)
	assert.Eq(t, partial, false)
}
