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

func (seatbelt) Available() error {
	if _, err := os.Stat(sandboxExec); err != nil {
		return fmt.Errorf("%s not found: %w", sandboxExec, err)
	}
	// The probe carries a directory-scoped rule like every profile's parent
	// denies: sandbox-exec rejects a profile with a filter it does not know,
	// and that should surface here, not as every command failing.
	probe := "(version 1)(allow default)" + dirWriteDeny("^/jas-seatbelt-probe$")
	if out, err := exec.Command(sandboxExec, "-p", probe, "/usr/bin/true").CombinedOutput(); err != nil {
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
