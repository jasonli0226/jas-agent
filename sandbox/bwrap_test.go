//go:build !windows

// No sandbox backend runs on Windows and the spec is never built there.

package sandbox

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
)

// bwrapFixture is a spec whose writable paths and deny folders exist, so
// bwrapArgs keeps every one of them.
func bwrapFixture(t *testing.T) (Spec, []denyMatch) {
	t.Helper()
	tmp := t.TempDir()
	root := filepath.Join(tmp, "proj")
	mkTree(t, root, ".env", "secrets/a")
	for _, d := range []string{"tmp", "cache", "home/.ssh", "home/.jas"} {
		assert.NoErr(t, os.MkdirAll(filepath.Join(tmp, d), 0o755))
	}
	spec := Spec{
		Root:     root,
		Writable: []string{root, filepath.Join(tmp, "tmp"), filepath.Join(tmp, "cache")},
		DenyDirs: []string{filepath.Join(tmp, "home/.ssh"), filepath.Join(tmp, "home/.jas")},
		Patterns: []string{".env*", "secrets/**"},
	}
	matches := []denyMatch{
		{Path: filepath.Join(root, ".env")},
		{Path: filepath.Join(root, "secrets"), Dir: true},
	}
	return spec, matches
}

// mounts lists each (flag, operands) mount in args before "--".
func mounts(t *testing.T, args []string) [][]string {
	t.Helper()
	arity := map[string]int{"--ro-bind": 2, "--bind": 2, "--dev": 1, "--proc": 1, "--tmpfs": 1, "--remount-ro": 1, "--new-session": 0, "--unshare-pid": 0, "--die-with-parent": 0}
	var out [][]string
	for i := 0; i < len(args); {
		if args[i] == "--" {
			return out
		}
		n, ok := arity[args[i]]
		if !ok || i+n >= len(args) {
			t.Fatalf("unexpected bwrap arg %q at %d in %q", args[i], i, args)
		}
		out = append(out, args[i:i+1+n])
		i += 1 + n
	}
	t.Fatalf("no -- in %q", args)
	return nil
}

func TestBwrapArgs_Order(t *testing.T) {
	spec, matches := bwrapFixture(t)
	sessions := filepath.Join(spec.Root, ".jas", "sessions")
	assert.NoErr(t, os.MkdirAll(sessions, 0o755))
	matches = append(matches, denyMatch{Path: sessions, Dir: true})
	args := bwrapArgs(spec, matches, bwrapHost{}, "echo hi")
	ms := mounts(t, args)
	assert.Eq(t, len(ms) > 3, true)
	if !slices.Equal(ms[0], []string{"--ro-bind", "/", "/"}) || !slices.Equal(ms[1], []string{"--dev", "/dev"}) || !slices.Equal(ms[2], []string{"--proc", "/proc"}) || !slices.Equal(ms[3], []string{"--tmpfs", "/tmp"}) {
		t.Fatalf("base mounts: %q", ms[:4])
	}
	// Groups in order: writable binds, ancestor self-binds, deny mounts.
	var binds []string
	lastBind, firstDeny := -1, len(ms)
	for i, m := range ms[4:] {
		i += 4
		switch {
		case m[0] == "--bind":
			lastBind = i
			binds = append(binds, m[1])
			assert.Eq(t, m[1], m[2])
		case m[0] == "--tmpfs" || m[0] == "--remount-ro" || (m[0] == "--ro-bind" && m[1] == "/dev/null"):
			firstDeny = min(firstDeny, i)
		}
	}
	want := append(slices.Clone(spec.Writable), filepath.Join(spec.Root, ".jas"))
	if !slices.Equal(binds, want) {
		t.Fatalf("binds:\n got %q\nwant %q", binds, want)
	}
	if firstDeny <= lastBind {
		t.Fatalf("a deny mount precedes a bind: %q", ms)
	}
	opts := ms[len(ms)-3:]
	if !slices.Equal(slices.Concat(opts...), []string{"--new-session", "--unshare-pid", "--die-with-parent"}) {
		t.Fatalf("options: %q", opts)
	}
	tail := args[len(args)-4:]
	if !slices.Equal(tail, []string{"--", "sh", "-c", "echo hi"}) {
		t.Fatalf("tail: %q", tail)
	}
	for _, d := range append(slices.Clone(spec.DenyDirs), matches[1].Path) {
		i := slices.IndexFunc(ms, func(m []string) bool { return m[0] == "--tmpfs" && m[1] == d })
		if i < 0 || !slices.Equal(ms[i+1], []string{"--remount-ro", d}) {
			t.Fatalf("dir %s not hidden read-only: %q", d, ms)
		}
	}
	if !slices.ContainsFunc(ms, func(m []string) bool {
		return slices.Equal(m, []string{"--ro-bind", "/dev/null", matches[0].Path})
	}) {
		t.Fatalf("file %s not hidden: %q", matches[0].Path, ms)
	}
}

func TestBwrapArgs_DirNeverDevNull(t *testing.T) {
	spec, matches := bwrapFixture(t)
	for _, m := range mounts(t, bwrapArgs(spec, matches, bwrapHost{}, "true")) {
		if m[0] == "--ro-bind" && m[1] == "/dev/null" && m[2] == matches[1].Path {
			t.Fatalf("dir %s bound to /dev/null", m[2])
		}
	}
}

func TestBwrapArgs_OddPaths(t *testing.T) {
	tmp := t.TempDir()
	root := filepath.Join(tmp, `my "proj" it's`)
	odd := filepath.Join(root, `a b/'q' "r".env`)
	mkTree(t, root, `a b/'q' "r".env`)
	spec := Spec{Root: root, Writable: []string{root}}
	cmd := `echo "it's" > 'x y'`
	args := bwrapArgs(spec, []denyMatch{{Path: odd}}, bwrapHost{}, cmd)
	assert.Eq(t, args[len(args)-1], cmd)
	if !slices.Contains(args, root) || !slices.Contains(args, odd) {
		t.Fatalf("odd paths split or changed: %q", args)
	}
}

func TestBwrapArgs_SkipsMissingPaths(t *testing.T) {
	spec, matches := bwrapFixture(t)
	gone := filepath.Join(t.TempDir(), "gone")
	spec.Writable = append(spec.Writable, gone)
	spec.DenyDirs = append(spec.DenyDirs, gone+"-deny")
	args := bwrapArgs(spec, matches, bwrapHost{}, "true")
	if slices.Contains(args, gone) || slices.Contains(args, gone+"-deny") {
		t.Fatalf("missing path mounted: %q", args)
	}
}

// A deny "folder" that is a file on disk cannot take a tmpfs.
func TestBwrapArgs_DenyDirThatIsAFile(t *testing.T) {
	spec, matches := bwrapFixture(t)
	f := filepath.Join(t.TempDir(), "creds")
	assert.NoErr(t, os.WriteFile(f, nil, 0o600))
	spec.DenyDirs = append(spec.DenyDirs, f)
	ms := mounts(t, bwrapArgs(spec, matches, bwrapHost{}, "true"))
	if !slices.ContainsFunc(ms, func(m []string) bool { return slices.Equal(m, []string{"--ro-bind", "/dev/null", f}) }) {
		t.Fatalf("file deny folder not hidden as a file: %q", ms)
	}
}

// A mount inside a folder already hidden read-only would need a mount
// point bwrap cannot create there, failing every command; the folder
// hides it anyway.
func TestBwrapArgs_DropsMountsInsideHiddenDirs(t *testing.T) {
	spec, matches := bwrapFixture(t)
	jas := spec.DenyDirs[1]
	mkTree(t, jas, "sessions/s.jsonl", ".env")
	assert.NoErr(t, os.MkdirAll(filepath.Join(jas, "inner"), 0o755))
	spec.DenyDirs = append(spec.DenyDirs, filepath.Join(jas, "inner"))
	nested := []string{filepath.Join(jas, "inner"), filepath.Join(jas, ".env"), filepath.Join(jas, "sessions"), filepath.Join(matches[1].Path, "a")}
	matches = append(matches,
		denyMatch{Path: nested[1]},
		denyMatch{Path: nested[2], Dir: true},
		denyMatch{Path: nested[3]},
	)
	ms := mounts(t, bwrapArgs(spec, matches, bwrapHost{}, "true"))
	for _, m := range ms {
		if slices.Contains(nested, m[len(m)-1]) {
			t.Fatalf("mount inside a hidden folder: %q", m)
		}
	}
	if !slices.ContainsFunc(ms, func(m []string) bool { return slices.Equal(m, []string{"--tmpfs", jas}) }) {
		t.Fatalf("%s not hidden: %q", jas, ms)
	}
}

// On Linux .SSH is a different folder from .ssh; dropping it as "inside"
// the hidden .ssh would leave it readable.
func TestBwrapArgs_NestingIsCaseSensitive(t *testing.T) {
	spec, matches := bwrapFixture(t)
	upper := filepath.Join(filepath.Dir(spec.DenyDirs[0]), ".SSH")
	assert.NoErr(t, os.MkdirAll(filepath.Join(upper, "k"), 0o755))
	matches = append(matches, denyMatch{Path: filepath.Join(upper, "k"), Dir: true})
	ms := mounts(t, bwrapArgs(spec, matches, bwrapHost{}, "true"))
	if !slices.ContainsFunc(ms, func(m []string) bool { return slices.Equal(m, []string{"--tmpfs", filepath.Join(upper, "k")}) }) {
		t.Fatalf("%s dropped: %q", upper, ms)
	}
}

// Every folder between the root and a hidden target is bound onto itself,
// parent first, so renaming it fails and the next command's walk still
// finds the target under its denied name.
func TestBwrapArgs_AncestorSelfBinds(t *testing.T) {
	spec, matches := bwrapFixture(t)
	root := spec.Root
	mkTree(t, root, "a/b/c.pem", "x/y/.jas/auth", ".jas/sessions/s")
	spec.DenyDirs = append(spec.DenyDirs, filepath.Join(root, "x", "y", ".jas"))
	matches = append(matches,
		denyMatch{Path: filepath.Join(root, "a", "b", "c.pem")},
		denyMatch{Path: filepath.Join(root, ".jas", "sessions"), Dir: true},
		denyMatch{Path: filepath.Join(root, "a", "b2.pem")},
	)
	mkTree(t, root, "a/b2.pem")
	var binds []string
	for _, m := range mounts(t, bwrapArgs(spec, matches, bwrapHost{}, "true")) {
		if m[0] == "--bind" {
			binds = append(binds, m[1])
		}
	}
	got := binds[len(spec.Writable):]
	want := []string{
		filepath.Join(root, "x"), filepath.Join(root, "x", "y"),
		filepath.Join(root, "a"), filepath.Join(root, "a", "b"),
		filepath.Join(root, ".jas"),
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("ancestor binds:\n got %q\nwant %q", got, want)
	}
	for i, b := range binds[len(spec.Writable):] {
		if p := filepath.Dir(b); p != root && !slices.Contains(binds[len(spec.Writable):len(spec.Writable)+i], p) {
			t.Fatalf("%s bound before its parent %s: %q", b, p, binds)
		}
	}
}

// The empty /tmp and runtime-dir tmpfs come before every bind, so a root
// or writable path under /tmp is re-exposed by its own bind.
func TestBwrapArgs_HidesSharedTempAndRuntimeDir(t *testing.T) {
	spec, matches := bwrapFixture(t)
	runUser := t.TempDir()
	ms := mounts(t, bwrapArgs(spec, matches, bwrapHost{runUser: runUser}, "true"))
	tmpfs := func(d string) int {
		return slices.IndexFunc(ms, func(m []string) bool { return slices.Equal(m, []string{"--tmpfs", d}) })
	}
	firstBind := slices.IndexFunc(ms, func(m []string) bool { return m[0] == "--bind" })
	if i, j := tmpfs("/tmp"), tmpfs(runUser); i < 0 || j < 0 || i > firstBind || j > firstBind {
		t.Fatalf("/tmp at %d, %s at %d, first bind at %d: %q", i, runUser, j, firstBind, ms)
	}
	for _, m := range ms {
		if m[0] == "--remount-ro" && (m[1] == "/tmp" || m[1] == runUser) {
			t.Fatalf("%s read-only: commands that write /tmp would fail: %q", m[1], ms)
		}
	}
	if plain := mounts(t, bwrapArgs(spec, matches, bwrapHost{}, "true")); slices.ContainsFunc(plain, func(m []string) bool {
		return m[0] == "--tmpfs" && m[1] == runUser
	}) {
		t.Fatal("runtime dir hidden without one")
	}
}

func TestBwrapArgs_ScopeOnlyHelper(t *testing.T) {
	spec, matches := bwrapFixture(t)
	h := bwrapHost{helper: "/opt/jas/bin/jas", sh: "/usr/bin/sh"}
	args := bwrapArgs(spec, matches, h, "echo hi")
	want := []string{"--", h.helper, helperArg, scopeOnlyArg, "--", h.sh, "sh", "-c", "echo hi"}
	if tail := args[len(args)-len(want):]; !slices.Equal(tail, want) {
		t.Fatalf("tail:\n got %q\nwant %q", tail, want)
	}
	for _, m := range mounts(t, args) {
		if slices.Contains(m, h.helper) {
			t.Fatalf("helper outside the hidden folders bound: %q", m)
		}
	}
}

// A jas binary under /tmp (go run, go test) would vanish behind the /tmp
// tmpfs; it is bound back read-only before the writable binds and deny
// mounts, so a deny folder still wins over it.
func TestBwrapArgs_HelperUnderTmpBoundBack(t *testing.T) {
	spec, matches := bwrapFixture(t)
	h := bwrapHost{helper: "/tmp/go-build1/b001/jas.test", sh: "/usr/bin/sh"}
	ms := mounts(t, bwrapArgs(spec, matches, h, "true"))
	i := slices.IndexFunc(ms, func(m []string) bool { return slices.Equal(m, []string{"--ro-bind", h.helper, h.helper}) })
	firstBind := slices.IndexFunc(ms, func(m []string) bool { return m[0] == "--bind" })
	tmp := slices.IndexFunc(ms, func(m []string) bool { return slices.Equal(m, []string{"--tmpfs", "/tmp"}) })
	if i < 0 || i < tmp || i > firstBind {
		t.Fatalf("helper bind at %d, /tmp at %d, first bind at %d: %q", i, tmp, firstBind, ms)
	}
}

// A container-engine socket is root-equivalent, so each present one is
// masked; the /var/run spelling resolves to the /run one and is masked once.
func TestPresentSockets(t *testing.T) {
	links := map[string]string{"/run/docker.sock": "/run/docker.sock", "/var/run/docker.sock": "/run/docker.sock"}
	resolve := func(p string) (string, bool) {
		r, ok := links[p]
		return r, ok
	}
	eqList(t, presentSockets(containerEngineSockets, resolve), "/run/docker.sock")
	links["/run/podman/podman.sock"] = "/run/podman/podman.sock"
	eqList(t, presentSockets(containerEngineSockets, resolve), "/run/docker.sock", "/run/podman/podman.sock")
	delete(links, "/run/docker.sock")
	delete(links, "/var/run/docker.sock")
	eqList(t, presentSockets(containerEngineSockets, resolve), "/run/podman/podman.sock")
}

// Masks come after every bind, so a grant of /run cannot cover them, and
// only the present sockets are masked.
func TestBwrapArgs_MasksEngineSockets(t *testing.T) {
	spec, matches := bwrapFixture(t)
	ms := mounts(t, bwrapArgs(spec, matches, bwrapHost{engineSockets: []string{"/run/docker.sock"}}, "true"))
	mask := slices.IndexFunc(ms, func(m []string) bool { return slices.Equal(m, []string{"--ro-bind", "/dev/null", "/run/docker.sock"}) })
	lastBind := -1
	for i, m := range ms {
		if m[0] == "--bind" {
			lastBind = i
		}
	}
	if mask < 0 || mask < lastBind {
		t.Fatalf("mask at %d, last bind at %d: %q", mask, lastBind, ms)
	}
	for _, m := range mounts(t, bwrapArgs(spec, matches, bwrapHost{}, "true")) {
		if slices.Contains(m, "/run/docker.sock") || slices.Contains(m, "/run/podman/podman.sock") {
			t.Fatalf("absent socket masked: %q", m)
		}
	}
}
