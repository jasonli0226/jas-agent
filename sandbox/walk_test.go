//go:build !windows

// No sandbox backend runs on Windows and the spec is never built there.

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
	// The walk reports resolved targets; macOS temp is /var → /private/var.
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	assert.NoErr(t, err)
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
	_, partial := walkDeny(root, []string{"**/.env"}, 3, walkMaxTime)
	assert.Eq(t, partial, true)
	_, partial = walkDeny(root, []string{"**/.env"}, walkMaxEntries, time.Nanosecond)
	assert.Eq(t, partial, true)
	_, partial = walkDeny(root, []string{"**/.env"}, walkMaxEntries, walkMaxTime)
	assert.Eq(t, partial, false)
	// Only patterns starting with ** need the walk.
	_, partial = walkDeny(root, []string{".env*", "secrets/**"}, 0, 0)
	assert.Eq(t, partial, false)
}

// Padding that sorts before the deny entries must not exhaust the budget
// for them: patterns with a literal prefix are resolved outside the walk.
func TestWalkDeny_LiteralPrefixIgnoresCap(t *testing.T) {
	root := t.TempDir()
	for i := range 20 {
		mkTree(t, root, "aaa/"+strconv.Itoa(i))
	}
	mkTree(t, root, ".ENV", ".env.local", "Secrets/a", ".jas/sessions/s.jsonl", ".jas/keep", "certs/k.pem", "certs/sub/x.pem", "src/.env")
	pats := []string{".env*", "secrets/**", ".jas/sessions/**", "certs/*.pem", "**/.env"}
	got, partial := walkDeny(root, pats, 3, walkMaxTime)
	assert.Eq(t, partial, true)
	slices.SortFunc(got, func(a, b denyMatch) int { return strings.Compare(a.Path, b.Path) })
	want := []denyMatch{
		{Path: filepath.Join(root, ".ENV")},
		{Path: filepath.Join(root, ".env.local")},
		{Path: filepath.Join(root, ".jas", "sessions"), Dir: true},
		{Path: filepath.Join(root, "Secrets"), Dir: true},
		{Path: filepath.Join(root, "certs", "k.pem")},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("matches:\n got %v\nwant %v", got, want)
	}
}

// A / inside braces must not split a segment: the halves are no valid
// pattern and would hide nothing.
func TestWalkDeny_BraceWithSlash(t *testing.T) {
	root := t.TempDir()
	for i := range 20 {
		mkTree(t, root, "aaa/"+strconv.Itoa(i))
	}
	mkTree(t, root, ".env", "config/secret.json", "config/other.json")
	want := []denyMatch{
		{Path: filepath.Join(root, ".env")},
		{Path: filepath.Join(root, "config", "secret.json")},
	}
	for _, max := range []int{walkMaxEntries, 3} {
		got, _ := walkDeny(root, []string{"{.env,config/secret.json}"}, max, walkMaxTime)
		slices.SortFunc(got, func(a, b denyMatch) int { return strings.Compare(a.Path, b.Path) })
		if !slices.Equal(got, want) {
			t.Fatalf("cap %d:\n got %v\nwant %v", max, got, want)
		}
	}
}

func TestExpandSlashBraces(t *testing.T) {
	for _, c := range []struct {
		in   string
		want []string
	}{
		{"{.env,config/secret.json}", []string{".env", "config/secret.json"}},
		{"a/{b,c/d}/**", []string{"a/b/**", "a/c/d/**"}},
		{"*.{pem,key}", []string{"*.{pem,key}"}},
		{"{a,{b/c,d}}", []string{"a", "b/c", "d"}},
		{"x{1,2/3}y{4,5/6}", []string{"x1y4", "x1y5/6", "x2/3y4", "x2/3y5/6"}},
	} {
		got, ok := expandSlashBraces(c.in)
		if !ok || !slices.Equal(got, c.want) {
			t.Errorf("%s: got %q %v, want %q", c.in, got, ok, c.want)
		}
	}
	for _, bad := range []string{"{a,b/c", `\{a/b}`} {
		if _, ok := expandSlashBraces(bad); ok {
			t.Errorf("%s: want not ok", bad)
		}
	}
}
