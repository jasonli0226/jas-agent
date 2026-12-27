package sandbox

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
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
	// ContainsIPC reports whether commands are kept from the services
	// most likely to act for them outside the sandbox: the D-Bus session
	// bus and agents under the runtime dir, sockets under the shared temp
	// folder (tmux, ssh-agent), X11 and other abstract sockets, container
	// engine sockets, and on macOS the launchd and AppleEvent launchers.
	// It is not every socket on the machine; Limits names what stays
	// reachable. A fact about this machine, probed once.
	ContainsIPC() bool
	// Limits lists what the backend cannot enforce on this machine, for
	// jas sandbox check; nil when it is unavailable.
	Limits() []string
}

// BackendNone is the recorded backend of a session whose commands nothing
// confines.
const BackendNone = "none"

// cacheVars maps each build-cache variable to its folder under the
// session's cache dir.
var cacheVars = []struct{ name, sub string }{
	{"GOCACHE", "go-build"},
	{"GOMODCACHE", "go-mod"},
	// Go's checksum-database cache lives in $GOPATH/pkg/sumdb, not under
	// GOMODCACHE: without it a toolchain download (GOTOOLCHAIN=auto) fails.
	{"GOPATH", "go-path"},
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
	// scanNoted makes the partial-scan note once per session however many
	// commands run concurrently.
	scanNoted atomic.Bool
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

// tempVars all name the temp folder; programs read different ones.
var tempVars = []string{"TMPDIR", "TMP", "TEMP"}

// Env points each build cache at the session's cache folder unless env
// already sets it inside a writable folder, and every temp variable at the
// private temp folder. An unset or inherited cache (dotfiles exporting
// GOCACHE=~/.cache/go-build) would land in the home, which the sandbox does
// not let commands write, and every build would fail; granting the home
// would let a sandboxed command poison caches unsandboxed builds trust. The
// temp variables are always overridden: the inherited value names the shared
// temp folder, outside the writable set.
// Both folders are (re)created on every call because deleting the cache is
// documented as safe. A failed create still sets the variables, so the
// command's own error names the folder rather than a home cache.
func (s *Session) Env(env []string) []string {
	if s.backend == nil {
		return env
	}
	out := slices.Clone(env)
	if s.spec.CacheDir != "" {
		_ = os.MkdirAll(s.spec.CacheDir, 0o700)
		for _, v := range cacheVars {
			val, ok := s.writableVar(env, v.name)
			if !ok {
				val = filepath.Join(s.spec.CacheDir, v.sub)
			}
			out = slices.DeleteFunc(out, func(kv string) bool {
				k, _, _ := strings.Cut(kv, "=")
				return sameVar(k, v.name)
			})
			out = append(out, v.name+"="+val)
		}
	}
	if s.spec.TempDir != "" {
		_ = os.MkdirAll(s.spec.TempDir, 0o700)
		out = slices.DeleteFunc(out, func(kv string) bool {
			k, _, _ := strings.Cut(kv, "=")
			return slices.ContainsFunc(tempVars, func(name string) bool { return sameVar(k, name) })
		})
		for _, name := range tempVars {
			out = append(out, name+"="+s.spec.TempDir)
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

// partialReporter is implemented by backends whose project deny scan can
// stop at a cap.
type partialReporter interface{ Partial() bool }

// ScanNote is the note, given once per session, that the project scan hit
// its cap so some `**` deny matches may not be hidden; "" otherwise.
func (s *Session) ScanNote() string {
	p, ok := s.backend.(partialReporter)
	if !ok || !p.Partial() || !s.scanNoted.CompareAndSwap(false, true) {
		return ""
	}
	return "sandbox: the project scan stopped at its cap, so some deny matches (such as **/*.pem) may not be hidden; run jas sandbox check"
}

// Summary is the chat's start line for the active backend; "" without one.
func (s *Session) Summary() string {
	if s.backend == nil {
		return ""
	}
	what := "home secrets hidden"
	if s.backend.Hides() == CoverHomeProject {
		what = "home + project secrets hidden"
	}
	return fmt.Sprintf("sandbox: %s (%s)", s.backend.Name(), what)
}

// Record is the sandbox object of session_started and session_resumed.
// Without a backend nothing is confined, so writable lists nothing rather
// than paths that would read as the only ones a command can write.
func (s *Session) Record() map[string]any {
	backend, hides := BackendNone, []string{}
	var writable []string
	if s.backend != nil {
		backend = s.backend.Name()
		hides = coverageNames(s.backend.Hides())
		if s.backend.ContainsIPC() {
			hides = append(hides, "ipc")
		}
		writable = slices.Concat(s.spec.Writable, s.backend.Surfaces())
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

// writableVar returns env's value for name when it is an absolute path
// inside a folder commands can write; Windows variable names ignore case. An
// empty or relative value is not writable: its meaning depends on the
// command's working directory. Env keeps only the returned entry, since with
// duplicates the one a program reads depends on its getenv.
func (s *Session) writableVar(env []string, name string) (string, bool) {
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		if !sameVar(k, name) || !filepath.IsAbs(v) {
			continue
		}
		for _, w := range s.spec.Writable {
			if within(w, absClean(v)) {
				return v, true
			}
		}
	}
	return "", false
}

func sameVar(a, b string) bool {
	return a == b || (runtime.GOOS == "windows" && strings.EqualFold(a, b))
}
