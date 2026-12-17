package sandbox

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/bmatcuk/doublestar/v4"
)

// bwrapSurfaces are the writable mounts bwrap makes on its own; all are
// fresh, discarded with the namespace and reach no host file.
var bwrapSurfaces = []string{"/dev (namespace)", "/proc (namespace)", "/tmp (namespace)"}

// sharedTemp is hidden behind an empty tmpfs: other programs' sockets live
// there (tmux, X11, ssh-agent), and a command that reaches tmux's server
// runs commands outside the sandbox.
const sharedTemp = "/tmp"

// bwrapHost is what bwrapArgs needs from the machine beyond the spec.
type bwrapHost struct {
	// runUser is /run/user/<uid> when it exists: the D-Bus session bus
	// and agent sockets live there, so it is hidden like /tmp.
	runUser string
	// helper is the jas binary that applies the Landlock signal and
	// abstract-socket scopes inside the namespace, "" when this kernel
	// lacks them; sh is the absolute shell it execs.
	helper, sh string
	// engineSockets are the container-engine sockets present on the host,
	// resolved; each is masked with /dev/null.
	engineSockets []string
}

// containerEngineSockets are root-equivalent: a command that reaches one
// can start a privileged container that mounts the host.
var containerEngineSockets = []string{"/run/docker.sock", "/var/run/docker.sock", "/run/podman/podman.sock"}

// presentSockets resolves each candidate that exists, once per target, so
// /var/run/docker.sock through the /var/run symlink is not masked twice.
func presentSockets(candidates []string, resolve func(string) (string, error)) []string {
	var out []string
	for _, c := range candidates {
		if r, err := resolve(c); err == nil {
			out = appendNew(out, r)
		}
	}
	return out
}

// bwrapArgs is the bwrap argv (without the program name) that runs command
// under spec. Mount order is the security invariant: the empty /tmp and
// runtime-dir tmpfs first, so a root or writable path under them is
// re-exposed by its own bind; then writable binds, then the self-binds of
// the hidden targets' parents in the root, then the deny mounts, so a deny
// folder or file inside the root still wins over the root's read-write
// bind. Container-engine sockets are masked before the writable binds, so
// a root or grant above one still binds. Writable paths and deny folders missing on disk are skipped: bwrap
// fails on a missing bind source, and a missing folder has nothing to hide.
func bwrapArgs(spec Spec, matches []denyMatch, h bwrapHost, command string) []string {
	args := []string{"--ro-bind", "/", "/", "--dev", "/dev", "--proc", "/proc", "--tmpfs", sharedTemp}
	hidden := []string{sharedTemp}
	if h.runUser != "" {
		args = append(args, "--tmpfs", h.runUser)
		hidden = append(hidden, h.runUser)
	}
	if h.helper != "" && insideAny(hidden, h.helper) {
		args = append(args, "--ro-bind", h.helper, h.helper)
	}
	for _, sock := range h.engineSockets {
		args = append(args, "--ro-bind", "/dev/null", sock)
	}
	for _, w := range spec.Writable {
		if _, err := os.Stat(w); err == nil {
			args = append(args, "--bind", w, w)
		}
	}
	dirs, files := hideTargets(spec.DenyDirs, matches)
	for _, a := range ancestorsInRoot(spec.Root, slices.Concat(dirs, files)) {
		args = append(args, "--bind", a, a)
	}
	for _, d := range dirs {
		args = append(args, "--tmpfs", d, "--remount-ro", d)
	}
	for _, f := range files {
		args = append(args, "--ro-bind", "/dev/null", f)
	}
	// --new-session drops jas's controlling terminal, so the command cannot
	// push keystrokes into jas with TIOCSTI. That takes the command out of
	// jas's process group, so --unshare-pid makes the group kill still
	// reach it: bwrap stays in the group, and when it dies its namespace's
	// init dies (--die-with-parent) and the kernel kills the whole namespace.
	args = append(args, "--new-session", "--unshare-pid", "--die-with-parent", "--")
	// The network namespace is shared, so abstract sockets (X11) outside
	// the sandbox stay reachable unless the helper scopes them.
	if h.helper != "" {
		args = append(args, h.helper, helperArg, scopeOnlyArg, "--", h.sh)
	}
	return append(args, "sh", "-c", command)
}

// hideTargets splits the existing deny folders and the walk's matches into
// directories (an empty read-only tmpfs) and files (/dev/null). A target
// inside a hidden directory is dropped: it is hidden already, and its mount
// point cannot be created in the read-only tmpfs, which would fail every
// command.
func hideTargets(denyDirs []string, matches []denyMatch) (dirs, files []string) {
	all := make([]denyMatch, 0, len(denyDirs)+len(matches))
	for _, d := range denyDirs {
		if fi, err := os.Stat(d); err == nil {
			all = append(all, denyMatch{Path: filepath.Clean(d), Dir: fi.IsDir()})
		}
	}
	for _, m := range matches {
		all = append(all, denyMatch{Path: filepath.Clean(m.Path), Dir: m.Dir})
	}
	var allDirs []string
	for _, m := range all {
		if m.Dir {
			allDirs = appendNew(allDirs, m.Path)
		}
	}
	for _, d := range allDirs {
		if !insideAny(allDirs, d) {
			dirs = append(dirs, d)
		}
	}
	for _, m := range all {
		if !m.Dir && !insideAny(dirs, m.Path) {
			files = appendNew(files, m.Path)
		}
	}
	return dirs, files
}

// ancestorsInRoot lists, parent first, each folder strictly between root
// and a target inside it. bwrapArgs binds each onto itself (read-write, so
// writes beside the target still work) because a mount point cannot be
// renamed or removed: otherwise one command could rename .jas to .jas2,
// and the next command's walk would no longer match .jas/sessions/**,
// leaving the session records readable and forgeable.
func ancestorsInRoot(root string, targets []string) []string {
	var out []string
	rootList := []string{root}
	for _, t := range targets {
		if !insideAny(rootList, t) {
			continue
		}
		rel, err := filepath.Rel(root, t)
		if err != nil {
			continue
		}
		p := root
		parts := strings.Split(rel, string(filepath.Separator))
		for _, part := range parts[:len(parts)-1] {
			p = filepath.Join(p, part)
			out = appendNew(out, p)
		}
	}
	return out
}

// insideAny reports whether p sits strictly inside one of dirs. It compares
// case-sensitively, unlike within: on Linux .SSH is not .ssh, and treating
// it as hidden would leave it readable.
func insideAny(dirs []string, p string) bool {
	return slices.ContainsFunc(dirs, func(d string) bool {
		return strings.HasPrefix(p, strings.TrimSuffix(d, string(filepath.Separator))+string(filepath.Separator))
	})
}

// checkBwrapSpec refuses a root inside a deny folder: the folder's tmpfs
// would cover the whole project, and leaving it out would expose the
// folder, so neither silent choice is acceptable.
func checkBwrapSpec(spec Spec) error {
	for _, d := range spec.DenyDirs {
		if within(d, spec.Root) {
			return fmt.Errorf("bwrap: project root %s is inside deny folder %s", spec.Root, d)
		}
	}
	for _, p := range spec.Patterns {
		if !doublestar.ValidatePattern(strings.ToLower(p)) {
			return fmt.Errorf("bwrap: deny pattern %q is not a valid pattern; it would hide nothing", p)
		}
	}
	return nil
}
