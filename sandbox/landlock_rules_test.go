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
