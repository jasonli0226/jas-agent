package receipt

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jasonli0226/jas-agent/internal/assert"
)

// writeSession writes home/sessions/<id>/events.jsonl with mtime age ago.
func writeSession(t *testing.T, home, id string, start map[string]any, age time.Duration) string {
	t.Helper()
	p := filepath.Join(home, "sessions", id, "events.jsonl")
	assert.NoErr(t, os.MkdirAll(filepath.Dir(p), 0o700))
	assert.NoErr(t, os.WriteFile(p, []byte((&logBuilder{}).add("session_started", start).String()), 0o600))
	when := time.Now().Add(-age)
	assert.NoErr(t, os.Chtimes(p, when, when))
	return p
}

func TestResolve_LatestByMtime(t *testing.T) {
	home := t.TempDir()
	writeSession(t, home, "20261221T100000-ffffff", nil, time.Hour)
	want := writeSession(t, home, "20261221T100000-000000", nil, time.Minute)
	got, err := Resolve(home, "latest")
	assert.NoErr(t, err)
	assert.Eq(t, got, want)
}

func TestResolve_LatestSkipsBootstrapAndDream(t *testing.T) {
	home := t.TempDir()
	want := writeSession(t, home, "20261221T090000-aaaaaa", nil, 3*time.Minute)
	writeSession(t, home, "20261221T091000-bbbbbb", m{"dream": m{"id": "d1"}}, 2*time.Minute)
	writeSession(t, home, "20261221T092000-cccccc", m{"bootstrap": m{"dry_run": false}}, time.Minute)
	got, err := Resolve(home, "latest")
	assert.NoErr(t, err)
	assert.Eq(t, got, want)
}

func TestResolve_LatestIgnoresTaskLogs(t *testing.T) {
	home := t.TempDir()
	want := writeSession(t, home, "20261221T090000-aaaaaa", nil, time.Hour)
	task := filepath.Join(home, "sessions", "20261221T090000-aaaaaa", "tasks", "1.events.jsonl")
	assert.NoErr(t, os.MkdirAll(filepath.Dir(task), 0o700))
	assert.NoErr(t, os.WriteFile(task, []byte((&logBuilder{}).add("session_started", nil).String()), 0o600))
	got, err := Resolve(home, "latest")
	assert.NoErr(t, err)
	assert.Eq(t, got, want)
}

func TestResolve_LatestEmpty(t *testing.T) {
	_, err := Resolve(t.TempDir(), "latest")
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
	assert.Contains(t, err.Error(), "no sessions under")
}

func TestResolve_ID(t *testing.T) {
	home := t.TempDir()
	want := writeSession(t, home, "20261221T100000-abc123", nil, 0)
	got, err := Resolve(home, "20261221T100000-abc123")
	assert.NoErr(t, err)
	assert.Eq(t, got, want)
}

func TestResolve_UnknownID(t *testing.T) {
	_, err := Resolve(t.TempDir(), "nope")
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
	assert.Contains(t, err.Error(), "no session nope under")
}

func TestResolve_Path(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	assert.NoErr(t, os.WriteFile("run.jsonl", []byte("{}\n"), 0o600))
	got, err := Resolve(t.TempDir(), "run.jsonl")
	assert.NoErr(t, err)
	assert.Eq(t, got, "run.jsonl")
	got, err = Resolve(t.TempDir(), "./run.jsonl")
	assert.NoErr(t, err)
	assert.Eq(t, got, "./run.jsonl")
	_, err = Resolve(t.TempDir(), "./missing.jsonl")
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestResolve_DotIDIsNotASession(t *testing.T) {
	home := t.TempDir()
	assert.NoErr(t, os.WriteFile(filepath.Join(home, "events.jsonl"), []byte("{}\n"), 0o600))
	for _, ref := range []string{".", ".."} {
		if _, err := Resolve(home, ref); !errors.Is(err, ErrNotFound) {
			t.Errorf("Resolve(%q) err = %v, want ErrNotFound", ref, err)
		}
	}
}

// countingReader counts the bytes read through it.
type countingReader struct {
	r io.Reader
	n int
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += n
	return n, err
}

func TestEachEvent_StopEndsReading(t *testing.T) {
	b := (&logBuilder{}).add("session_started", nil)
	for range 20000 {
		b.add("usage", m{"prompt_tokens": 1})
	}
	cr := &countingReader{r: b.reader()}
	_, err := eachEvent(cr, func(int, header, []byte) bool { return false })
	assert.NoErr(t, err)
	if total := len(b.String()); cr.n > total/4 {
		t.Fatalf("read %d of %d bytes after the callback stopped", cr.n, total)
	}
}
