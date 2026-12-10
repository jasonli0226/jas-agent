package scenario

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/jasonli0226/jas-agent/internal/assert"
)

func skipNoSymlinks(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
}

func TestWalk_FindsExtensions(t *testing.T) {
	f, _ := scanTree(t, map[string]string{"notebooks/a.ipynb": "{}", "infra/main.tf": ""})
	assert.Eq(t, f.Source("glob:ipynb"), "notebooks/a.ipynb")
	assert.Eq(t, f.Source("glob:tf"), "infra/main.tf")
}

func TestWalk_SkipsDirs(t *testing.T) {
	f, _ := scanTree(t, map[string]string{"node_modules/x/a.tf": "", ".git/b.tf": "", ".jas/c.tf": ""})
	assert.Eq(t, f.Has("glob:tf"), false)
}

func TestWalk_DepthLimit(t *testing.T) {
	f, _ := scanTree(t, map[string]string{"a/b/c/d/e/f.tf": ""})
	assert.Eq(t, f.Has("glob:tf"), false)
	f, _ = scanTree(t, map[string]string{"a/b/c/f.tf": ""})
	assert.Eq(t, f.Has("glob:tf"), true)
}

func TestWalk_FileCap(t *testing.T) {
	old := walkFileCap
	walkFileCap = 5
	t.Cleanup(func() { walkFileCap = old })
	files := map[string]string{}
	for _, n := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j"} {
		files["x/"+n+".txt"] = ""
	}
	_, warn := scanTree(t, files)
	if len(warn) != 1 || !strings.Contains(warn[0], "scan stopped after 5 files") {
		t.Errorf("warnings = %q", warn)
	}
}

func TestWalk_SymlinkDirOutside(t *testing.T) {
	skipNoSymlinks(t)
	outside := t.TempDir()
	writeTree(t, outside, map[string]string{"x.tf": ""})
	root := t.TempDir()
	assert.NoErr(t, os.Symlink(outside, filepath.Join(root, "link")))
	f, _, err := Scan(root)
	assert.NoErr(t, err)
	assert.Eq(t, f.Has("glob:tf"), false)
}

func TestWalk_SymlinkLoop(t *testing.T) {
	skipNoSymlinks(t)
	root := t.TempDir()
	writeTree(t, root, map[string]string{"go.mod": "module x\n"})
	assert.NoErr(t, os.Symlink(".", filepath.Join(root, "loop")))
	f, _, err := Scan(root)
	assert.NoErr(t, err)
	assert.Eq(t, f.Has("file:go.mod"), true)
}

func TestScan_SymlinkToEnvNotRead(t *testing.T) {
	skipNoSymlinks(t)
	root := t.TempDir()
	writeTree(t, root, map[string]string{".env": `{"dependencies":{"leak":"1"}}`})
	assert.NoErr(t, os.Symlink(".env", filepath.Join(root, "package.json")))
	s := newScanner(root)
	var reads []string
	read := s.read
	s.read = func(abs string) ([]byte, error) {
		reads = append(reads, abs)
		return read(abs)
	}
	f, _, _ := s.scan()
	assert.Eq(t, len(reads), 0)
	assert.Eq(t, f.Has("dep:npm:leak"), false)
}

func TestScan_SymlinkOutsideRootNotRead(t *testing.T) {
	skipNoSymlinks(t)
	outside := t.TempDir()
	writeTree(t, outside, map[string]string{"go.mod": "module x\nrequire a.b/c v1\n"})
	root := t.TempDir()
	assert.NoErr(t, os.Symlink(filepath.Join(outside, "go.mod"), filepath.Join(root, "go.mod")))
	f, _, err := Scan(root)
	assert.NoErr(t, err)
	assert.Eq(t, f.Has("dep:go:a.b/c"), false)
}

func TestScan_FIFONotRead(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no FIFOs")
	}
	root := t.TempDir()
	if err := mkfifo(filepath.Join(root, "package.json")); err != nil {
		t.Skip("mkfifo:", err)
	}
	writeTree(t, root, map[string]string{"go.mod": "module x\n"})
	done := make(chan Facts, 1)
	go func() { f, _, _ := Scan(root); done <- f }()
	select {
	case f := <-done:
		assert.Eq(t, f.Has("file:package.json"), false)
		assert.Eq(t, f.Has("file:go.mod"), true)
	case <-time.After(5 * time.Second):
		t.Fatal("Scan blocked on a FIFO")
	}
}
