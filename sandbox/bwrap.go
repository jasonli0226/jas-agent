package sandbox

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// bwrapSurfaces are the writable mounts bwrap makes on its own; both are
// fresh, discarded with the namespace and reach no host file.
var bwrapSurfaces = []string{"/dev (namespace)", "/proc (namespace)"}

// bwrapArgs is the bwrap argv (without the program name) that runs command
// under spec. Mount order is the security invariant: the deny mounts come
// after the writable binds, so a deny folder or file inside the root still
// wins over the root's read-write bind. Writable paths and deny folders
// missing on disk are skipped: bwrap fails on a missing bind source, and a
// missing folder has nothing to hide.
func bwrapArgs(spec Spec, matches []denyMatch, command string) []string {
	args := []string{"--ro-bind", "/", "/", "--dev", "/dev", "--proc", "/proc"}
	for _, w := range spec.Writable {
		if _, err := os.Stat(w); err == nil {
			args = append(args, "--bind", w, w)
		}
	}
	dirs, files := hideTargets(spec.DenyDirs, matches)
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
	return append(args, "--new-session", "--unshare-pid", "--die-with-parent", "--", "sh", "-c", command)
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
	return nil
}
