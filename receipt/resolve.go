package receipt

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/jasonli0226/jas-agent/core"
)

// ErrNotFound wraps every Resolve failure to find a log.
var ErrNotFound = errors.New("log not found")

const (
	sessionsDir = "sessions"
	eventsFile  = "events.jsonl"
	latestRef   = "latest"
)

// Resolve turns a session id, "latest" or a file path into a log path.
// "latest" is the session log written most recently, as the resume picker
// orders them (ids sharing a UTC second order by their random suffix, so id
// order is not write order); jas bootstrap and jas dream logs are skipped.
func Resolve(home, ref string) (string, error) {
	dir := filepath.Join(home, sessionsDir)
	switch {
	case strings.ContainsAny(ref, `/\`) || strings.HasSuffix(ref, ".jsonl"):
		if _, err := os.Stat(ref); err != nil {
			return "", fmt.Errorf("%w: %s", ErrNotFound, ref)
		}
		return ref, nil
	case ref == latestRef:
		return latest(dir)
	case ref == "." || ref == "..":
		return "", fmt.Errorf("%w: no session %s under %s", ErrNotFound, ref, dir)
	}
	p := filepath.Join(dir, ref, eventsFile)
	if _, err := os.Stat(p); err != nil {
		return "", fmt.Errorf("%w: no session %s under %s", ErrNotFound, ref, dir)
	}
	return p, nil
}

func latest(dir string) (string, error) {
	entries, _ := os.ReadDir(dir) // a missing directory is the same as an empty one
	type cand struct {
		path  string
		mtime time.Time
	}
	var cands []cand
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		p := filepath.Join(dir, e.Name(), eventsFile)
		if fi, err := os.Stat(p); err == nil {
			cands = append(cands, cand{p, fi.ModTime()})
		}
	}
	sort.SliceStable(cands, func(i, j int) bool { return cands[i].mtime.After(cands[j].mtime) })
	for _, c := range cands {
		if !sideSession(c.path) {
			return c.path, nil
		}
	}
	return "", fmt.Errorf("%w: no sessions under %s", ErrNotFound, dir)
}

// sideSession reports whether the log's session_started marks a jas bootstrap
// or jas dream session; an unreadable log is not one.
func sideSession(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	side := false
	_, _ = eachEvent(f, func(_ int, h header, raw []byte) bool {
		if h.Type == core.EvSessionStarted {
			var p struct {
				Bootstrap json.RawMessage `json:"bootstrap"`
				Dream     json.RawMessage `json:"dream"`
			}
			_ = json.Unmarshal(raw, &p)
			side = present(p.Bootstrap) || present(p.Dream)
		}
		return false
	})
	return side
}

func present(v json.RawMessage) bool {
	v = bytes.TrimSpace(v)
	return len(v) > 0 && string(v) != "null"
}
