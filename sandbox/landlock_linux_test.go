package sandbox

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	llsys "github.com/landlock-lsm/go-landlock/landlock/syscall"

	"github.com/jasonli0226/jas-agent/internal/assert"
)

// TestMain lets the test binary act as the __sandbox helper: Wrap
// re-executes os.Executable(), which here is the test binary.
func TestMain(m *testing.M) {
	MaybeRunHelper()
	os.Exit(m.Run())
}

type landlockRun struct {
	landlockTree
	l *landlock
}

func newLandlockRun(t *testing.T) landlockRun {
	t.Helper()
	tr := newLandlockTree(t)
	l := newLandlock(tr.spec)
	if err := l.Available(); err != nil {
		t.Skipf("landlock unavailable: %v", err)
	}
	return landlockRun{landlockTree: tr, l: l}
}

// cmd builds command as tools.RunShellIn does: its own process group,
// killed as a group on cancel, then wrapped.
func (lr landlockRun) cmd(ctx context.Context, command string) (*exec.Cmd, error) {
	cmd := exec.CommandContext(ctx, "sh", "-c", command)
	cmd.Dir = lr.spec.Root
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + lr.home}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	return cmd, lr.l.Wrap(cmd, lr.spec)
}

func (lr landlockRun) run(t *testing.T, command string) (string, error) {
	t.Helper()
	cmd, err := lr.cmd(context.Background(), command)
	assert.NoErr(t, err)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (lr landlockRun) wantHidden(t *testing.T, command string) {
	t.Helper()
	out, err := lr.run(t, command)
	if strings.Contains(out, secretBody) {
		t.Errorf("%s exposed the secret: %v %q", command, err, out)
	}
}

func abiAtLeast(t *testing.T, v int) {
	t.Helper()
	if abi, err := llsys.LandlockGetABIVersion(); err != nil || abi < v {
		t.Skipf("kernel Landlock ABI %d (%v), need %d", abi, err, v)
	}
}

func TestLandlock_UnavailableWhenDenyInRoot(t *testing.T) {
	tr := newLandlockTree(t)
	tr.spec.DenyInRoot = true
	err := newLandlock(tr.spec).Available()
	if err == nil || !strings.Contains(err.Error(), "inside the project root") {
		t.Fatalf("want a deny-in-root error, got %v", err)
	}
}

func TestLandlock_BlocksWriteOutsideRoot(t *testing.T) {
	lr := newLandlockRun(t)
	target := filepath.Join(lr.home, "outside", "x")
	out, err := lr.run(t, "echo x > '"+target+"'")
	if err == nil {
		t.Fatalf("write outside the root succeeded: %s", out)
	}
	assert.Contains(t, out, "Permission denied")
	if _, err := os.Stat(target); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("file outside the root exists: %v", err)
	}
	_, _ = lr.run(t, "echo x >> '"+filepath.Join(lr.home, ".bashrc")+"'; truncate -s 0 '"+filepath.Join(lr.home, ".bashrc")+"'")
	got, err := os.ReadFile(filepath.Join(lr.home, ".bashrc"))
	assert.NoErr(t, err)
	assert.Eq(t, string(got), "rc")
}

func TestLandlock_HidesSSHViaCd(t *testing.T) {
	tr := newLandlockTree(t)
	link := filepath.Join(tr.home, "ssh-link")
	assert.NoErr(t, os.Symlink(tr.ssh, link))
	lr := landlockRun{landlockTree: tr, l: newLandlock(tr.spec)}
	if err := lr.l.Available(); err != nil {
		t.Skipf("landlock unavailable: %v", err)
	}
	lr.wantHidden(t, "cd '"+lr.home+"' && cat .ssh/k")
	lr.wantHidden(t, "cat '"+filepath.Join(link, "k")+"'")
	lr.wantHidden(t, "cat '"+filepath.Join(lr.jas, "auth")+"'")
	out, err := lr.run(t, "ls '"+lr.ssh+"'")
	if err == nil {
		t.Fatalf("listing .ssh succeeded: %v %q", err, out)
	}
	out, err = lr.run(t, "cat '"+filepath.Join(lr.home, ".bashrc")+"'")
	assert.NoErr(t, err)
	assert.Contains(t, out, "rc")
}

func TestLandlock_GoBuildInRootWorks(t *testing.T) {
	lr := newLandlockRun(t)
	out, err := lr.run(t, "echo ok > out && cat out && mkdir -p a b && echo y > a/f && mv a/f b/f && cat b/f && echo z > /dev/null")
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	assert.Contains(t, out, "ok")
	assert.Contains(t, out, "y")
	got, err := os.ReadFile(filepath.Join(lr.root, "out"))
	assert.NoErr(t, err)
	assert.Eq(t, string(got), "ok\n")
}

func TestLandlock_SpecEnvNotVisible(t *testing.T) {
	lr := newLandlockRun(t)
	cmd, err := lr.cmd(context.Background(), "env")
	assert.NoErr(t, err)
	assert.Contains(t, strings.Join(cmd.Env, "\n"), specEnv+"=")
	out, err := cmd.CombinedOutput()
	assert.NoErr(t, err)
	if strings.Contains(string(out), specEnv) {
		t.Fatalf("command sees %s: %s", specEnv, out)
	}
	assert.Contains(t, string(out), "HOME="+lr.home)
}

// A nil Env means the parent's environment; wrapping must keep that rather
// than leave the command with only the spec variable.
func TestLandlock_NilEnvInherits(t *testing.T) {
	lr := newLandlockRun(t)
	t.Setenv("JAS_LANDLOCK_TEST_MARK", "inherited")
	cmd := exec.Command("sh", "-c", "env")
	cmd.Dir = lr.root
	assert.NoErr(t, lr.l.Wrap(cmd, lr.spec))
	out, err := cmd.CombinedOutput()
	assert.NoErr(t, err)
	assert.Contains(t, string(out), "JAS_LANDLOCK_TEST_MARK=inherited")
	if strings.Contains(string(out), specEnv) {
		t.Fatalf("command sees %s", specEnv)
	}
}

func TestLandlock_ExitCodePassesThrough(t *testing.T) {
	lr := newLandlockRun(t)
	_, err := lr.run(t, "exit 7")
	var ee *exec.ExitError
	if !errors.As(err, &ee) {
		t.Fatalf("want an exit error, got %v", err)
	}
	assert.Eq(t, ee.ExitCode(), 7)
}

func TestLandlock_CancelKillsTree(t *testing.T) {
	lr := newLandlockRun(t)
	beat := filepath.Join(lr.root, "beat")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cmd, err := lr.cmd(ctx, "(i=0; while :; do i=$((i+1)); echo $i > beat; sleep 0.05; done) & wait")
	assert.NoErr(t, err)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = cmd.Run()
	}()
	deadline := time.Now().Add(10 * time.Second)
	for !fileHas(beat, "3\n") {
		if time.Now().After(deadline) {
			cancel()
			t.Fatal("background grandchild never started")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("command did not return after cancel")
	}
	time.Sleep(200 * time.Millisecond)
	before, _ := os.ReadFile(beat)
	time.Sleep(500 * time.Millisecond)
	after, _ := os.ReadFile(beat)
	if string(before) != string(after) {
		t.Fatalf("grandchild still beating after cancel: %q then %q", before, after)
	}
}

func TestLandlock_HardLinkAndMoveFromHiddenFail(t *testing.T) {
	lr := newLandlockRun(t)
	key := filepath.Join(lr.ssh, "k")
	lr.wantHidden(t, "ln '"+key+"' x; cat x")
	lr.wantHidden(t, "mv '"+key+"' y; cat y")
	out, err := lr.run(t, "mv '"+lr.ssh+"' '"+filepath.Join(lr.home, "ssh2")+"'")
	if err == nil {
		t.Fatalf("moving .ssh succeeded: %s", out)
	}
	for _, n := range []string{"x", "y"} {
		if _, err := os.Stat(filepath.Join(lr.root, n)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s was created: %v", n, err)
		}
	}
	got, err := os.ReadFile(key)
	assert.NoErr(t, err)
	assert.Eq(t, string(got), secretBody)
}

// Without a PID namespace, only Landlock's signal scope keeps a command
// from signalling jas.
func TestLandlock_CannotSignalOutside(t *testing.T) {
	abiAtLeast(t, 6)
	lr := newLandlockRun(t)
	host := strconv.Itoa(os.Getpid())
	out, err := lr.run(t, "kill -0 $$ && echo SELF-OK; if kill -0 "+host+" 2>/dev/null; then echo REACHED; else echo BLOCKED; fi")
	assert.NoErr(t, err)
	assert.Contains(t, out, "SELF-OK")
	assert.Contains(t, out, "BLOCKED")
}

// The command keeps jas's controlling terminal (it stays in jas's process
// group for the group kill), so device ioctls on a terminal it opens by
// path must be refused: TIOCSTI would push keystrokes into jas. stty's
// TCGETS stands in for TIOCSTI, which this kernel may refuse on its own
// (dev.tty.legacy_tiocsti); both need LANDLOCK_ACCESS_FS_IOCTL_DEV.
func TestLandlock_TerminalIoctlDenied(t *testing.T) {
	abiAtLeast(t, 5)
	lr := newLandlockRun(t)
	pts := openPTY(t)
	probe := "if stty -F /dev/tty size >/dev/null 2>&1; then echo IOCTL-OK; else echo IOCTL-DENIED; fi; echo hi > /dev/tty && echo WRITE-OK"
	run := func(cmd *exec.Cmd) string {
		t.Helper()
		var out strings.Builder
		cmd.Stdin, cmd.Stdout, cmd.Stderr = pts, &out, &out
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
		cmd.Cancel = nil
		_ = cmd.Run()
		return out.String()
	}
	plain := exec.Command("sh", "-c", probe)
	plain.Dir = lr.root
	if out := run(plain); !strings.Contains(out, "IOCTL-OK") {
		t.Skipf("test setup gives no usable controlling terminal: %q", out)
	}
	cmd, err := lr.cmd(context.Background(), probe)
	assert.NoErr(t, err)
	out := run(cmd)
	assert.Contains(t, out, "IOCTL-DENIED")
	assert.Contains(t, out, "WRITE-OK")
}

func TestLandlock_LimitsEmptyOnCurrentKernel(t *testing.T) {
	abiAtLeast(t, 6)
	lr := newLandlockRun(t)
	if got := lr.l.Limits(); len(got) != 0 {
		t.Fatalf("limits on a current kernel: %v", got)
	}
}

func TestLandlockLimits_ByABI(t *testing.T) {
	assert.Eq(t, len(landlockLimits(8)), 0)
	assert.Contains(t, strings.Join(landlockLimits(4), "\n"), "kernel lacks Landlock ABI 5; terminal ioctls not restricted")
	assert.Contains(t, strings.Join(landlockLimits(5), "\n"), "ABI 6")
	assert.Contains(t, strings.Join(landlockLimits(2), "\n"), "ABI 3")
}

// A helper that cannot confine must fail with 126 and never run the
// command unconfined.
func TestLandlock_HelperFailureExits126(t *testing.T) {
	lr := newLandlockRun(t)
	exe, err := os.Executable()
	assert.NoErr(t, err)
	deny := lr.spec
	deny.DenyInRoot = true
	denyJSON, err := specJSON(deny)
	assert.NoErr(t, err)
	for name, env := range map[string][]string{
		"no spec":      {"PATH=" + os.Getenv("PATH")},
		"bad spec":     {"PATH=" + os.Getenv("PATH"), specEnv + "={nope"},
		"deny in root": {"PATH=" + os.Getenv("PATH"), specEnv + "=" + denyJSON},
	} {
		cmd := exec.Command(exe, helperArg, "--", "sh", "-c", "echo RAN")
		cmd.Dir = lr.root
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		var ee *exec.ExitError
		if !errors.As(err, &ee) || ee.ExitCode() != helperFailExit {
			t.Errorf("%s: want exit %d, got %v %q", name, helperFailExit, err, out)
		}
		if strings.Contains(string(out), "RAN") {
			t.Errorf("%s: command ran: %q", name, out)
		}
		assert.Contains(t, string(out), "jas: sandbox helper: ")
	}
}
