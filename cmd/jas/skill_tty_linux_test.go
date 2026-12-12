//go:build linux

package main

import (
	"fmt"
	"os"
	"testing"

	"golang.org/x/sys/unix"
)

// openPTY returns the follower side of a new pseudo-terminal. stdin is fd 0,
// so the check must not depend on the descriptor number (#370).
func openPTY(t *testing.T) *os.File {
	t.Helper()
	leader, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Skipf("no /dev/ptmx: %v", err)
	}
	t.Cleanup(func() { leader.Close() })
	fd := int(leader.Fd())
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		t.Skipf("unlock pty: %v", err)
	}
	n, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if err != nil {
		t.Skipf("pty number: %v", err)
	}
	follower, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR, 0)
	if err != nil {
		t.Skipf("open pty follower: %v", err)
	}
	t.Cleanup(func() { follower.Close() })
	return follower
}

func TestSkillCmd_IsStdinTTYOnPTY(t *testing.T) {
	pty := openPTY(t)
	saved, err := unix.Dup(0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = unix.Dup2(saved, 0)
		unix.Close(saved)
	})
	if err := unix.Dup2(int(pty.Fd()), 0); err != nil {
		t.Fatal(err)
	}
	if !isStdinTTY() {
		t.Fatal("isStdinTTY() = false with a pseudo-terminal on fd 0; the agent picker never shows")
	}
}
