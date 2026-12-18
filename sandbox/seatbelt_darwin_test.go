//go:build darwin

package sandbox

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jasonli0226/jas-agent/internal/assert"
)

// requireSeatbelt skips only where sandbox-exec is absent: a probe that
// fails with the binary present would otherwise turn every Seatbelt test
// into a skip and leave CI green with Seatbelt disabled.
func requireSeatbelt(t *testing.T) {
	t.Helper()
	if _, err := os.Stat(sandboxExec); err != nil {
		t.Skipf("no %s: %v", sandboxExec, err)
	}
	if err := newSeatbelt().Available(); err != nil {
		t.Fatalf("seatbelt unavailable although %s exists: %v", sandboxExec, err)
	}
}

func TestSeatbelt_ProbeAccepted(t *testing.T) { requireSeatbelt(t) }

type seatbeltTree struct {
	home, root, outside string
	spec                Spec
}

func newSeatbeltTree(t *testing.T) seatbeltTree {
	t.Helper()
	requireSeatbelt(t)
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	assert.NoErr(t, err)
	tr := seatbeltTree{
		home:    filepath.Join(tmp, "home"),
		root:    filepath.Join(tmp, "home", "proj"),
		outside: filepath.Join(tmp, "home", "outside"),
	}
	for _, d := range []string{tr.root, tr.outside, filepath.Join(tr.home, ".ssh")} {
		assert.NoErr(t, os.MkdirAll(d, 0o755))
	}
	assert.NoErr(t, os.WriteFile(filepath.Join(tr.home, ".ssh", "k"), []byte("secret"), 0o600))
	assert.NoErr(t, os.WriteFile(filepath.Join(tr.root, ".env"), []byte("secret"), 0o600))
	tr.spec = Spec{
		Root:     tr.root,
		Writable: []string{tr.root},
		DenyDirs: []string{filepath.Join(tr.home, ".ssh")},
		Patterns: []string{".env*"},
	}
	return tr
}

// seatbeltCmd builds command as tools.RunShellIn does: its own process
// group, killed as a group on cancel, then wrapped.
func seatbeltCmd(ctx context.Context, spec Spec, command string) (*exec.Cmd, error) {
	cmd := exec.CommandContext(ctx, "sh", "-c", command)
	cmd.Dir = spec.Root
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	return cmd, newSeatbelt().Wrap(cmd, spec)
}

func runSeatbelt(t *testing.T, ctx context.Context, spec Spec, command string) (string, error) {
	t.Helper()
	cmd, err := seatbeltCmd(ctx, spec, command)
	assert.NoErr(t, err)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func wantHidden(t *testing.T, spec Spec, command string) {
	t.Helper()
	out, err := runSeatbelt(t, context.Background(), spec, command)
	if strings.Contains(out, "secret") {
		t.Errorf("%s exposed the secret: %v %q", command, err, out)
	}
}

func TestSeatbelt_BlocksWriteOutsideRoot(t *testing.T) {
	tr := newSeatbeltTree(t)
	target := filepath.Join(tr.outside, "x")
	out, err := runSeatbelt(t, context.Background(), tr.spec, "echo x > '"+target+"'")
	if err == nil {
		t.Fatalf("write outside the root succeeded: %s", out)
	}
	if _, err := os.Stat(target); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("file outside the root exists: %v", err)
	}
}

func TestSeatbelt_HidesSSHAnyCase(t *testing.T) {
	tr := newSeatbeltTree(t)
	for _, p := range []string{".ssh/k", ".SSH/k", ".sSh/k", ".ſſh/k"} {
		out, err := runSeatbelt(t, context.Background(), tr.spec, "cat '"+filepath.Join(tr.home, p)+"'")
		if err == nil || strings.Contains(out, "secret") {
			t.Errorf("read %s: %v %q", p, err, out)
		}
	}
	for _, p := range []string{".env", ".ENV"} {
		out, err := runSeatbelt(t, context.Background(), tr.spec, "cat "+p)
		if err == nil || strings.Contains(out, "secret") {
			t.Errorf("read %s: %v %q", p, err, out)
		}
	}
}

func TestSeatbelt_HidesFirmlinkSpelling(t *testing.T) {
	tr := newSeatbeltTree(t)
	key := "/System/Volumes/Data" + filepath.Join(tr.home, ".ssh", "k")
	if _, err := os.ReadFile(key); err != nil {
		t.Skipf("no firmlink spelling here: %v", err)
	}
	wantHidden(t, tr.spec, "cat '"+key+"'")
	wantHidden(t, tr.spec, "cat '/System/Volumes/Data"+filepath.Join(tr.root, ".env")+"'")
}

// A hard link or clone made in the root to a denied file must not expose
// it under its new name: the profile's path rules cannot see the source.
func TestSeatbelt_HardLinkIntoRootBlocked(t *testing.T) {
	tr := newSeatbeltTree(t)
	key := filepath.Join(tr.home, ".ssh", "k")
	wantHidden(t, tr.spec, "ln '"+key+"' k; cat k")
	wantHidden(t, tr.spec, "cp -c '"+key+"' c; cat c")
	// Both names are writable here; only the pattern rule hides .env.
	wantHidden(t, tr.spec, "ln .env x && cat x")
	wantHidden(t, tr.spec, "cp -c .env y && cat y")
}

func TestSeatbelt_ParentsOfHiddenPathsUnrenamable(t *testing.T) {
	tr := newSeatbeltTree(t)
	for _, d := range []string{".jas/sessions", "x/.jas"} {
		assert.NoErr(t, os.MkdirAll(filepath.Join(tr.root, d), 0o755))
	}
	assert.NoErr(t, os.WriteFile(filepath.Join(tr.root, ".jas", "sessions", "s"), []byte("secret"), 0o600))
	spec := tr.spec
	spec.Patterns = append(spec.Patterns, ".jas/sessions/**")
	spec.DenyDirs = append(spec.DenyDirs, filepath.Join(tr.root, "x", ".jas"))

	for _, c := range []string{"mv .jas .jas2", "mv .jas/sessions .jas/s2", "mv x x2"} {
		if out, err := runSeatbelt(t, context.Background(), spec, c); err == nil {
			t.Errorf("%s succeeded: %s", c, out)
		}
	}
	for _, d := range []string{".jas/sessions/s", "x/.jas"} {
		if _, err := os.Stat(filepath.Join(tr.root, d)); err != nil {
			t.Errorf("%s moved: %v", d, err)
		}
	}
	out, err := runSeatbelt(t, context.Background(), spec, "touch .jas/ok && mkdir x/y")
	assert.NoErr(t, err)
	assert.Eq(t, out, "")
	wantHidden(t, spec, "cat .jas/sessions/s")
}

func TestSeatbelt_ParentDeniesSpareFiles(t *testing.T) {
	tr := newSeatbeltTree(t)
	assert.NoErr(t, os.MkdirAll(filepath.Join(tr.root, "a", "q", "b"), 0o755))
	spec := tr.spec
	spec.Patterns = append(spec.Patterns, "a/*/b/**", "**/config/secret.json")

	out, err := runSeatbelt(t, context.Background(), spec, "echo x > a/f && echo y > top.txt")
	assert.NoErr(t, err)
	assert.Eq(t, out, "")
	if out, err := runSeatbelt(t, context.Background(), spec, "mv a a2"); err == nil {
		t.Errorf("mv a a2 succeeded: %s", out)
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	out, err = runSeatbelt(t, context.Background(), spec, "git init -q && git config user.name x && git config user.name")
	assert.NoErr(t, err)
	assert.Eq(t, out, "x\n")
}

func TestSeatbelt_RootAncestorInGrantUnrenamable(t *testing.T) {
	tr := newSeatbeltTree(t)
	spec := tr.spec
	spec.Writable = append(spec.Writable, filepath.Dir(tr.home))
	moved := filepath.Join(filepath.Dir(tr.home), "moved")
	if out, err := runSeatbelt(t, context.Background(), spec, "mv '"+tr.home+"' '"+moved+"'"); err == nil {
		t.Errorf("renaming the root's parent succeeded: %s", out)
	}
	_, err := os.Stat(tr.root)
	assert.NoErr(t, err)
}

func TestSeatbelt_WrapRefusesInvalidPattern(t *testing.T) {
	cmd := exec.Command("sh", "-c", "true")
	err := newSeatbelt().Wrap(cmd, Spec{Root: "/r", Writable: []string{"/r"}, Patterns: []string{"[a"}})
	if err == nil || !strings.Contains(err.Error(), `"[a"`) {
		t.Fatalf("err %v, want one naming the pattern", err)
	}
}

func TestSeatbelt_WritesInRoot(t *testing.T) {
	tr := newSeatbeltTree(t)
	out, err := runSeatbelt(t, context.Background(), tr.spec, "mkdir -p a/b && echo ok > a/b/f && cat a/b/f && echo x > /dev/null")
	assert.NoErr(t, err)
	assert.Contains(t, out, "ok")
	got, err := os.ReadFile(filepath.Join(tr.root, "a", "b", "f"))
	assert.NoErr(t, err)
	assert.Eq(t, string(got), "ok\n")
}

func TestSeatbelt_RootInsideDenyDirHidden(t *testing.T) {
	tr := newSeatbeltTree(t)
	spec := Spec{Root: tr.root, Writable: []string{tr.root}, DenyDirs: []string{tr.home}, DenyInRoot: true}
	target := filepath.Join(tr.root, "f")
	out, err := runSeatbelt(t, context.Background(), spec, "echo x > '"+target+"'")
	if err == nil {
		t.Fatalf("write into a deny folder through the root grant succeeded: %s", out)
	}
	if _, err := os.Stat(target); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("file in the deny folder exists: %v", err)
	}
}

func TestSeatbelt_CancelKillsTree(t *testing.T) {
	tr := newSeatbeltTree(t)
	pidFile := filepath.Join(tr.root, "pid")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cmd, err := seatbeltCmd(ctx, tr.spec, "sleep 60 & echo $! > pid; wait")
	assert.NoErr(t, err)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = cmd.Run()
	}()
	var pid int
	deadline := time.Now().Add(10 * time.Second)
	for pid == 0 && time.Now().Before(deadline) {
		if b, err := os.ReadFile(pidFile); err == nil && strings.HasSuffix(string(b), "\n") {
			pid, _ = strconv.Atoi(strings.TrimSpace(string(b)))
		}
		time.Sleep(20 * time.Millisecond)
	}
	if pid == 0 {
		cancel()
		t.Fatal("background child never started")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("command did not return after cancel")
	}
	deadline = time.Now().Add(5 * time.Second)
	for syscall.Kill(pid, 0) == nil {
		if time.Now().After(deadline) {
			t.Fatalf("background child %d survived cancel", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

var _ Backend = seatbelt{}

func TestSeatbelt_ContainsIPC(t *testing.T) {
	assert.Eq(t, newSeatbelt().ContainsIPC(), true)
	assert.Eq(t, strings.Join(newSeatbelt().Limits(), "\n"), seatbeltLauncherLimit)
}

// listenSocket accepts and drops connections on addr until the test ends.
func listenSocket(t *testing.T, addr string) {
	t.Helper()
	ln, err := net.Listen("unix", addr)
	assert.NoErr(t, err)
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
}

// UNIX socket paths are capped near 104 bytes on macOS, longer than a
// t.TempDir path, so the socket tree lives under a short /tmp folder.
func shortSocketTree(t *testing.T) (root, temp, outside string) {
	t.Helper()
	if _, err := os.Stat("/usr/bin/nc"); err != nil {
		t.Skip("nc not installed")
	}
	dir, err := os.MkdirTemp("/tmp", "jsb")
	assert.NoErr(t, err)
	t.Cleanup(func() { os.RemoveAll(dir) })
	dir, err = filepath.EvalSymlinks(dir)
	assert.NoErr(t, err)
	root, temp, outside = filepath.Join(dir, "r"), filepath.Join(dir, "t"), filepath.Join(dir, "o")
	for _, d := range []string{root, temp, outside} {
		assert.NoErr(t, os.MkdirAll(d, 0o700))
	}
	return root, temp, outside
}

func TestSeatbelt_UnixSocketsOnlyInRootAndTemp(t *testing.T) {
	newSeatbeltTree(t)
	root, temp, outside := shortSocketTree(t)
	spec := Spec{Root: root, TempDir: temp, Writable: []string{root, temp}}
	for _, c := range []struct {
		addr      string
		reachable bool
	}{
		{filepath.Join(root, "s"), true},
		{filepath.Join(temp, "s"), true},
		{filepath.Join(outside, "s"), false},
	} {
		listenSocket(t, c.addr)
		dial := "/usr/bin/nc -U '" + c.addr + "' </dev/null && echo CONNECTED"
		if out, err := exec.Command("sh", "-c", dial).CombinedOutput(); !strings.Contains(string(out), "CONNECTED") {
			t.Fatalf("unsandboxed control could not connect to %s: %v %q", c.addr, err, out)
		}
		out, _ := runSeatbelt(t, context.Background(), spec, dial)
		if got := strings.Contains(out, "CONNECTED"); got != c.reachable {
			t.Errorf("%s: connected %v, want %v: %q", c.addr, got, c.reachable, out)
		}
	}
}

func TestSeatbelt_ServiceLaunchersDenied(t *testing.T) {
	tr := newSeatbeltTree(t)
	for _, l := range seatbeltLaunchers {
		if _, err := os.Stat(l); err != nil {
			continue
		}
		out, err := runSeatbelt(t, context.Background(), tr.spec, "'"+l+"' -h </dev/null")
		if err == nil || !strings.Contains(out, "Operation not permitted") {
			t.Errorf("%s ran: %v %q", l, err, out)
		}
	}
}

// Name resolution on macOS asks mDNSResponder over a UNIX socket outside
// the root, so the socket deny must leave it reachable.
func TestSeatbelt_ResolvesHostnames(t *testing.T) {
	tr := newSeatbeltTree(t)
	const lookup = "/usr/bin/dscacheutil -q host -a name apple.com"
	if out, err := exec.Command("sh", "-c", lookup).CombinedOutput(); err != nil || !strings.Contains(string(out), "ip_address") {
		t.Skipf("offline or no resolver outside the sandbox: %v %q", err, out)
	}
	out, err := runSeatbelt(t, context.Background(), tr.spec, lookup)
	if err != nil || !strings.Contains(out, "ip_address") {
		t.Fatalf("sandboxed lookup failed: %v %q", err, out)
	}
}
