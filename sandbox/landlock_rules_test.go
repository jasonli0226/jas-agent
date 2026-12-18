//go:build linux

package sandbox

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
)

type landlockTree struct {
	home, root, ssh, jas string
	spec                 Spec
}

func newLandlockTree(t *testing.T) landlockTree {
	t.Helper()
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	assert.NoErr(t, err)
	home := filepath.Join(tmp, "home")
	tr := landlockTree{
		home: home,
		root: filepath.Join(home, "projects", "proj"),
		ssh:  filepath.Join(home, ".ssh"),
		jas:  filepath.Join(home, ".jas"),
	}
	for _, d := range []string{tr.root, tr.ssh, tr.jas, filepath.Join(home, "outside")} {
		assert.NoErr(t, os.MkdirAll(d, 0o755))
	}
	assert.NoErr(t, os.WriteFile(filepath.Join(tr.ssh, "k"), []byte(secretBody), 0o600))
	assert.NoErr(t, os.WriteFile(filepath.Join(tr.jas, "auth"), []byte(secretBody), 0o600))
	assert.NoErr(t, os.WriteFile(filepath.Join(home, ".bashrc"), []byte("rc"), 0o644))
	tr.spec = Spec{
		Root:     tr.root,
		Writable: []string{tr.root},
		DenyDirs: []string{tr.ssh, tr.jas},
	}
	return tr
}

func allRulePaths(r landlockRules) []string {
	return slices.Concat(r.RODirs, r.ROFiles, r.RWDirs, r.RWFiles)
}

func TestLandlockRules_NoAncestorOfDeny(t *testing.T) {
	tr := newLandlockTree(t)
	// Links that would grant a deny folder through another name, and a
	// cycle back to the home folder.
	assert.NoErr(t, os.Symlink(tr.ssh, filepath.Join(tr.home, "ssh-link")))
	assert.NoErr(t, os.Symlink(filepath.Join(tr.ssh, "k"), filepath.Join(tr.home, "key-link")))
	assert.NoErr(t, os.Symlink(tr.home, filepath.Join(tr.home, "self")))
	assert.NoErr(t, os.Symlink(filepath.Dir(tr.home), filepath.Join(tr.home, "up")))
	// A deny folder spelled through a symlink, as BuildSpec lists both.
	alias := filepath.Join(filepath.Dir(tr.home), "home-alias")
	assert.NoErr(t, os.Symlink(tr.home, alias))
	tr.spec.DenyDirs = append(tr.spec.DenyDirs, filepath.Join(alias, ".ssh"))

	r, err := buildLandlockRules(tr.spec)
	assert.NoErr(t, err)
	paths := allRulePaths(r)
	if len(paths) == 0 {
		t.Fatal("no rules")
	}
	for _, p := range paths {
		res, err := filepath.EvalSymlinks(p)
		if err != nil {
			res = p
		}
		for _, d := range tr.spec.DenyDirs {
			if within(p, d) || within(d, p) || within(res, d) || within(d, res) {
				t.Errorf("rule %s (resolves to %s) overlaps deny folder %s", p, res, d)
			}
		}
	}
}

func TestLandlockRules_SiblingsGranted(t *testing.T) {
	tr := newLandlockTree(t)
	r, err := buildLandlockRules(tr.spec)
	assert.NoErr(t, err)
	if !slices.Contains(r.RODirs, filepath.Join(tr.home, "projects")) {
		t.Errorf("projects not granted: %v", r.RODirs)
	}
	if !slices.Contains(r.ROFiles, filepath.Join(tr.home, ".bashrc")) {
		t.Errorf(".bashrc not granted: %v", r.ROFiles)
	}
	for _, p := range allRulePaths(r) {
		if p == tr.home || p == tr.ssh || p == tr.jas || p == "/" {
			t.Errorf("rule on %s", p)
		}
	}
}

func TestLandlockRules_RootWritable(t *testing.T) {
	tr := newLandlockTree(t)
	file := filepath.Join(tr.home, "outside", "log")
	assert.NoErr(t, os.WriteFile(file, nil, 0o644))
	tr.spec.Writable = append(tr.spec.Writable, file, filepath.Join(tr.home, "missing"))
	r, err := buildLandlockRules(tr.spec)
	assert.NoErr(t, err)
	if !slices.Contains(r.RWDirs, tr.root) {
		t.Errorf("root not writable: %v", r.RWDirs)
	}
	if !slices.Contains(r.RWFiles, file) {
		t.Errorf("writable file not granted as a file: %v", r.RWFiles)
	}
	if slices.Contains(allRulePaths(r), filepath.Join(tr.home, "missing")) {
		t.Error("missing writable path granted")
	}
	if _, err := os.Stat("/dev/null"); err == nil && !slices.Contains(r.RWFiles, "/dev/null") {
		t.Errorf("/dev/null not writable: %v", r.RWFiles)
	}
}

func TestLandlockRules_OtherTerminalsNotGranted(t *testing.T) {
	for _, deny := range [][]string{nil, newLandlockTree(t).spec.DenyDirs} {
		tr := newLandlockTree(t)
		tr.spec.DenyDirs = deny
		r, err := buildLandlockRules(tr.spec)
		assert.NoErr(t, err)
		for _, p := range allRulePaths(r) {
			if within(p, "/dev/pts") || within("/dev/pts", p) {
				t.Errorf("deny %v: rule %s reaches /dev/pts", deny, p)
			}
		}
		if _, err := os.Stat("/dev/tty"); err == nil && !slices.Contains(r.RWFiles, "/dev/tty") {
			t.Errorf("deny %v: /dev/tty not writable: %v", deny, r.RWFiles)
		}
	}
}

func TestLandlockRules_DenyInRootRefused(t *testing.T) {
	tr := newLandlockTree(t)
	tr.spec.DenyInRoot = true
	_, err := buildLandlockRules(tr.spec)
	if err == nil || !strings.Contains(err.Error(), "inside the project root") {
		t.Fatalf("want a deny-in-root error, got %v", err)
	}
}

// A writable grant overlapping a deny folder must never reach the kernel,
// even when the spec did not come from BuildSpec.
func TestLandlockRules_WritableOverDenyRefused(t *testing.T) {
	tr := newLandlockTree(t)
	tr.spec.Writable = append(tr.spec.Writable, tr.home)
	if _, err := buildLandlockRules(tr.spec); err == nil {
		t.Fatal("writable home accepted")
	}
}

// A writable path inside another adds nothing, and its parent is writable,
// so a command could swap it for a symlink to a deny folder before the
// helper opens it.
func TestLandlockRules_NestedWritableDropped(t *testing.T) {
	tr := newLandlockTree(t)
	inner := filepath.Join(tr.root, "build")
	assert.NoErr(t, os.MkdirAll(inner, 0o755))
	tr.spec.Writable = append(tr.spec.Writable, inner, tr.root)
	r, err := buildLandlockRules(tr.spec)
	assert.NoErr(t, err)
	if slices.Contains(allRulePaths(r), inner) {
		t.Errorf("nested writable %s granted on its own: %v", inner, r.RWDirs)
	}
	if got := writableRoots([]string{"/t", "/t/a", "/u", "/t/a/b", "/tx", "/t"}); !slices.Equal(got, []string{"/t", "/u", "/tx"}) {
		t.Errorf("writableRoots: %v", got)
	}
}

// A symlink made on an ancestor after the spec was built must not unhide
// the deny folder: the helper resolves each folder again.
func TestLandlockRules_DenyResolvedAgain(t *testing.T) {
	tr := newLandlockTree(t)
	alias := filepath.Join(filepath.Dir(tr.home), "home-alias")
	assert.NoErr(t, os.Symlink(tr.home, alias))
	tr.spec.DenyDirs = []string{filepath.Join(alias, ".ssh")}
	r, err := buildLandlockRules(tr.spec)
	assert.NoErr(t, err)
	for _, p := range allRulePaths(r) {
		if within(p, tr.ssh) || within(tr.ssh, p) {
			t.Errorf("rule %s overlaps %s", p, tr.ssh)
		}
	}
}

func TestLandlockRules_UnixOnlyRootAndTemp(t *testing.T) {
	tr := newLandlockTree(t)
	temp := filepath.Join(tr.home, "tmp")
	extra := filepath.Join(tr.home, "outside")
	assert.NoErr(t, os.MkdirAll(temp, 0o755))
	tr.spec.TempDir = temp
	tr.spec.Writable = append(tr.spec.Writable, temp, extra)
	r, err := buildLandlockRules(tr.spec)
	assert.NoErr(t, err)
	if !slices.Equal(r.UnixDirs, []string{tr.root, temp}) {
		t.Errorf("UnixDirs: %v", r.UnixDirs)
	}
}

func TestLandlockRules_UnixGrantSurvivesOtherSpellings(t *testing.T) {
	sep := string(filepath.Separator)
	cases := map[string]func(tr landlockTree, temp string) []string{
		"parent of temp":  func(tr landlockTree, temp string) []string { return []string{tr.root, filepath.Dir(temp)} },
		"trailing slash":  func(tr landlockTree, temp string) []string { return []string{tr.root + sep, temp + sep} },
		"only slash form": func(tr landlockTree, temp string) []string { return []string{temp + sep, tr.root + sep} },
	}
	for name, writable := range cases {
		t.Run(name, func(t *testing.T) {
			tr := newLandlockTree(t)
			temp := filepath.Join(tr.home, "outside", "tmp")
			assert.NoErr(t, os.MkdirAll(temp, 0o755))
			tr.spec.TempDir = temp
			tr.spec.Writable = writable(tr, temp)
			r, err := buildLandlockRules(tr.spec)
			assert.NoErr(t, err)
			slices.Sort(r.UnixDirs)
			want := []string{tr.root, temp}
			slices.Sort(want)
			if !slices.Equal(r.UnixDirs, want) {
				t.Errorf("UnixDirs: %v, want %v", r.UnixDirs, want)
			}
		})
	}
}
