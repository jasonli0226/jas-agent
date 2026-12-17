package sandbox

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	llsys "github.com/landlock-lsm/go-landlock/landlock/syscall"
)

const landlockProbeTimeout = 10 * time.Second

// landlock confines commands by re-executing jas as the __sandbox helper,
// which applies a Landlock ruleset and execs sh in place. The helper and
// then sh keep the caller's process group, so the group kill on cancel
// still reaches the whole tree.
type landlock struct {
	spec Spec
	once sync.Once
	err  error
	abi  int
}

// newLandlock returns a backend for spec whose probe runs at most once.
func newLandlock(spec Spec) *landlock { return &landlock{spec: spec} }

func (*landlock) Name() string    { return "landlock" }
func (*landlock) Hides() Coverage { return CoverHome }
func (*landlock) Surfaces() []string {
	return slices.Concat(landlockDevFiles, landlockDevDirs)
}

// Available refuses a spec with a deny folder in the root before probing:
// the root's grant would cover it.
func (l *landlock) Available() error {
	if l.spec.DenyInRoot {
		return errLandlockDenyInRoot
	}
	l.once.Do(func() { l.abi, l.err = l.probe() })
	return l.err
}

// Limits lists the protections this kernel's Landlock ABI lacks, for jas
// sandbox check; empty when the probe has not succeeded.
func (l *landlock) Limits() []string {
	if l.Available() != nil {
		return nil
	}
	return landlockLimits(l.abi)
}

// ContainsIPC needs ABI 9: below it pathname UNIX sockets outside the
// root (the D-Bus session bus, ssh-agent) stay reachable.
func (l *landlock) ContainsIPC() bool {
	return l.Available() == nil && l.abi >= landlockUnixABI
}

// landlockLimits names what the helper cannot enforce below each ABI: the
// helper still confines reads and writes, so these are warnings, not
// reasons to refuse.
func landlockLimits(abi int) []string {
	var out []string
	if abi < 3 {
		out = append(out, "kernel lacks Landlock ABI 3; files outside the writable paths can be truncated")
	}
	if abi < 5 {
		out = append(out, "kernel lacks Landlock ABI 5; terminal ioctls not restricted")
	}
	if abi < landlockScopeABI {
		out = append(out, "kernel lacks Landlock ABI 6; commands can signal processes and reach abstract sockets (X11) outside the sandbox")
	}
	if abi < landlockUnixABI {
		out = append(out, "pathname UNIX sockets (D-Bus session bus, ssh-agent) are reachable; a command can reach services outside the sandbox")
	}
	if abi >= 5 {
		out = append(out, "device ioctls are denied on every device a command opens by path; GPU, KVM or FUSE tools may fail")
	}
	return out
}

// Wrap rewrites cmd.Path and cmd.Args to run through the helper and adds
// the spec to cmd.Env, keeping SysProcAttr, Cancel and Dir as the caller
// set them.
func (l *landlock) Wrap(cmd *exec.Cmd, spec Spec) error {
	if spec.DenyInRoot {
		return errLandlockDenyInRoot
	}
	if err := l.Available(); err != nil {
		return err
	}
	return wrapLandlock(cmd, spec)
}

func wrapLandlock(cmd *exec.Cmd, spec Spec) error {
	if len(cmd.Args) != 3 || cmd.Args[0] != "sh" || cmd.Args[1] != "-c" {
		return fmt.Errorf("landlock: want a sh -c command, got %q", cmd.Args)
	}
	if cmd.Err != nil {
		return cmd.Err
	}
	// The helper execs this exact sh, so sandboxed and unsandboxed runs use
	// the same one whatever the command's PATH says.
	if !filepath.IsAbs(cmd.Path) {
		return fmt.Errorf("landlock: sh resolved to %q, not an absolute path", cmd.Path)
	}
	exe, err := helperBinary()
	if err != nil {
		return fmt.Errorf("landlock: %w", err)
	}
	data, err := specJSON(spec)
	if err != nil {
		return err
	}
	env := cmd.Env
	if env == nil {
		env = os.Environ()
	}
	// A stale or planted spec variable must never reach the helper
	// alongside the real one.
	_, env, _ = takeVar(env, specEnv)
	cmd.Env = append(env, specEnv+"="+data)
	cmd.Args = []string{exe, helperArg, "--", cmd.Path, "sh", "-c", cmd.Args[2]}
	cmd.Path = exe
	return nil
}

// helperBinary is the resolved path of the running jas binary, which
// both backends re-execute as the __sandbox helper.
func helperBinary() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("find the jas binary: %w", err)
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return "", fmt.Errorf("find the jas binary: %w", err)
	}
	return exe, nil
}

// probe checks the kernel's ABI, then runs true through the helper with
// the session's own spec, so a rule the kernel refuses surfaces here
// rather than as every command failing.
func (l *landlock) probe() (int, error) {
	abi, err := llsys.LandlockGetABIVersion()
	if err != nil {
		return 0, fmt.Errorf("landlock: kernel lacks Landlock: %w", err)
	}
	if abi < 1 {
		return 0, fmt.Errorf("landlock: kernel lacks Landlock (ABI %d)", abi)
	}
	ctx, cancel := context.WithTimeout(context.Background(), landlockProbeTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-c", "true")
	cmd.Dir = l.spec.Root
	cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
	if err := wrapLandlock(cmd, l.spec); err != nil {
		return 0, err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return 0, fmt.Errorf("landlock probe failed: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return abi, nil
}
