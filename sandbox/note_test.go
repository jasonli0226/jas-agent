package sandbox

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/internal/assert"
)

type fakeBackend struct {
	hides    Coverage
	surfaces []string
	ipc      bool
	wrapped  int
}

func (*fakeBackend) Name() string                 { return "fake" }
func (b *fakeBackend) Hides() Coverage            { return b.hides }
func (b *fakeBackend) Surfaces() []string         { return b.surfaces }
func (*fakeBackend) Available() error             { return nil }
func (b *fakeBackend) Wrap(*exec.Cmd, Spec) error { b.wrapped++; return nil }
func (b *fakeBackend) ContainsIPC() bool          { return b.ipc }
func (*fakeBackend) Limits() []string             { return nil }

func eqList(t *testing.T, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

var _ core.Sandboxer = (*Session)(nil)

func TestWallNote_Markers(t *testing.T) {
	spec := Spec{Root: "/proj", Writable: []string{"/proj", "/tmp", "/cache/x"}}
	s := NewSession(LevelAuto, spec, &fakeBackend{hides: CoverHome}, "")
	for _, out := range []string{
		"mkdir: cannot create directory '/etc/x': Permission denied",
		"cp: cannot open: Operation not permitted",
		"touch: cannot touch '/usr/x': Read-only file system",
	} {
		note := s.WallNote(out)
		if note == "" {
			t.Fatalf("no note for %q", out)
		}
		for _, w := range spec.Writable {
			assert.Contains(t, note, w)
		}
		assert.Contains(t, note, "blocks reads of ~/.ssh, ~/.aws, the jas home and other deny-listed folders;")
		if strings.Contains(note, core.PolicyRetryHint) {
			t.Fatalf("note carries the policy retry hint: %q", note)
		}
	}
	assert.Eq(t, s.WallNote("open x: file not found"), "")
}

func TestWallNote_NeverWithoutBackend(t *testing.T) {
	s := NewSession(LevelAuto, Spec{Writable: []string{"/proj"}}, nil, "bwrap not installed")
	assert.Eq(t, s.WallNote("Permission denied"), "")
}

func TestSessionEnv_KeepsOwnerValues(t *testing.T) {
	cache := filepath.Join(t.TempDir(), "jas", "sandbox-cache", "abc")
	root := filepath.Join(t.TempDir(), "proj")
	s := NewSession(LevelAuto, Spec{Root: root, CacheDir: cache, Writable: []string{root}}, &fakeBackend{}, "")
	env := s.Env([]string{"PATH=/bin", "GOCACHE=" + filepath.Join(root, "x")})

	assert.Contains(t, strings.Join(env, "\n"), "GOCACHE="+filepath.Join(root, "x"))
	for _, kv := range []string{
		"GOMODCACHE=" + filepath.Join(cache, "go-mod"),
		"GOPATH=" + filepath.Join(cache, "go-path"),
		"npm_config_cache=" + filepath.Join(cache, "npm"),
		"YARN_CACHE_FOLDER=" + filepath.Join(cache, "yarn"),
		"PIP_CACHE_DIR=" + filepath.Join(cache, "pip"),
		"XDG_CACHE_HOME=" + filepath.Join(cache, "xdg"),
		"PATH=/bin",
	} {
		if !slices.Contains(env, kv) {
			t.Errorf("missing %q in %q", kv, env)
		}
	}
	if slices.Contains(env, "GOCACHE="+filepath.Join(cache, "go-build")) {
		t.Fatal("owner's GOCACHE overridden")
	}
	fi, err := os.Stat(cache)
	assert.NoErr(t, err)
	assert.Eq(t, fi.IsDir(), true)
	if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o700 {
		t.Fatalf("cache dir mode %v, want 0700", fi.Mode().Perm())
	}
	env = s.Env(nil)
	assert.Contains(t, strings.Join(env, "\n"), "GOCACHE="+filepath.Join(cache, "go-build"))
}

func TestSessionEnv_UnchangedWithoutBackend(t *testing.T) {
	s := NewSession(LevelAuto, Spec{CacheDir: filepath.Join(t.TempDir(), "c")}, nil, "")
	eqList(t, s.Env([]string{"PATH=/bin"}), "PATH=/bin")
}

func TestSessionWrap_NoBackendIsNoop(t *testing.T) {
	cmd := exec.Command("sh", "-c", "true")
	assert.NoErr(t, NewSession(LevelAuto, Spec{}, nil, "").Wrap(cmd))
	eqList(t, cmd.Args, "sh", "-c", "true")

	b := &fakeBackend{}
	assert.NoErr(t, NewSession(LevelAuto, Spec{}, b, "").Wrap(cmd))
	assert.Eq(t, b.wrapped, 1)
}

func TestSessionRecord(t *testing.T) {
	spec := Spec{Writable: []string{"/proj", "/tmp"}}
	b := &fakeBackend{hides: CoverHomeProject, surfaces: []string{"/dev (namespace)"}}
	rec := NewSession(LevelStrict, spec, b, "n").Record()
	assert.Eq(t, rec["level"], any("strict"))
	assert.Eq(t, rec["backend"], any("fake"))
	eqList(t, rec["hides"].([]string), "home", "project")
	eqList(t, rec["writable"].([]string), "/proj", "/tmp", "/dev (namespace)")
	assert.Eq(t, rec["note"], any("n"))

	rec = NewSession(LevelAuto, spec, &fakeBackend{hides: CoverHome}, "").Record()
	eqList(t, rec["hides"].([]string), "home")

	b.ipc = true
	rec = NewSession(LevelStrict, spec, b, "").Record()
	eqList(t, rec["hides"].([]string), "home", "project", "ipc")

	rec = NewSession(LevelOff, Spec{}, nil, "").Record()
	assert.Eq(t, rec["backend"], any("none"))
	eqList(t, rec["hides"].([]string))
	eqList(t, rec["writable"].([]string))
	if rec["hides"].([]string) == nil || rec["writable"].([]string) == nil {
		t.Fatal("record lists must be empty, not null, in JSON")
	}
}

// The shared temp folder is outside the sandbox's writable set, so a
// command must never inherit it, whatever the owner's environment says.
func TestSessionEnv_PrivateTemp(t *testing.T) {
	tmp := filepath.Join(t.TempDir(), "private")
	s := NewSession(LevelAuto, Spec{Root: "/proj", TempDir: tmp}, &fakeBackend{}, "")
	env := s.Env([]string{"PATH=/bin", "TMPDIR=/tmp", "TMP=/tmp", "TEMP=/var/tmp"})
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
		var got []string
		for _, kv := range env {
			if k, v, _ := strings.Cut(kv, "="); k == name {
				got = append(got, v)
			}
		}
		eqList(t, got, tmp)
	}
	fi, err := os.Stat(tmp)
	assert.NoErr(t, err)
	assert.Eq(t, fi.IsDir(), true)

	eqList(t, NewSession(LevelAuto, Spec{TempDir: tmp}, nil, "").Env([]string{"TMPDIR=/tmp"}), "TMPDIR=/tmp")
}

type partialBackend struct {
	fakeBackend
	partial bool
}

func (b *partialBackend) Partial() bool { return b.partial }

func TestScanNote_OncePerSession(t *testing.T) {
	s := NewSession(LevelAuto, Spec{}, &partialBackend{partial: true}, "")
	first := s.ScanNote()
	assert.Contains(t, first, "project scan stopped at its cap")
	assert.Contains(t, first, "jas sandbox check")
	assert.Eq(t, s.ScanNote(), "")
}

func TestScanNote_WaitsForPartial(t *testing.T) {
	b := &partialBackend{}
	s := NewSession(LevelAuto, Spec{}, b, "")
	assert.Eq(t, s.ScanNote(), "")
	b.partial = true
	assert.Contains(t, s.ScanNote(), "project scan")
}

func TestScanNote_ConcurrentEmitsOnce(t *testing.T) {
	s := NewSession(LevelAuto, Spec{}, &partialBackend{partial: true}, "")
	var n atomic.Int32
	var wg sync.WaitGroup
	for range 32 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if s.ScanNote() != "" {
				n.Add(1)
			}
		}()
	}
	wg.Wait()
	assert.Eq(t, int(n.Load()), 1)
}

func TestScanNote_NoPartialMethodOrBackend(t *testing.T) {
	assert.Eq(t, NewSession(LevelAuto, Spec{}, &fakeBackend{}, "").ScanNote(), "")
	assert.Eq(t, NewSession(LevelAuto, Spec{}, nil, "").ScanNote(), "")
}

func TestSessionEnv_OverridesInheritedCacheOutsideWritable(t *testing.T) {
	base := t.TempDir()
	root, cache := filepath.Join(base, "proj"), filepath.Join(base, "cache")
	s := NewSession(LevelAuto, Spec{Root: root, CacheDir: cache, Writable: []string{root, cache}}, &fakeBackend{}, "")
	want := "GOCACHE=" + filepath.Join(cache, "go-build")

	for _, inherited := range []string{
		filepath.Join(base, "home", ".cache", "go-build"),
		"",
		"relative/cache",
		"off",
		root + "-sibling",
		root + string(filepath.Separator) + ".." + string(filepath.Separator) + "x",
	} {
		env := s.Env([]string{"GOCACHE=" + inherited})
		if !slices.Contains(env, want) {
			t.Errorf("inherited %q: want %q in %q", inherited, want, env)
		}
		n := 0
		for _, kv := range env {
			if strings.HasPrefix(kv, "GOCACHE=") {
				n++
			}
		}
		assert.Eq(t, n, 1)
	}
}

func TestSessionEnv_KeepsInheritedCacheInsideWritable(t *testing.T) {
	base := t.TempDir()
	root, cache := filepath.Join(base, "proj"), filepath.Join(base, "cache")
	s := NewSession(LevelAuto, Spec{Root: root, CacheDir: cache, Writable: []string{root, cache}}, &fakeBackend{}, "")
	own := "GOCACHE=" + filepath.Join(root, ".cache", "go")
	env := s.Env([]string{own})
	if !slices.Contains(env, own) || slices.Contains(env, "GOCACHE="+filepath.Join(cache, "go-build")) {
		t.Fatalf("owner's in-root GOCACHE not kept: %q", env)
	}
}

func TestSessionEnv_DuplicateCacheVarKeepsOnlyWritable(t *testing.T) {
	base := t.TempDir()
	root, cache := filepath.Join(base, "proj"), filepath.Join(base, "cache")
	s := NewSession(LevelAuto, Spec{Root: root, CacheDir: cache, Writable: []string{root, cache}}, &fakeBackend{}, "")
	own := "GOCACHE=" + filepath.Join(root, ".cache", "go")
	outside := "GOCACHE=" + filepath.Join(base, "home", ".cache", "go-build")

	for _, in := range [][]string{{outside, own}, {own, outside}} {
		var got []string
		for _, kv := range s.Env(in) {
			if strings.HasPrefix(kv, "GOCACHE=") {
				got = append(got, kv)
			}
		}
		eqList(t, got, own)
	}
}
