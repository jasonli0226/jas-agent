package sandbox

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/jasonli0226/jas-agent/core"
)

// SpecInput is what a session knows when it builds its sandbox spec. Paths
// are as spelled; BuildSpec resolves them.
type SpecInput struct {
	Root, Home, JasHome, TempDir string
	// Deny is the session's ExecPolicy.Deny: relative patterns such as
	// .jas/sessions/**, plus absolute folder patterns (a moved jas home,
	// stale worktrees).
	Deny []string
	// Writable is the raw sandbox_writable setting.
	Writable []string
	// CacheBase is os.UserCacheDir(); "" disables the build-cache folder.
	CacheBase string
}

// Spec is the backend-neutral confinement a session's sandboxed commands
// run under.
type Spec struct {
	Root     string
	Writable []string
	// DenyDirs holds every absolute deny folder in both spellings when a
	// symlink makes them differ, so a backend hides the folder whichever
	// path a command uses.
	DenyDirs []string
	// Patterns are the project-relative deny patterns.
	Patterns []string
	CacheDir string
	// TempDir is the resolved private temp folder (PrivateTempDir), never
	// the shared /tmp; "" when none. Commands reach UNIX sockets only there
	// and in the root.
	TempDir string
	// DenyInRoot is set when a deny folder and the root overlap; Landlock
	// cannot hide a folder inside a tree it grants, so it refuses then.
	DenyInRoot bool
}

const (
	homePrefix = "~/"
	dirSuffix  = "/**"
	globMeta   = "*?[{"
	// maxLinkHops bounds symlink chains resolve follows by hand, as the
	// kernel's own ELOOP limit does.
	maxLinkHops = 40
)

// BuildSpec resolves the deny floor, the session's deny patterns and the
// writable grants into a Spec. Security invariant: no writable path is,
// contains or sits inside a deny folder, checked on resolved paths, so a
// symlink cannot turn a grant into write access to ~/.ssh or the jas home.
func BuildSpec(in SpecInput) (Spec, error) {
	if in.Root == "" {
		return Spec{}, errors.New("sandbox: no project root")
	}
	if !filepath.IsAbs(in.Home) {
		return Spec{}, fmt.Errorf("sandbox: home folder %q is not absolute", in.Home)
	}
	denyDirs, patterns, err := denyFolders(in)
	if err != nil {
		return Spec{}, err
	}
	s := Spec{Root: resolve(absClean(in.Root)), DenyDirs: denyDirs, Patterns: patterns}
	if err := checkSharedIPC("project root", s.Root); err != nil {
		return Spec{}, err
	}
	s.DenyInRoot = len(overlaps(s.Root, denyDirs)) > 0

	s.Writable = []string{s.Root}
	if in.TempDir != "" {
		s.TempDir = resolve(absClean(in.TempDir))
		if s.Writable, err = grant(s.Writable, "temp dir", s.TempDir, denyDirs); err != nil {
			return Spec{}, err
		}
	}
	if in.CacheBase != "" {
		s.CacheDir = CacheDir(in.CacheBase, s.Root)
		if s.Writable, err = grant(s.Writable, "sandbox cache dir", resolve(s.CacheDir), denyDirs); err != nil {
			return Spec{}, err
		}
	}
	for _, w := range in.Writable {
		abs, ok := expandHome(w, in.Home)
		if !ok {
			return Spec{}, fmt.Errorf("sandbox_writable: %s: must be absolute or start with ~/", w)
		}
		if s.Writable, err = grant(s.Writable, "sandbox_writable: "+w, resolve(abs), denyDirs); err != nil {
			return Spec{}, err
		}
	}
	return s, nil
}

// denyFolders splits the floor and the session patterns into absolute
// folders (each in both spellings) and project-relative patterns.
func denyFolders(in SpecInput) (dirs, patterns []string, err error) {
	var spelled []string
	for _, p := range slices.Concat(core.DenyFloor, in.Deny) {
		dir, abs, err := folderOf(p, in.Home)
		if err != nil {
			return nil, nil, err
		}
		if !abs {
			patterns = appendNew(patterns, p)
			continue
		}
		spelled = append(spelled, dir)
	}
	if in.JasHome != "" {
		spelled = append(spelled, absClean(in.JasHome))
	}
	for _, d := range spelled {
		dirs = appendNew(dirs, d)
		dirs = appendNew(dirs, resolve(d))
	}
	return dirs, patterns, nil
}

// folderOf reads an absolute or ~/ deny pattern as the folder it denies.
// A pattern a folder cannot express is an error rather than dropped, so the
// sandbox never silently hides less than the file tools refuse.
func folderOf(p, home string) (dir string, abs bool, err error) {
	path, ok := expandHome(filepath.FromSlash(p), home)
	if !ok {
		return "", false, nil
	}
	base := strings.TrimSuffix(filepath.ToSlash(path), dirSuffix)
	if strings.ContainsAny(base, globMeta) {
		return "", true, fmt.Errorf("sandbox: deny pattern %q is not a folder the sandbox can hide", p)
	}
	return filepath.Clean(filepath.FromSlash(base)), true, nil
}

// grant appends a resolved writable path, refusing one that overlaps a deny
// folder and naming every folder it overlaps.
func grant(writable []string, what, resolved string, denyDirs []string) ([]string, error) {
	if err := checkSharedIPC(what, resolved); err != nil {
		return nil, err
	}
	if hit := overlaps(resolved, denyDirs); len(hit) > 0 {
		return nil, fmt.Errorf("%s: %s overlaps deny folder %s", what, resolved, strings.Join(hit, ", "))
	}
	return appendNew(writable, resolved), nil
}

// sharedIPCDirs are where other programs' sockets live: the shared temp
// folder (tmux, ssh-agent, X11) and the runtime dirs (the D-Bus session
// bus, container engines), each spelled and resolved.
func sharedIPCDirs() []string {
	dirs := []string{absClean(os.TempDir())}
	if runtime.GOOS != "windows" {
		dirs = append(dirs, "/tmp", "/run", "/var/run", filepath.Join("/run/user", strconv.Itoa(os.Getuid())))
	}
	var out []string
	for _, d := range dirs {
		out = appendNew(out, d)
		out = appendNew(out, resolve(d))
	}
	return out
}

// checkSharedIPC refuses a writable path that is or contains a shared IPC
// folder. Security invariant: such a grant binds the real folder over
// bwrap's empty tmpfs, putting tmux, ssh-agent and the session bus back in
// reach while the backend still reports IPC contained. Paths strictly
// inside one (a project under /tmp) stay allowed.
func checkSharedIPC(what, resolved string) error {
	for _, d := range sharedIPCDirs() {
		if within(resolved, d) {
			return fmt.Errorf("%s: %s is or contains the shared folder %s, where other programs' sockets live", what, resolved, d)
		}
	}
	return nil
}

// overlaps lists the deny folders that are, contain or sit inside path.
func overlaps(path string, denyDirs []string) []string {
	var hit []string
	for _, d := range denyDirs {
		if within(d, path) || within(path, d) {
			hit = append(hit, d)
		}
	}
	return hit
}

// within reports whether child is parent or inside it. It compares
// case-folded because macOS and Windows filesystems are case-insensitive:
// ~/.SSH there is ~/.ssh. On Linux that only over-refuses,
// which is safe here; insideAny (bwrap.go) decides what gets hidden and
// must stay case-sensitive, so do not normalize the two.
func within(parent, child string) bool {
	parent, child = strings.ToLower(filepath.Clean(parent)), strings.ToLower(filepath.Clean(child))
	if parent == child {
		return true
	}
	if !strings.HasSuffix(parent, string(filepath.Separator)) {
		parent += string(filepath.Separator)
	}
	return strings.HasPrefix(child, parent)
}

// expandHome turns an absolute, ~ or ~/ path into a cleaned absolute one;
// ok is false for a relative path.
func expandHome(p, home string) (string, bool) {
	switch {
	case p == "~":
		return filepath.Clean(home), true
	case strings.HasPrefix(p, homePrefix) || strings.HasPrefix(p, "~"+string(filepath.Separator)):
		return filepath.Join(home, p[len(homePrefix):]), true
	case filepath.IsAbs(p) || strings.HasPrefix(p, "/"):
		return filepath.Clean(p), true
	}
	return "", false
}

func absClean(p string) string {
	if abs, err := filepath.Abs(p); err == nil {
		return abs
	}
	return filepath.Clean(p)
}

// resolve follows symlinks through the longest existing prefix of p and
// through a dangling final link, so a path that does not exist yet still
// resolves to where it would be created.
func resolve(p string) string {
	return resolveHops(filepath.Clean(p), 0)
}

func resolveHops(p string, hops int) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	parent := filepath.Dir(p)
	if parent == p {
		return p
	}
	joined := filepath.Join(resolveHops(parent, hops), filepath.Base(p))
	target, err := os.Readlink(joined)
	if err != nil || hops >= maxLinkHops {
		return joined
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(joined), target)
	}
	return resolveHops(filepath.Clean(target), hops+1)
}

func appendNew(list []string, s string) []string {
	if slices.Contains(list, s) {
		return list
	}
	return append(list, s)
}
