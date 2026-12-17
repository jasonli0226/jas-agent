package sandbox

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
)

// seatbelt confines commands with sandbox-exec and a per-command SBPL
// profile. sandbox-exec applies the profile and then execs the command in
// the same process, so the caller's process group and its group kill on
// cancel still cover the whole tree.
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

// Wrap rewrites only cmd.Path and cmd.Args, keeping SysProcAttr, Cancel,
// Env and Dir as the caller set them.
func (seatbelt) Wrap(cmd *exec.Cmd, spec Spec) error {
	if len(cmd.Args) == 0 {
		return errors.New("seatbelt: empty command")
	}
	if err := checkSeatbeltSpec(spec); err != nil {
		return err
	}
	cmd.Args = seatbeltArgs(cmd.Path, cmd.Args, seatbeltProfile(spec))
	cmd.Path = sandboxExec
	return nil
}
