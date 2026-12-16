package sandbox

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const bwrapProbeTimeout = 10 * time.Second

// bwrap confines commands with bubblewrap in a fresh mount namespace.
// bwrap stays in the caller's process group (no --new-session), so the
// group kill on cancel reaches every process the command starts, and
// --die-with-parent ends the command if bwrap itself dies.
type bwrap struct {
	once sync.Once
	bin  string
	err  error
	// partial is sticky: once any command's walk hit the cap, project deny
	// entries may have gone unhidden, and jas sandbox check reports it.
	partial atomic.Bool
}

// newBwrap returns a backend whose probe runs at most once, so one per
// session.
func newBwrap() *bwrap { return &bwrap{} }

func (*bwrap) Name() string       { return "bwrap" }
func (*bwrap) Hides() Coverage    { return CoverHomeProject }
func (*bwrap) Surfaces() []string { return slices.Clone(bwrapSurfaces) }

// Partial reports whether any command's project walk hit its cap.
func (b *bwrap) Partial() bool { return b.partial.Load() }

func (b *bwrap) Available() error {
	b.once.Do(func() { b.bin, b.err = probeBwrap() })
	return b.err
}

// Wrap rewrites only cmd.Path and cmd.Args, keeping SysProcAttr, Cancel,
// Env and Dir as the caller set them.
func (b *bwrap) Wrap(cmd *exec.Cmd, spec Spec) error {
	if err := b.Available(); err != nil {
		return err
	}
	if len(cmd.Args) != 3 || cmd.Args[0] != "sh" || cmd.Args[1] != "-c" {
		return fmt.Errorf("bwrap: want a sh -c command, got %q", cmd.Args)
	}
	if err := checkBwrapSpec(spec); err != nil {
		return err
	}
	matches, partial := walkDeny(spec.Root, spec.Patterns, walkMaxEntries, walkMaxTime)
	if partial {
		b.partial.Store(true)
	}
	cmd.Args = append([]string{"bwrap"}, bwrapArgs(spec, matches, cmd.Args[2])...)
	cmd.Path = b.bin
	return nil
}

// probeBwrap runs true through the same argument builder as real commands,
// against a temp tree with a deny folder, a deny directory and a deny file,
// so it exercises every mount kind a command uses: some kernels and
// container policies allow bind mounts in a user namespace but refuse
// tmpfs or device mounts.
func probeBwrap() (string, error) {
	bin, err := exec.LookPath("bwrap")
	if err != nil {
		return "", fmt.Errorf("bwrap not installed: %w", err)
	}
	tmp, err := os.MkdirTemp("", "jas-bwrap-probe-")
	if err != nil {
		return "", fmt.Errorf("bwrap probe: %w", err)
	}
	defer os.RemoveAll(tmp)
	if tmp, err = filepath.EvalSymlinks(tmp); err != nil {
		return "", fmt.Errorf("bwrap probe: %w", err)
	}
	root, deny := filepath.Join(tmp, "root"), filepath.Join(tmp, "deny")
	err = errors.Join(
		os.MkdirAll(filepath.Join(root, "secrets"), 0o700),
		os.MkdirAll(deny, 0o700),
		os.WriteFile(filepath.Join(root, ".env"), nil, 0o600),
	)
	if err != nil {
		return "", fmt.Errorf("bwrap probe: %w", err)
	}
	spec := Spec{Root: root, Writable: []string{root}, DenyDirs: []string{deny}, Patterns: []string{".env*", "secrets/**"}}
	matches, _ := walkDeny(root, spec.Patterns, walkMaxEntries, walkMaxTime)
	return bin, runProbe(bin, bwrapArgs(spec, matches, "true"))
}

// runProbe runs bin with args; its error carries bwrap's stderr, which
// names the refused mount or namespace for jas sandbox check.
func runProbe(bin string, args []string) error {
	ctx, cancel := context.WithTimeout(context.Background(), bwrapProbeTimeout)
	defer cancel()
	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("bwrap probe failed: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return nil
}
