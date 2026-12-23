package sandbox

import (
	"context"
	"errors"
	"fmt"
	"net"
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

// dialEnv makes the test binary a UNIX socket client for sandboxed
// commands: it prints CONNECTED or REFUSED and exits.
const dialEnv = "JAS_LANDLOCK_TEST_DIAL"

// TestMain lets the test binary act as the __sandbox helper: Wrap
// re-executes os.Executable(), which here is the test binary.
func TestMain(m *testing.M) {
	MaybeRunHelper()
	if addr := os.Getenv(dialEnv); addr != "" {
		c, err := net.Dial("unix", addr)
		if err != nil {
			fmt.Println("REFUSED:", err)
			os.Exit(0)
		}
		c.Close()
		fmt.Println("CONNECTED")
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// listenUnix accepts and drops connections on addr until the test ends.
func listenUnix(t *testing.T, addr string) {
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

// dial runs the test binary as a socket client, sandboxed or not.
func (lr landlockRun) dial(t *testing.T, addr string, sandboxed bool) string {
	t.Helper()
	exe, err := os.Executable()
	assert.NoErr(t, err)
	command := dialEnv + "='" + addr + "' '" + exe + "'"
	if !sandboxed {
		out, _ := exec.Command("sh", "-c", command).CombinedOutput()
		return string(out)
	}
	out, err := lr.run(t, command)
	if err != nil {
		t.Fatalf("dial: %v %s", err, out)
	}
	return out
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

// Another terminal's follower is neither readable nor writable: reading it
// races that terminal's shell for keystrokes (a sudo password), writing it
// types into it. The command's own output still flows.
func TestLandlock_OtherTerminalsHidden(t *testing.T) {
	lr := newLandlockRun(t)
	other := openPTY(t).Name()
	out, err := lr.run(t, "if true < "+other+" 2>/dev/null; then echo READ-OK; else echo READ-DENIED; fi; "+
		"if true >> "+other+" 2>/dev/null; then echo WRITE-OK; else echo WRITE-DENIED; fi; echo out > /dev/null && echo DEV-OK")
	if err != nil {
		t.Fatalf("%v: %q", err, out)
	}
	assert.Contains(t, out, "READ-DENIED")
	assert.Contains(t, out, "WRITE-DENIED")
	assert.Contains(t, out, "DEV-OK")
}

func TestLandlock_LimitsMatchKernel(t *testing.T) {
	lr := newLandlockRun(t)
	abi, err := llsys.LandlockGetABIVersion()
	assert.NoErr(t, err)
	assert.Eq(t, strings.Join(lr.l.Limits(), "\n"), strings.Join(landlockLimits(abi), "\n"))
}

func TestLandlockLimits_ByABI(t *testing.T) {
	const sockets = "pathname UNIX sockets (D-Bus session bus, ssh-agent) are reachable; a command can reach services outside the sandbox"
	const ioctls = "device ioctls are denied on every device a command opens by path; GPU, KVM or FUSE tools may fail"
	limits := func(abi int) string { return strings.Join(landlockLimits(abi), "\n") }
	assert.Eq(t, limits(9), ioctls)
	assert.Eq(t, limits(8), sockets+"\n"+ioctls)
	assert.Contains(t, limits(4), "kernel lacks Landlock ABI 5; terminal ioctls not restricted")
	if strings.Contains(limits(4), ioctls) {
		t.Error("ABI 4 claims device ioctls are denied")
	}
	assert.Contains(t, limits(5), "ABI 6")
	assert.Contains(t, limits(2), "ABI 3")
	assert.Contains(t, limits(1), sockets)
}

// X11 listens on an abstract socket; reaching it would let a command type
// into jas's terminal window.
func TestLandlock_AbstractSocketOutsideUnreachable(t *testing.T) {
	abiAtLeast(t, 6)
	lr := newLandlockRun(t)
	addr := "@jas-landlock-test-" + strconv.Itoa(os.Getpid())
	listenUnix(t, addr)
	if out := lr.dial(t, addr, false); !strings.Contains(out, "CONNECTED") {
		t.Fatalf("unsandboxed control could not connect: %q", out)
	}
	if out := lr.dial(t, addr, true); !strings.Contains(out, "REFUSED") {
		t.Fatalf("sandboxed command reached an outside abstract socket: %q", out)
	}
}

// A socket the D-Bus session bus or ssh-agent would hold: outside the root
// and temp folder, so a command cannot ask that service to act for it.
func TestLandlock_PathSocketOutsideUnreachable(t *testing.T) {
	abiAtLeast(t, 9)
	lr := newLandlockRun(t)
	addr := filepath.Join(lr.home, "outside", "bus.sock")
	listenUnix(t, addr)
	if out := lr.dial(t, addr, false); !strings.Contains(out, "CONNECTED") {
		t.Fatalf("unsandboxed control could not connect: %q", out)
	}
	if out := lr.dial(t, addr, true); !strings.Contains(out, "REFUSED") {
		t.Fatalf("sandboxed command reached an outside socket: %q", out)
	}
}

func TestLandlock_PathSocketInRootReachable(t *testing.T) {
	lr := newLandlockRun(t)
	addr := filepath.Join(lr.root, "app.sock")
	listenUnix(t, addr)
	if out := lr.dial(t, addr, true); !strings.Contains(out, "CONNECTED") {
		t.Fatalf("sandboxed command could not reach a socket in the root: %q", out)
	}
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
	goodJSON, err := specJSON(lr.spec)
	assert.NoErr(t, err)
	path := "PATH=" + os.Getenv("PATH")
	for name, c := range map[string]struct {
		env  []string
		prog string
	}{
		"no spec":          {[]string{path}, "/bin/sh"},
		"bad spec":         {[]string{path, specEnv + "={nope"}, "/bin/sh"},
		"deny in root":     {[]string{path, specEnv + "=" + denyJSON}, "/bin/sh"},
		"relative program": {[]string{path, specEnv + "=" + goodJSON}, "sh"},
	} {
		cmd := exec.Command(exe, helperArg, "--", c.prog, "sh", "-c", "echo RAN")
		cmd.Dir = lr.root
		cmd.Env = c.env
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

// The helper checks the object it actually opened, so a path swapped for a
// symlink to a deny folder after the list was built is refused.
func TestLandlock_AddRuleRefusesSwappedSymlink(t *testing.T) {
	abiAtLeast(t, 1)
	tr := newLandlockTree(t)
	swapped := filepath.Join(tr.home, "outside-swapped")
	assert.NoErr(t, os.Symlink(tr.ssh, swapped))
	fd, _, err := landlockConfig().NewRulesetFD()
	assert.NoErr(t, err)
	defer syscall.Close(fd)
	err = addLandlockRule(fd, swapped, accessRW, []string{tr.ssh})
	if err == nil || !strings.Contains(err.Error(), tr.ssh) {
		t.Fatalf("want a refusal naming %s, got %v", tr.ssh, err)
	}
	assert.NoErr(t, addLandlockRule(fd, filepath.Join(tr.home, "outside"), accessRW, []string{tr.ssh}))
	assert.NoErr(t, addLandlockRule(fd, filepath.Join(tr.home, "gone"), accessRW, []string{tr.ssh}))
}

var _ Backend = (*landlock)(nil)

func TestLandlock_PrivateTemp(t *testing.T) {
	lr := newLandlockRun(t)
	private := filepath.Join(filepath.Dir(lr.home), "private-tmp")
	assert.NoErr(t, os.MkdirAll(private, 0o700))
	spec := lr.spec
	spec.TempDir = private
	spec.Writable = append(spec.Writable, private)
	s := NewSession(LevelAuto, spec, lr.l, "")
	shared := filepath.Join("/tmp", "jas-landlock-shared-"+strconv.Itoa(os.Getpid()))
	t.Cleanup(func() { os.Remove(shared) })
	cmd := exec.Command("sh", "-c", `echo "TMP=$TMPDIR"; echo x > "$TMPDIR/f" && echo PRIVATE-OK; echo x > '`+shared+`' && echo SHARED-WROTE`)
	cmd.Dir = spec.Root
	cmd.Env = s.Env([]string{"PATH=" + os.Getenv("PATH"), "TMPDIR=/tmp"})
	assert.NoErr(t, s.Wrap(cmd))
	out, _ := cmd.CombinedOutput()
	assert.Contains(t, string(out), "TMP="+private)
	assert.Contains(t, string(out), "PRIVATE-OK")
	if strings.Contains(string(out), "SHARED-WROTE") {
		t.Fatalf("wrote to the shared /tmp: %q", out)
	}
	if _, err := os.Stat(shared); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("%s exists: %v", shared, err)
	}
}

func TestLandlock_ContainsIPCNeedsABI9(t *testing.T) {
	lr := newLandlockRun(t)
	abi, err := llsys.LandlockGetABIVersion()
	assert.NoErr(t, err)
	assert.Eq(t, lr.l.ContainsIPC(), abi >= landlockUnixABI)
}

// Below ABI 9 the session bus stays reachable, so the backend must not
// claim IPC containment; at 9 and above systemd-run must fail.
func TestLandlock_SystemdRun(t *testing.T) {
	lr := newLandlockRun(t)
	if !lr.l.ContainsIPC() {
		t.Skip("Landlock ABI < 9 leaves the session bus reachable; TestLandlock_ContainsIPCNeedsABI9 pins ContainsIPC false")
	}
	requireUserBus(t)
	out, err := lr.run(t, "systemd-run --user --wait --pipe -q true")
	if err == nil {
		t.Fatalf("systemd-run reached the user manager under Landlock: %q", out)
	}
}

// The scope-only helper bwrap runs: no file rules, but signals and
// abstract sockets outside its domain are refused, and the spec variable
// never reaches the command.
func TestScopeOnlyHelper(t *testing.T) {
	abiAtLeast(t, landlockScopeABI)
	exe, err := helperBinary()
	assert.NoErr(t, err)
	addr := "@jas-scope-test-" + strconv.Itoa(os.Getpid())
	listenUnix(t, addr)
	host := strconv.Itoa(os.Getpid())
	script := "echo x > /dev/null && echo FILES-OK; if kill -0 " + host + " 2>/dev/null; then echo SIGNALLED; fi; " +
		"echo SPEC=${" + specEnv + ":-unset}; " + dialEnv + "='" + addr + "' '" + exe + "'"
	cmd := exec.Command(exe, helperArg, scopeOnlyArg, "--", "/bin/sh", "sh", "-c", script)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), specEnv + "=planted"}
	out, err := cmd.CombinedOutput()
	assert.NoErr(t, err)
	for _, want := range []string{"FILES-OK", "SPEC=unset", "REFUSED"} {
		assert.Contains(t, string(out), want)
	}
	if strings.Contains(string(out), "SIGNALLED") {
		t.Fatalf("scope-only helper let the command signal jas: %q", out)
	}

	bad := exec.Command(exe, helperArg, scopeOnlyArg, "--", "sh", "sh", "-c", "echo RAN")
	out, err = bad.CombinedOutput()
	var ee *exec.ExitError
	if !errors.As(err, &ee) || ee.ExitCode() != helperFailExit || strings.Contains(string(out), "RAN") {
		t.Fatalf("relative program: want exit %d without running, got %v %q", helperFailExit, err, out)
	}
}

func TestLandlock_HidesHomeCredentialFile(t *testing.T) {
	tr := newLandlockTree(t)
	netrc := filepath.Join(tr.home, ".netrc")
	assert.NoErr(t, os.WriteFile(netrc, []byte(secretBody), 0o600))
	tr.spec.DenyDirs = append(tr.spec.DenyDirs, netrc)
	lr := landlockRun{landlockTree: tr, l: newLandlock(tr.spec)}
	if err := lr.l.Available(); err != nil {
		t.Skipf("landlock unavailable: %v", err)
	}
	lr.wantHidden(t, "cat '"+netrc+"'")
	out, err := lr.run(t, "cat '"+filepath.Join(tr.home, ".bashrc")+"'")
	assert.NoErr(t, err)
	assert.Contains(t, out, "rc")
}
