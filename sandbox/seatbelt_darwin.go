package sandbox

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"syscall"
)

// seatbelt confines commands with sandbox-exec and a per-command SBPL
// profile. sandbox-exec applies the profile and then execs the command in
// the same process, so the group Wrap's new session makes, and the
// caller's group kill on cancel, still cover the whole tree.
type seatbelt struct{}

func newSeatbelt() Backend { return seatbelt{} }

func (seatbelt) Name() string       { return "seatbelt" }
func (seatbelt) Hides() Coverage    { return CoverHomeProject }
func (seatbelt) Surfaces() []string { return slices.Clone(seatbeltSurfaces) }

// ContainsIPC is a property of every profile: seatbeltIPCRules denies
// UNIX socket connects outside the root and temp folder, AppleEvents and
// the host's service launchers.
func (seatbelt) ContainsIPC() bool { return true }

// Limits is the same on every Mac: the exec denies match the launchers'
// paths.
func (seatbelt) Limits() []string { return []string{seatbeltLauncherLimit} }

func (seatbelt) Available() error {
	if _, err := os.Stat(sandboxExec); err != nil {
		return fmt.Errorf("%s not found: %w", sandboxExec, err)
	}
	if out, err := exec.Command(sandboxExec, "-p", seatbeltProbeProfile(), "/usr/bin/true").CombinedOutput(); err != nil {
		return fmt.Errorf("%s does not run: %w: %s", sandboxExec, err, out)
	}
	return nil
}

// Wrap rewrites cmd.Path and cmd.Args and starts the command in a new
// session, keeping Cancel, Env and Dir as the caller set them. Security
// invariant: the command has no controlling terminal, so it cannot open
// /dev/tty and TIOCSTI keystrokes into jas's prompt; the profile's tty
// ioctl deny backs this up. The session leader's group id is its pid, so
// a group kill by pid still reaches the whole tree. Setpgid is cleared:
// setpgid on a session leader fails with EPERM.
func (seatbelt) Wrap(cmd *exec.Cmd, spec Spec) error {
	if len(cmd.Args) == 0 {
		return errors.New("seatbelt: empty command")
	}
	if err := checkSeatbeltSpec(spec); err != nil {
		return err
	}
	cmd.Args = seatbeltArgs(cmd.Path, cmd.Args, seatbeltProfile(spec))
	cmd.Path = sandboxExec
	attr := syscall.SysProcAttr{}
	if cmd.SysProcAttr != nil {
		attr = *cmd.SysProcAttr
	}
	attr.Setsid, attr.Setpgid, attr.Pgid, attr.Setctty, attr.Foreground = true, false, 0, false, false
	cmd.SysProcAttr = &attr
	return nil
}
