//go:build unix

package main

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/jasonli0226/jas-agent/internal/assert"
	"github.com/jasonli0226/jas-agent/scenario"
	"github.com/jasonli0226/jas-agent/settings"
)

// within fails the test when f has not returned after a few seconds: a FIFO
// opened for reading blocks until a writer appears, which never happens here.
func within(t *testing.T, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { f(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("blocked on a FIFO")
	}
}

func TestReadScenarioFile_FIFOFailsFast(t *testing.T) {
	root := t.TempDir()
	assert.NoErr(t, os.MkdirAll(filepath.Join(root, ".jas"), 0o755))
	assert.NoErr(t, syscall.Mkfifo(filepath.Join(root, scenario.File), 0o644))
	within(t, func() {
		b, err := readScenarioFile(root)
		if err == nil || b == nil {
			t.Errorf("got %v, %v; want a present scenario and an error", b, err)
		}
	})
}

func TestReadScenarioFile_OversizedFails(t *testing.T) {
	root := t.TempDir()
	assert.NoErr(t, os.MkdirAll(filepath.Join(root, ".jas"), 0o755))
	f, err := os.Create(filepath.Join(root, scenario.File))
	assert.NoErr(t, err)
	assert.NoErr(t, f.Truncate(scenario.MaxFileBytes+1))
	assert.NoErr(t, f.Close())
	b, err := readScenarioFile(root)
	if err == nil || b == nil {
		t.Fatalf("got %d bytes, %v; want a present scenario and an error", len(b), err)
	}
	assert.Contains(t, err.Error(), "larger than")
}

func TestProjectSettings_FIFOFailsFast(t *testing.T) {
	root := t.TempDir()
	assert.NoErr(t, os.MkdirAll(filepath.Join(root, ".jas"), 0o755))
	assert.NoErr(t, syscall.Mkfifo(settings.ProjectConfigPath(root), 0o644))
	within(t, func() {
		if got := readProjectSettings(root); len(got) != 0 {
			t.Errorf("readProjectSettings = %v, want none", got)
		}
		if _, err := settings.LoadLayers(t.TempDir(), root); err == nil {
			t.Error("LoadLayers: want an error for a FIFO config")
		}
	})
}
