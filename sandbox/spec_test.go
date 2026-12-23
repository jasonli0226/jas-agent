//go:build !windows

// No sandbox backend runs on Windows and the spec is never built there.

package sandbox

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
)

// tree is a temp layout with a home, a jas home inside it and a project
// outside it; every path is resolved so macOS /var → /private/var does not
// skew comparisons.
type tree struct{ tmp, home, jasHome, root, temp string }

func newTree(t *testing.T) tree {
	t.Helper()
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	assert.NoErr(t, err)
	tr := tree{
		tmp:     tmp,
		home:    filepath.Join(tmp, "home"),
		jasHome: filepath.Join(tmp, "home", ".jas"),
		root:    filepath.Join(tmp, "proj"),
		temp:    filepath.Join(tmp, "tmp"),
	}
	for _, d := range []string{tr.home + "/.ssh", tr.home + "/.aws", tr.jasHome, tr.root, tr.temp} {
		assert.NoErr(t, os.MkdirAll(d, 0o755))
	}
	t.Setenv("HOME", tr.home)
	return tr
}

func (tr tree) input() SpecInput {
	return SpecInput{Root: tr.root, Home: tr.home, JasHome: tr.jasHome, TempDir: tr.temp}
}

func hasAll(t *testing.T, got []string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !slices.Contains(got, w) {
			t.Errorf("missing %q in %q", w, got)
		}
	}
}

func wantErr(t *testing.T, in SpecInput, subs ...string) {
	t.Helper()
	_, err := BuildSpec(in)
	if err == nil {
		t.Fatal("want error")
	}
	for _, s := range subs {
		assert.Contains(t, err.Error(), s)
	}
}

func TestBuildSpec_ExpandsHomeDenyFolders(t *testing.T) {
	tr := newTree(t)
	in := tr.input()
	in.JasHome = filepath.Join(tr.tmp, "elsewhere-jas")
	in.Deny = []string{filepath.ToSlash(in.JasHome) + "/**", ".jas/sessions/**"}
	s, err := BuildSpec(in)
	assert.NoErr(t, err)
	hasAll(t, s.DenyDirs, tr.home+"/.ssh", tr.home+"/.aws", tr.home+"/.jas", in.JasHome)
	assert.Eq(t, s.Root, tr.root)
	assert.Eq(t, s.DenyInRoot, false)
}

func TestBuildSpec_HidesHomeCredentialStores(t *testing.T) {
	tr := newTree(t)
	s, err := BuildSpec(tr.input())
	assert.NoErr(t, err)
	var want []string
	for _, rel := range []string{".netrc", "_netrc", ".git-credentials", ".config/gh/hosts.yml", "AppData/Roaming/GitHub CLI/hosts.yml", ".gnupg", ".kube",
		".docker/config.json", ".config/gcloud", "AppData/Roaming/gcloud", ".azure", ".bash_history", ".zsh_history",
		".local/share/fish/fish_history"} {
		want = append(want, filepath.Join(tr.home, filepath.FromSlash(rel)))
	}
	hasAll(t, s.DenyDirs, want...)
}

func TestHideTargets_DenyFileBindsDevNull(t *testing.T) {
	tr := newTree(t)
	netrc := filepath.Join(tr.home, ".netrc")
	assert.NoErr(t, os.WriteFile(netrc, []byte("machine x"), 0o600))
	dirs, files := hideTargets([]string{tr.home + "/.ssh", netrc, filepath.Join(tr.home, ".zsh_history")}, nil)
	hasAll(t, dirs, tr.home+"/.ssh")
	hasAll(t, files, netrc)
	assert.Eq(t, len(files), 1) // a missing deny path has nothing to hide
}

func TestBuildSpec_BothSpellingsOfSymlinkedHome(t *testing.T) {
	tr := newTree(t)
	link := filepath.Join(tr.tmp, "homelink")
	assert.NoErr(t, os.Symlink(tr.home, link))
	in := tr.input()
	in.Home = link
	in.JasHome = filepath.Join(link, ".jas")
	s, err := BuildSpec(in)
	assert.NoErr(t, err)
	hasAll(t, s.DenyDirs,
		link+"/.ssh", tr.home+"/.ssh",
		link+"/.aws", tr.home+"/.aws",
		link+"/.jas", tr.home+"/.jas")
}

func TestBuildSpec_MissingDenyFolderUnderSymlinkResolves(t *testing.T) {
	tr := newTree(t)
	assert.NoErr(t, os.Remove(tr.home+"/.aws"))
	link := filepath.Join(tr.tmp, "homelink")
	assert.NoErr(t, os.Symlink(tr.home, link))
	in := tr.input()
	in.Home = link
	s, err := BuildSpec(in)
	assert.NoErr(t, err)
	hasAll(t, s.DenyDirs, link+"/.aws", tr.home+"/.aws")
}

func TestBuildSpec_WritableSymlinkToHomeRejected(t *testing.T) {
	tr := newTree(t)
	link := filepath.Join(tr.tmp, "link")
	assert.NoErr(t, os.Symlink(tr.home, link))
	in := tr.input()
	in.Writable = []string{link}
	wantErr(t, in, "sandbox_writable", ".ssh")
}

func TestBuildSpec_WritableDanglingSymlinkIntoDenyRejected(t *testing.T) {
	tr := newTree(t)
	assert.NoErr(t, os.Remove(tr.home+"/.ssh"))
	link := filepath.Join(tr.tmp, "link")
	assert.NoErr(t, os.Symlink(tr.home+"/.ssh/keys", link))
	in := tr.input()
	in.Writable = []string{link}
	wantErr(t, in, "sandbox_writable", ".ssh")
}

func TestBuildSpec_WritableInsideDenyRejected(t *testing.T) {
	tr := newTree(t)
	in := tr.input()
	in.Writable = []string{"~/.aws/cache"}
	wantErr(t, in, "sandbox_writable", tr.home+"/.aws")
}

func TestBuildSpec_WritableOtherCaseOfDenyRejected(t *testing.T) {
	tr := newTree(t)
	in := tr.input()
	in.Writable = []string{"~/.SSH/x"}
	wantErr(t, in, "sandbox_writable", ".ssh")
}

func TestBuildSpec_WritableContainingJasHomeRejected(t *testing.T) {
	tr := newTree(t)
	in := tr.input()
	in.JasHome = filepath.Join(tr.tmp, "other", "jh")
	assert.NoErr(t, os.MkdirAll(in.JasHome, 0o755))
	in.Writable = []string{filepath.Join(tr.tmp, "other")}
	wantErr(t, in, "sandbox_writable", in.JasHome)
}

func TestBuildSpec_WritableRelativeRejected(t *testing.T) {
	tr := newTree(t)
	in := tr.input()
	in.Writable = []string{"build/out"}
	wantErr(t, in, "sandbox_writable", "build/out")
}

func TestBuildSpec_WritableAccepted(t *testing.T) {
	tr := newTree(t)
	extra := filepath.Join(tr.tmp, "extra")
	assert.NoErr(t, os.MkdirAll(tr.home+"/go", 0o755))
	in := tr.input()
	in.Writable = []string{extra, "~/go"}
	in.CacheBase = filepath.Join(tr.tmp, "cache")
	s, err := BuildSpec(in)
	assert.NoErr(t, err)
	assert.Eq(t, s.CacheDir, CacheDir(in.CacheBase, tr.root))
	hasAll(t, s.Writable, tr.root, tr.temp, s.CacheDir, extra, tr.home+"/go")
}

func TestBuildSpec_NoCacheBaseNoCacheDir(t *testing.T) {
	tr := newTree(t)
	s, err := BuildSpec(tr.input())
	assert.NoErr(t, err)
	assert.Eq(t, s.CacheDir, "")
	assert.Eq(t, len(s.Writable), 2)
}

func TestBuildSpec_TempUnderDenyFolderRejected(t *testing.T) {
	tr := newTree(t)
	in := tr.input()
	in.TempDir = tr.home + "/.ssh/tmp"
	wantErr(t, in, "temp", ".ssh")
}

func TestBuildSpec_TempIsHomeRejected(t *testing.T) {
	tr := newTree(t)
	in := tr.input()
	in.TempDir = tr.home
	wantErr(t, in, "temp")
}

func TestBuildSpec_CacheUnderDenyFolderRejected(t *testing.T) {
	tr := newTree(t)
	in := tr.input()
	in.CacheBase = tr.jasHome + "/cache"
	wantErr(t, in, "cache", tr.jasHome)
}

func TestBuildSpec_DenyInRoot(t *testing.T) {
	tr := newTree(t)
	in := tr.input()
	in.JasHome = filepath.Join(tr.root, ".myjas")
	s, err := BuildSpec(in)
	assert.NoErr(t, err)
	assert.Eq(t, s.DenyInRoot, true)

	in = tr.input()
	in.Root = tr.home
	s, err = BuildSpec(in)
	assert.NoErr(t, err)
	assert.Eq(t, s.DenyInRoot, true)

	in = tr.input()
	old := filepath.ToSlash(tr.root) + "/.jas/worktrees/old"
	in.Deny = []string{old, old + "/**"}
	s, err = BuildSpec(in)
	assert.NoErr(t, err)
	assert.Eq(t, s.DenyInRoot, true)
	hasAll(t, s.DenyDirs, tr.root+"/.jas/worktrees/old")
}

func TestBuildSpec_RootInsideDenyFolderCountsAsOverlap(t *testing.T) {
	tr := newTree(t)
	in := tr.input()
	in.Root = tr.jasHome
	s, err := BuildSpec(in)
	assert.NoErr(t, err)
	assert.Eq(t, s.DenyInRoot, true)
}

func TestBuildSpec_PatternsKeepRelativeOnly(t *testing.T) {
	tr := newTree(t)
	in := tr.input()
	in.Deny = []string{".jas/sessions/**", filepath.ToSlash(tr.tmp) + "/x/**"}
	s, err := BuildSpec(in)
	assert.NoErr(t, err)
	hasAll(t, s.Patterns, ".env*", "**/*.pem", ".jas/sessions/**")
	for _, p := range s.Patterns {
		if strings.HasPrefix(p, "~") || strings.HasPrefix(p, "/") || filepath.IsAbs(p) {
			t.Errorf("non-relative pattern %q", p)
		}
	}
}

func TestBuildSpec_AbsoluteGlobDenyRejected(t *testing.T) {
	tr := newTree(t)
	in := tr.input()
	in.Deny = []string{filepath.ToSlash(tr.tmp) + "/*/secret/**"}
	wantErr(t, in, "/*/secret/**")
}

func TestBuildSpec_RequiresRootAndHome(t *testing.T) {
	tr := newTree(t)
	in := tr.input()
	in.Home = ""
	wantErr(t, in, "home")
	in = tr.input()
	in.Root = ""
	wantErr(t, in, "root")
}

func TestParseLevel(t *testing.T) {
	for _, s := range []string{"off", "auto", "required", "strict"} {
		l, err := ParseLevel(s)
		assert.NoErr(t, err)
		assert.Eq(t, string(l), s)
	}
	_, err := ParseLevel("on")
	if err == nil {
		t.Fatal("want error")
	}
	assert.Contains(t, err.Error(), "off|auto|required|strict")
}

// A grant on or above the shared temp folder or the runtime dirs would
// bind the real folder over bwrap's empty tmpfs, putting tmux, ssh-agent
// and the D-Bus session bus back in reach.
func TestBuildSpec_SharedIPCGrantRejected(t *testing.T) {
	tr := newTree(t)
	shared := []string{"/tmp", "/run", "/var/run", os.TempDir(), "/"}
	if d := filepath.Join("/run/user", strconv.Itoa(os.Getuid())); dirExists(d) {
		shared = append(shared, d)
	}
	for _, w := range shared {
		in := tr.input()
		in.Writable = []string{w}
		wantErr(t, in, "sandbox_writable: "+w, "shared")
	}
	in := tr.input()
	in.TempDir = "/tmp"
	wantErr(t, in, "temp dir", "shared")
	in = tr.input()
	in.Root = "/tmp"
	wantErr(t, in, "project root", "shared")

	// Strictly inside /tmp stays allowed: the tree itself lives there.
	in = tr.input()
	in.Writable = []string{filepath.Join(tr.tmp, "extra")}
	_, err := BuildSpec(in)
	assert.NoErr(t, err)
}

func dirExists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}
