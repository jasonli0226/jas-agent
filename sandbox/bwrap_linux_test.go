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
	"unsafe"

	llsys "github.com/landlock-lsm/go-landlock/landlock/syscall"

	"github.com/jasonli0226/jas-agent/internal/assert"
)

// secretBody is what every hidden file holds; error messages naming a
// path such as secrets/a must not look like a leak.
const secretBody = "s3kr1t-body"

type bwrapTree struct {
	home, root, outside string
	spec                Spec
	b                   *bwrap
}

func newBwrapTree(t *testing.T) bwrapTree {
	t.Helper()
	b := newBwrap()
	if err := b.Available(); err != nil {
		t.Skipf("bwrap unavailable: %v", err)
	}
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	assert.NoErr(t, err)
	tr := bwrapTree{
		home:    filepath.Join(tmp, "home"),
		root:    filepath.Join(tmp, "home", "proj"),
		outside: filepath.Join(tmp, "home", "outside"),
		b:       b,
	}
	for _, d := range []string{tr.root, tr.outside, filepath.Join(tr.home, ".ssh"), filepath.Join(tr.root, "secrets")} {
		assert.NoErr(t, os.MkdirAll(d, 0o755))
	}
	for _, f := range []string{filepath.Join(tr.home, ".ssh", "k"), filepath.Join(tr.root, ".env"), filepath.Join(tr.root, "secrets", "a")} {
		assert.NoErr(t, os.WriteFile(f, []byte(secretBody), 0o600))
	}
	tr.spec = Spec{
		Root:     tr.root,
		Writable: []string{tr.root},
		DenyDirs: []string{filepath.Join(tr.home, ".ssh")},
		Patterns: []string{".env*", "secrets/**", "**/secrets/**"},
	}
	return tr
}

// bwrapCmd builds command as tools.RunShellIn does: its own process group,
// killed as a group on cancel, then wrapped.
func (tr bwrapTree) cmd(ctx context.Context, spec Spec, command string) (*exec.Cmd, error) {
	cmd := exec.CommandContext(ctx, "sh", "-c", command)
	cmd.Dir = spec.Root
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	return cmd, tr.b.Wrap(cmd, spec)
}

func (tr bwrapTree) run(t *testing.T, command string) (string, error) {
	t.Helper()
	cmd, err := tr.cmd(context.Background(), tr.spec, command)
	assert.NoErr(t, err)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (tr bwrapTree) wantHidden(t *testing.T, command string) {
	t.Helper()
	out, err := tr.run(t, command)
	if strings.Contains(out, secretBody) {
		t.Errorf("%s exposed the secret: %v %q", command, err, out)
	}
}

func TestBwrap_BlocksWriteOutsideRoot(t *testing.T) {
	tr := newBwrapTree(t)
	target := filepath.Join(tr.outside, "x")
	out, err := tr.run(t, "echo x > '"+target+"'")
	if err == nil {
		t.Fatalf("write outside the root succeeded: %s", out)
	}
	if _, err := os.Stat(target); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("file outside the root exists: %v", err)
	}
	// The tree sits under /tmp, which the sandbox replaces with an empty
	// tmpfs; outside /tmp the read-only root bind refuses the write.
	out, err = tr.run(t, "echo x > /etc/jas-bwrap-test")
	if err == nil {
		t.Fatalf("write to /etc succeeded: %s", out)
	}
	assert.Contains(t, out, "Read-only file system")
}

func TestBwrap_WritesInRoot(t *testing.T) {
	tr := newBwrapTree(t)
	out, err := tr.run(t, "mkdir -p a/b && echo ok > a/b/f && cat a/b/f && echo x > /dev/null")
	assert.NoErr(t, err)
	assert.Contains(t, out, "ok")
	got, err := os.ReadFile(filepath.Join(tr.root, "a", "b", "f"))
	assert.NoErr(t, err)
	assert.Eq(t, string(got), "ok\n")
}

func TestBwrap_HidesHomeAndProjectSecrets(t *testing.T) {
	tr := newBwrapTree(t)
	tr.wantHidden(t, "cat '"+filepath.Join(tr.home, ".ssh", "k")+"'")
	tr.wantHidden(t, "cat .env")
	tr.wantHidden(t, "cat secrets/a; ls secrets")

	_, _ = tr.run(t, "echo x > .env")
	got, err := os.ReadFile(filepath.Join(tr.root, ".env"))
	assert.NoErr(t, err)
	assert.Eq(t, string(got), secretBody)

	out, err := tr.run(t, "echo x > secrets/a")
	if err == nil {
		t.Fatalf("write into a hidden folder succeeded: %s", out)
	}
	assert.Contains(t, out, "Read-only file system")
	got, err = os.ReadFile(filepath.Join(tr.root, "secrets", "a"))
	assert.NoErr(t, err)
	assert.Eq(t, string(got), secretBody)

	out, err = tr.run(t, "rm -f .env; mv .env moved")
	if err == nil {
		t.Fatalf("removing a hidden file succeeded: %s", out)
	}
	_, err = os.Stat(filepath.Join(tr.root, ".env"))
	assert.NoErr(t, err)
}

// A hard link to a denied file must not expose it under a new name: the
// hidden names are mounts, and link(2) does not cross mounts.
func TestBwrap_HardLinkDoesNotExpose(t *testing.T) {
	tr := newBwrapTree(t)
	tr.wantHidden(t, "ln .env x && cat x")
	tr.wantHidden(t, "ln '"+filepath.Join(tr.home, ".ssh", "k")+"' y && cat y")
	tr.wantHidden(t, "ln secrets/a z && cat z")
	for _, n := range []string{"x", "y", "z"} {
		if _, err := os.Stat(filepath.Join(tr.root, n)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("link %s was created: %v", n, err)
		}
	}
}

func TestBwrap_SymlinkedDenyDirHidden(t *testing.T) {
	tr := newBwrapTree(t)
	link := filepath.Join(tr.home, ".ssh-link")
	assert.NoErr(t, os.Symlink(filepath.Join(tr.home, ".ssh"), link))
	tr.spec.DenyDirs = []string{link, filepath.Join(tr.home, ".ssh")}
	tr.wantHidden(t, "cat '"+filepath.Join(link, "k")+"'")
	tr.wantHidden(t, "cat '"+filepath.Join(tr.home, ".ssh", "k")+"'")
}

func TestBwrap_SymlinkToSecretHidden(t *testing.T) {
	tr := newBwrapTree(t)
	real := filepath.Join(tr.outside, "real.env")
	assert.NoErr(t, os.WriteFile(real, []byte(secretBody), 0o600))
	assert.NoErr(t, os.Remove(filepath.Join(tr.root, ".env")))
	assert.NoErr(t, os.Symlink(real, filepath.Join(tr.root, ".env")))
	tr.wantHidden(t, "cat .env")
	tr.wantHidden(t, "cat '"+real+"'")
}

func TestBwrap_DenyDirInRootWins(t *testing.T) {
	tr := newBwrapTree(t)
	jas := filepath.Join(tr.root, ".jas-home")
	assert.NoErr(t, os.MkdirAll(jas, 0o755))
	assert.NoErr(t, os.WriteFile(filepath.Join(jas, "auth"), []byte(secretBody), 0o600))
	tr.spec.DenyDirs = append(tr.spec.DenyDirs, jas)
	tr.spec.DenyInRoot = true
	tr.wantHidden(t, "cat .jas-home/auth")
	out, err := tr.run(t, "echo forged > .jas-home/auth")
	if err == nil {
		t.Fatalf("write into the jas home succeeded: %s", out)
	}
}

func TestBwrap_RootInsideDenyDirRefused(t *testing.T) {
	tr := newBwrapTree(t)
	spec := Spec{Root: tr.root, Writable: []string{tr.root}, DenyDirs: []string{tr.home}, DenyInRoot: true}
	_, err := tr.cmd(context.Background(), spec, "true")
	if err == nil || !strings.Contains(err.Error(), tr.home) {
		t.Fatalf("want an error naming %s, got %v", tr.home, err)
	}
}

func TestBwrap_ExitCodePassesThrough(t *testing.T) {
	tr := newBwrapTree(t)
	_, err := tr.run(t, "exit 7")
	var ee *exec.ExitError
	if !errors.As(err, &ee) {
		t.Fatalf("want an exit error, got %v", err)
	}
	assert.Eq(t, ee.ExitCode(), 7)
}

func TestBwrap_OddRootPath(t *testing.T) {
	tr := newBwrapTree(t)
	root := filepath.Join(tr.home, `my "proj" it's`)
	assert.NoErr(t, os.MkdirAll(root, 0o755))
	assert.NoErr(t, os.WriteFile(filepath.Join(root, ".env"), []byte(secretBody), 0o600))
	tr.spec.Root, tr.spec.Writable = root, []string{root}
	tr.wantHidden(t, "cat .env")
	out, err := tr.run(t, "echo ok > 'a b' && cat 'a b'")
	assert.NoErr(t, err)
	assert.Contains(t, out, "ok")
}

func TestBwrap_PartialWalkIsSticky(t *testing.T) {
	tr := newBwrapTree(t)
	assert.Eq(t, tr.b.Partial(), false)
	for i := range walkMaxEntries/1000 + 1 {
		d := filepath.Join(tr.root, "many", strconv.Itoa(i))
		assert.NoErr(t, os.MkdirAll(d, 0o755))
		for j := range 1000 {
			assert.NoErr(t, os.WriteFile(filepath.Join(d, strconv.Itoa(j)), nil, 0o600))
		}
	}
	_, err := tr.run(t, "true")
	assert.NoErr(t, err)
	assert.Eq(t, tr.b.Partial(), true)
	assert.NoErr(t, os.RemoveAll(filepath.Join(tr.root, "many")))
	_, err = tr.run(t, "true")
	assert.NoErr(t, err)
	assert.Eq(t, tr.b.Partial(), true)
}

// The command runs in its own PID namespace, so the test cannot see its
// pids; a grandchild's heartbeat file stopping shows the tree is gone.
func TestBwrap_CancelKillsTree(t *testing.T) {
	tr := newBwrapTree(t)
	beat := filepath.Join(tr.root, "beat")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cmd, err := tr.cmd(ctx, tr.spec, "(i=0; while :; do i=$((i+1)); echo $i > beat; sleep 0.05; done) & wait")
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

// fileHas reports whether path holds a number at least want's; the
// heartbeat may have moved past it between polls.
func fileHas(path, want string) bool {
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	got, err1 := strconv.Atoi(strings.TrimSpace(string(b)))
	w, err2 := strconv.Atoi(strings.TrimSpace(want))
	return err1 == nil && err2 == nil && got >= w
}

// Padding that sorts before the deny entries exhausts the walk's budget;
// literal-prefix patterns must stay hidden anyway.
func TestBwrap_PaddingDoesNotUnhide(t *testing.T) {
	tr := newBwrapTree(t)
	assert.NoErr(t, os.MkdirAll(filepath.Join(tr.root, ".jas", "sessions"), 0o755))
	assert.NoErr(t, os.WriteFile(filepath.Join(tr.root, ".jas", "sessions", "x"), []byte(secretBody), 0o600))
	tr.spec.Patterns = append(tr.spec.Patterns, ".jas/sessions/**", "**/.env")
	out, err := tr.run(t, "mkdir -p '  pad' && cd '  pad' && seq 1 "+strconv.Itoa(walkMaxEntries+1)+" | xargs touch")
	if err != nil {
		t.Fatalf("padding: %v %s", err, out)
	}
	tr.wantHidden(t, "cat .jas/sessions/x; cat .env; cat secrets/a")
	assert.Eq(t, tr.b.Partial(), true)
	_, _ = tr.run(t, "echo forged > .jas/sessions/x")
	got, err := os.ReadFile(filepath.Join(tr.root, ".jas", "sessions", "x"))
	assert.NoErr(t, err)
	assert.Eq(t, string(got), secretBody)
}

// A controlling terminal would let a sandboxed command push keystrokes
// into jas's input with TIOCSTI.
func TestBwrap_NoControllingTerminal(t *testing.T) {
	tr := newBwrapTree(t)
	pts := openPTY(t)
	probe := "if (exec 3</dev/tty) 2>/dev/null; then echo HAVE-TTY; else echo NO-TTY; fi"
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
	plain.Dir = tr.root
	if out := run(plain); !strings.Contains(out, "HAVE-TTY") {
		t.Skipf("test setup gives no controlling terminal: %q", out)
	}
	cmd, err := tr.cmd(context.Background(), tr.spec, probe)
	assert.NoErr(t, err)
	if out := run(cmd); !strings.Contains(out, "NO-TTY") {
		t.Fatalf("sandboxed command has a controlling terminal: %q", out)
	}
}

// openPTY returns the follower side of a new pseudo-terminal.
func openPTY(t *testing.T) *os.File {
	t.Helper()
	ptmx, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Skipf("no /dev/ptmx: %v", err)
	}
	t.Cleanup(func() { ptmx.Close() })
	var unlock int32
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, ptmx.Fd(), syscall.TIOCSPTLCK, uintptr(unsafe.Pointer(&unlock))); e != 0 {
		t.Skipf("unlockpt: %v", e)
	}
	var n uint32
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, ptmx.Fd(), syscall.TIOCGPTN, uintptr(unsafe.Pointer(&n))); e != 0 {
		t.Skipf("ptsname: %v", e)
	}
	pts, err := os.OpenFile("/dev/pts/"+strconv.Itoa(int(n)), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("open pts: %v", err)
	}
	t.Cleanup(func() { pts.Close() })
	return pts
}

func TestBwrap_HostPidsInvisible(t *testing.T) {
	tr := newBwrapTree(t)
	host := strconv.Itoa(os.Getpid())
	out, err := tr.run(t, "if kill -0 "+host+" 2>/dev/null; then echo VISIBLE; else echo HIDDEN; fi")
	assert.NoErr(t, err)
	assert.Contains(t, out, "HIDDEN")
}

func TestBwrap_ProbeErrorCarriesStderr(t *testing.T) {
	bin, err := exec.LookPath("bwrap")
	if err != nil {
		t.Skip("bwrap not installed")
	}
	err = runProbe(bin, []string{"--bogus-flag"})
	if err == nil {
		t.Fatal("bogus probe succeeded")
	}
	assert.Contains(t, err.Error(), "bogus")
}

func sessionsTree(t *testing.T) bwrapTree {
	t.Helper()
	tr := newBwrapTree(t)
	assert.NoErr(t, os.MkdirAll(filepath.Join(tr.root, ".jas", "sessions"), 0o755))
	assert.NoErr(t, os.WriteFile(filepath.Join(tr.root, ".jas", "sessions", "x"), []byte(secretBody), 0o600))
	tr.spec.Patterns = append(tr.spec.Patterns, ".jas/sessions/**")
	return tr
}

// Renaming a parent of a hidden folder would move it out of its denied
// name, and the next command would neither match nor hide it.
func TestBwrap_RenameParentOfHiddenFails(t *testing.T) {
	tr := sessionsTree(t)
	out, err := tr.run(t, "mv .jas .jas2")
	if err == nil {
		t.Fatalf("renaming .jas succeeded: %s", out)
	}
	_, err = os.Stat(filepath.Join(tr.root, ".jas", "sessions", "x"))
	assert.NoErr(t, err)
	out, err = tr.run(t, "echo ok > .jas/new && cat .jas/new")
	if err != nil {
		t.Fatalf("write beside the hidden folder: %v %s", err, out)
	}
	got, err := os.ReadFile(filepath.Join(tr.root, ".jas", "new"))
	assert.NoErr(t, err)
	assert.Eq(t, string(got), "ok\n")
}

func TestBwrap_RenameParentOfInRootDenyDirFails(t *testing.T) {
	tr := newBwrapTree(t)
	jas := filepath.Join(tr.root, "x", ".jas")
	assert.NoErr(t, os.MkdirAll(jas, 0o755))
	assert.NoErr(t, os.WriteFile(filepath.Join(jas, "auth"), []byte(secretBody), 0o600))
	tr.spec.DenyDirs = append(tr.spec.DenyDirs, jas)
	tr.spec.DenyInRoot = true
	out, err := tr.run(t, "mv x x2")
	if err == nil {
		t.Fatalf("renaming x succeeded: %s", out)
	}
	tr.wantHidden(t, "cat x/.jas/auth; cat x2/.jas/auth")
}

func TestBwrap_PaddingAndRenameCannotForge(t *testing.T) {
	tr := sessionsTree(t)
	tr.spec.Patterns = append(tr.spec.Patterns, "**/.env")
	_, _ = tr.run(t, "mkdir -p '  pad' && cd '  pad' && seq 1 "+strconv.Itoa(walkMaxEntries+1)+" | xargs touch; cd .. && mv .jas .jas2")
	tr.wantHidden(t, "cat .jas2/sessions/x; cat .jas/sessions/x")
	_, _ = tr.run(t, "echo forged > .jas2/sessions/x; echo forged > .jas/sessions/x; mv .jas2 .jas")
	got, err := os.ReadFile(filepath.Join(tr.root, ".jas", "sessions", "x"))
	assert.NoErr(t, err)
	assert.Eq(t, string(got), secretBody)
}

func TestBwrap_BracePatternWithSlashHidden(t *testing.T) {
	tr := newBwrapTree(t)
	assert.NoErr(t, os.MkdirAll(filepath.Join(tr.root, "config"), 0o755))
	assert.NoErr(t, os.WriteFile(filepath.Join(tr.root, "config", "secret.json"), []byte(secretBody), 0o600))
	tr.spec.Patterns = []string{"{.env,config/secret.json}"}
	tr.wantHidden(t, "cat .env; cat config/secret.json")
}

// An invalid pattern matches nothing; running anyway would hide less than
// the setting asks.
func TestBwrap_InvalidPatternRefused(t *testing.T) {
	tr := newBwrapTree(t)
	spec := tr.spec
	spec.Patterns = append(spec.Patterns, "{.env,config")
	_, err := tr.cmd(context.Background(), spec, "true")
	if err == nil || !strings.Contains(err.Error(), "{.env,config") {
		t.Fatalf("want an error naming the pattern, got %v", err)
	}
}

var _ Backend = (*bwrap)(nil)

// dial runs the test binary inside the sandbox as a UNIX socket client.
// The binary sits under /tmp, hidden behind the empty tmpfs unless the
// scope-only helper binds it back.
func (tr bwrapTree) dial(t *testing.T, addr string) string {
	t.Helper()
	if !tr.b.ContainsIPC() {
		t.Skip("no scope-only helper on this kernel, so the test binary is not visible inside bwrap")
	}
	exe, err := helperBinary()
	assert.NoErr(t, err)
	out, err := tr.run(t, dialEnv+"='"+addr+"' '"+exe+"'")
	if err != nil {
		t.Fatalf("dial: %v %s", err, out)
	}
	return out
}

func dialPlain(t *testing.T, addr string) string {
	t.Helper()
	exe, err := helperBinary()
	assert.NoErr(t, err)
	cmd := exec.Command(exe)
	cmd.Env = append(os.Environ(), dialEnv+"="+addr)
	out, _ := cmd.CombinedOutput()
	return string(out)
}

func TestBwrap_RuntimeDirHidden(t *testing.T) {
	tr := newBwrapTree(t)
	dir := runUserDir()
	if dir == "" {
		t.Skip("no /run/user/<uid> on this machine")
	}
	out, err := tr.run(t, "ls -A '"+dir+"'; test -S '"+dir+"/bus' && echo BUS")
	if strings.TrimSpace(out) != "" {
		t.Fatalf("runtime dir visible: %v %q", err, out)
	}
}

// tmux, screen and ssh-agent listen under the shared /tmp.
func TestBwrap_SharedTmpSocketUnreachable(t *testing.T) {
	tr := newBwrapTree(t)
	dir := t.TempDir()
	if !strings.HasPrefix(dir, "/tmp/") {
		t.Skipf("test temp dir %s is not under /tmp", dir)
	}
	addr := filepath.Join(dir, "tmux.sock")
	listenUnix(t, addr)
	if out := dialPlain(t, addr); !strings.Contains(out, "CONNECTED") {
		t.Fatalf("unsandboxed control could not connect: %q", out)
	}
	if out := tr.dial(t, addr); !strings.Contains(out, "REFUSED") {
		t.Fatalf("sandboxed command reached a socket under the shared /tmp: %q", out)
	}
}

// X11 listens on an abstract socket too; the scope-only helper refuses it.
func TestBwrap_AbstractSocketOutsideUnreachable(t *testing.T) {
	abiAtLeast(t, landlockScopeABI)
	tr := newBwrapTree(t)
	if !tr.b.ContainsIPC() {
		t.Fatalf("Landlock ABI >= %d but no scope-only helper; limits %q", landlockScopeABI, tr.b.Limits())
	}
	addr := "@jas-bwrap-test-" + strconv.Itoa(os.Getpid())
	listenUnix(t, addr)
	if out := dialPlain(t, addr); !strings.Contains(out, "CONNECTED") {
		t.Fatalf("unsandboxed control could not connect: %q", out)
	}
	if out := tr.dial(t, addr); !strings.Contains(out, "REFUSED") {
		t.Fatalf("sandboxed command reached an outside abstract socket: %q", out)
	}
}

func TestBwrap_ContainsIPCMatchesKernel(t *testing.T) {
	tr := newBwrapTree(t)
	abi, err := llsys.LandlockGetABIVersion()
	scoped := err == nil && abi >= landlockScopeABI
	assert.Eq(t, tr.b.ContainsIPC(), scoped)
	if scoped {
		eqList(t, tr.b.Limits(), bwrapSystemBusLimit, bwrapOtherSocketsLimit)
	} else {
		eqList(t, tr.b.Limits(), bwrapNoScopeLimit, bwrapSystemBusLimit, bwrapOtherSocketsLimit)
	}
}

// The tree, root included, sits under /tmp: its bind re-exposes it over the
// empty tmpfs, and the private temp folder takes writes through TMPDIR.
func TestBwrap_PrivateTempWritable(t *testing.T) {
	tr := newBwrapTree(t)
	private := filepath.Join(filepath.Dir(tr.home), "private-tmp")
	assert.NoErr(t, os.MkdirAll(private, 0o700))
	spec := tr.spec
	spec.TempDir = private
	spec.Writable = append(spec.Writable, private)
	s := NewSession(LevelAuto, spec, tr.b, "")
	cmd := exec.Command("sh", "-c", `echo x > "$TMPDIR/f" && echo "TMP=$TMPDIR" && echo y > in-root`)
	cmd.Dir = spec.Root
	cmd.Env = s.Env(append(os.Environ(), "TMPDIR=/tmp"))
	assert.NoErr(t, s.Wrap(cmd))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v %s", err, out)
	}
	assert.Contains(t, string(out), "TMP="+private)
	got, err := os.ReadFile(filepath.Join(private, "f"))
	assert.NoErr(t, err)
	assert.Eq(t, string(got), "x\n")
	_, err = os.Stat(filepath.Join(spec.Root, "in-root"))
	assert.NoErr(t, err)
}

// systemd-run asks the user manager, over the D-Bus session bus, to run a
// command outside the sandbox.
func TestBwrap_SystemdRunBlocked(t *testing.T) {
	tr := newBwrapTree(t)
	requireUserBus(t)
	out, err := tr.run(t, "systemd-run --user --wait --pipe -q true")
	if err == nil {
		t.Fatalf("systemd-run reached the user manager from inside bwrap: %q", out)
	}
}

// requireUserBus skips unless systemd-run works against the user bus
// outside the sandbox.
func requireUserBus(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("systemd-run"); err != nil {
		t.Skip("systemd-run not installed")
	}
	dir := runUserDir()
	if fi, err := os.Stat(filepath.Join(dir, "bus")); dir == "" || err != nil || fi.Mode()&os.ModeSocket == 0 {
		t.Skip("no user D-Bus socket")
	}
	if out, err := exec.Command("systemd-run", "--user", "--wait", "--pipe", "-q", "true").CombinedOutput(); err != nil {
		t.Skipf("systemd-run --user fails outside the sandbox: %v %s", err, out)
	}
}

func TestSocketAt(t *testing.T) {
	dir := t.TempDir()
	sock := filepath.Join(dir, "s.sock")
	listenUnix(t, sock)
	link := filepath.Join(dir, "link.sock")
	assert.NoErr(t, os.Symlink(sock, link))
	if r, ok := socketAt(link); !ok || r != sock {
		t.Fatalf("socketAt(link) = %q %v", r, ok)
	}
	for _, p := range []string{dir, filepath.Join(dir, "gone"), "/dev/null"} {
		if _, ok := socketAt(p); ok {
			t.Errorf("%s taken for a socket", p)
		}
	}
}

func TestBwrap_HidesHomeCredentialFile(t *testing.T) {
	tr := newBwrapTree(t)
	netrc := filepath.Join(tr.home, ".netrc")
	assert.NoErr(t, os.WriteFile(netrc, []byte(secretBody), 0o600))
	tr.spec.DenyDirs = append(tr.spec.DenyDirs, netrc)
	tr.wantHidden(t, "cat '"+netrc+"'")
	tr.wantHidden(t, "cd '"+tr.home+"' && cat .netrc")
}
