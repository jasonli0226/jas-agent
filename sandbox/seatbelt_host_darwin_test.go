//go:build darwin

package sandbox

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/jasonli0226/jas-agent/internal/assert"
)

// openDarwinPTY returns the follower side of a new pseudo-terminal.
func openDarwinPTY(t *testing.T) *os.File {
	t.Helper()
	ptmx, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Skipf("no /dev/ptmx: %v", err)
	}
	t.Cleanup(func() { ptmx.Close() })
	for _, req := range []uint{unix.TIOCPTYGRANT, unix.TIOCPTYUNLK} {
		if _, _, e := unix.Syscall(unix.SYS_IOCTL, ptmx.Fd(), uintptr(req), 0); e != 0 {
			t.Skipf("pty setup: %v", e)
		}
	}
	var name [128]byte
	if _, _, e := unix.Syscall(unix.SYS_IOCTL, ptmx.Fd(), uintptr(unix.TIOCPTYGNAME), uintptr(unsafe.Pointer(&name[0]))); e != 0 {
		t.Skipf("ptsname: %v", e)
	}
	path := string(name[:bytes.IndexByte(name[:], 0)])
	pts, err := os.OpenFile(path, os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("open %s: %v", path, err)
	}
	t.Cleanup(func() { pts.Close() })
	return pts
}

// runOnTTY runs cmd with pts as its stdin and controlling terminal when its
// SysProcAttr lets it have one, and returns its output.
func runOnTTY(cmd *exec.Cmd, pts *os.File) string {
	var out strings.Builder
	cmd.Stdin, cmd.Stdout, cmd.Stderr = pts, &out, &out
	cmd.Cancel = nil
	_ = cmd.Run()
	return out.String()
}

func TestSeatbelt_WrapStartsNewSession(t *testing.T) {
	cmd := exec.Command("sh", "-c", "true")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Setctty: true, Foreground: true}
	assert.NoErr(t, newSeatbelt().Wrap(cmd, Spec{Root: "/proj", Writable: []string{"/proj"}}))
	a := cmd.SysProcAttr
	if !a.Setsid || a.Setpgid || a.Setctty || a.Foreground {
		t.Fatalf("want a new session without a controlling terminal, got %+v", *a)
	}
}

// Even a caller that hands the command a terminal and asks for it as the
// controlling one leaves the command without one: /dev/tty does not open,
// so TIOCSTI cannot reach jas's prompt.
func TestSeatbelt_NoControllingTerminal(t *testing.T) {
	tr := newSeatbeltTree(t)
	pts := openDarwinPTY(t)
	const probe = "if (exec 3</dev/tty) 2>/dev/null; then echo TTY-OPEN; else echo NO-TTY; fi"
	control := exec.Command("sh", "-c", probe)
	control.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	if out := runOnTTY(control, pts); !strings.Contains(out, "TTY-OPEN") {
		t.Skipf("test setup gives no controlling terminal: %q", out)
	}
	cmd := exec.Command("sh", "-c", probe)
	cmd.Dir = tr.root
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0} // what Wrap must not leave in place
	assert.NoErr(t, newSeatbelt().Wrap(cmd, tr.spec))
	assert.Contains(t, runOnTTY(cmd, pts), "NO-TTY")
}

// A tty ioctl is refused even on a terminal the command already holds as
// stdin. stty's TIOCGETA stands in for TIOCSTI: both are file-ioctl.
func TestSeatbelt_TTYIoctlDenied(t *testing.T) {
	tr := newSeatbeltTree(t)
	pts := openDarwinPTY(t)
	const probe = "if stty -a >/dev/null 2>&1; then echo IOCTL-OK; else echo IOCTL-DENIED; fi"
	if out := runOnTTY(exec.Command("sh", "-c", probe), pts); !strings.Contains(out, "IOCTL-OK") {
		t.Skipf("stty fails outside the sandbox: %q", out)
	}
	cmd, err := seatbeltCmd(context.Background(), tr.spec, probe)
	assert.NoErr(t, err)
	assert.Contains(t, runOnTTY(cmd, pts), "IOCTL-DENIED")
}

// Another terminal's follower is neither readable (that races its shell
// for a password) nor writable (that types into it).
func TestSeatbelt_OtherTerminalsHidden(t *testing.T) {
	tr := newSeatbeltTree(t)
	other := openDarwinPTY(t).Name()
	out, err := runSeatbelt(t, context.Background(), tr.spec,
		"if true < "+other+" 2>/dev/null; then echo READ-OK; else echo READ-DENIED; fi; "+
			"if true >> "+other+" 2>/dev/null; then echo WRITE-OK; else echo WRITE-DENIED; fi; echo out > /dev/null && echo DEV-OK")
	if err != nil {
		t.Fatalf("%v: %q", err, out)
	}
	assert.Contains(t, out, "READ-DENIED")
	assert.Contains(t, out, "WRITE-DENIED")
	assert.Contains(t, out, "DEV-OK")
}

// jas's environment holds API keys: a command must not read it from the
// process table, which ps -E shows for same-user processes.
func TestSeatbelt_CannotReadHostEnv(t *testing.T) {
	tr := newSeatbeltTree(t)
	const marker = "JAS_SEATBELT_ENV_PROBE"
	t.Setenv(marker, "host-env-marker-7f3a")
	env := slices.DeleteFunc(os.Environ(), func(kv string) bool { return strings.HasPrefix(kv, marker+"=") })
	probe := "ps -E -ww -o command= -p " + strconv.Itoa(os.Getpid())
	control := exec.Command("sh", "-c", probe)
	control.Env = env
	if out, _ := control.CombinedOutput(); !strings.Contains(string(out), "host-env-marker-7f3a") {
		t.Skipf("ps -E does not show the host environment outside the sandbox: %q", out)
	}
	cmd, err := seatbeltCmd(context.Background(), tr.spec, probe)
	assert.NoErr(t, err)
	cmd.Env = env
	out, _ := cmd.CombinedOutput()
	if strings.Contains(string(out), "host-env-marker-7f3a") {
		t.Fatalf("sandboxed ps read the host environment: %q", out)
	}
}

// A command cannot signal jas, but still controls its own jobs.
func TestSeatbelt_CannotSignalOutside(t *testing.T) {
	tr := newSeatbeltTree(t)
	host := strconv.Itoa(os.Getpid())
	out, err := runSeatbelt(t, context.Background(), tr.spec,
		"kill -0 $$ && echo SELF-OK; if kill -0 "+host+" 2>/dev/null; then echo REACHED; else echo BLOCKED; fi; "+
			"sleep 30 & job=$!; ps -o pid= -p $job >/dev/null && echo CHILD-SEEN; kill $job && wait $job; echo JOB-STATUS=$?")
	if err != nil {
		t.Fatalf("%v: %q", err, out)
	}
	assert.Contains(t, out, "SELF-OK")
	assert.Contains(t, out, "BLOCKED")
	assert.Contains(t, out, "CHILD-SEEN")
	assert.Contains(t, out, "JOB-STATUS=143") // killed by SIGTERM
}
