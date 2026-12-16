package sandbox

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// Backend is one OS confinement mechanism.
type Backend interface {
	Name() string
	Hides() Coverage
	// Surfaces lists writable surfaces the backend adds on its own, for the
	// record, e.g. "/dev (namespace)".
	Surfaces() []string
	// Available is nil when the backend is usable here; its error text
	// goes to jas sandbox check and the startup notice.
	Available() error
	Wrap(cmd *exec.Cmd, spec Spec) error
}

const backendNone = "none"

// cacheVars maps each build-cache variable to its folder under the
// session's cache dir.
var cacheVars = []struct{ name, sub string }{
	{"GOCACHE", "go-build"},
	{"GOMODCACHE", "go-mod"},
	{"npm_config_cache", "npm"},
	{"YARN_CACHE_FOLDER", "yarn"},
	{"PIP_CACHE_DIR", "pip"},
	{"XDG_CACHE_HOME", "xdg"},
}

// Session is a session's resolved sandbox; it implements core.Sandboxer.
// With a nil backend nothing is confined, so it adds no cache variables
// and never reports a wall.
type Session struct {
	level   Level
	spec    Spec
	backend Backend
	note    string
}

// NewSession builds a session's sandbox; b nil runs commands unconfined.
// note says why the level fell back, for the record.
func NewSession(level Level, spec Spec, b Backend, note string) *Session {
	return &Session{level: level, spec: spec, backend: b, note: note}
}

// Wrap confines cmd with the backend; a no-op without one.
func (s *Session) Wrap(cmd *exec.Cmd) error {
	if s.backend == nil {
		return nil
	}
	return s.backend.Wrap(cmd, s.spec)
}

// Env points the build caches env does not already set at the session's
// cache folder. Unset caches would otherwise land in the home, which the
// sandbox does not let commands write; granting those would let a
// sandboxed command poison caches unsandboxed builds trust. The folder is
// (re)created on every call because deleting it is documented as safe. A
// failed create still sets the variables, so the command's own error names
// the folder rather than a home cache.
func (s *Session) Env(env []string) []string {
	if s.backend == nil || s.spec.CacheDir == "" {
		return env
	}
	_ = os.MkdirAll(s.spec.CacheDir, 0o700)
	out := slices.Clone(env)
	for _, v := range cacheVars {
		if !hasVar(env, v.name) {
			out = append(out, v.name+"="+filepath.Join(s.spec.CacheDir, v.sub))
		}
	}
	return out
}

// WallNote is the note for output that shows the sandbox's wall.
func (s *Session) WallNote(output string) string {
	if s.backend == nil {
		return ""
	}
	return wallNote(output, s.spec.Writable)
}

// Record is the sandbox object of session_started and session_resumed.
func (s *Session) Record() map[string]any {
	backend, hides, writable := backendNone, []string{}, slices.Clone(s.spec.Writable)
	if s.backend != nil {
		backend = s.backend.Name()
		hides = coverageNames(s.backend.Hides())
		writable = append(writable, s.backend.Surfaces()...)
	}
	if writable == nil {
		writable = []string{}
	}
	return map[string]any{
		"level":    string(s.level),
		"backend":  backend,
		"hides":    hides,
		"writable": writable,
		"note":     s.note,
	}
}

func coverageNames(c Coverage) []string {
	switch c {
	case CoverHome:
		return []string{"home"}
	case CoverHomeProject:
		return []string{"home", "project"}
	}
	return []string{}
}

// hasVar reports whether env sets name; Windows variable names ignore case.
func hasVar(env []string, name string) bool {
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		if k == name || (runtime.GOOS == "windows" && strings.EqualFold(k, name)) {
			return true
		}
	}
	return false
}
