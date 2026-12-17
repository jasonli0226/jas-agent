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
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	llsys "github.com/landlock-lsm/go-landlock/landlock/syscall"
)

const bwrapProbeTimeout = 10 * time.Second

// bwrap confines commands with bubblewrap in fresh mount and PID
// namespaces. The bwrap process stays in the caller's process group, so the
// caller's group kill on cancel kills it, and with it the whole namespace.
type bwrap struct {
	once sync.Once
	bin  string
	err  error
	// helper is the jas binary for the scope-only helper, "" when the
	// kernel lacks the Landlock ABI 6 scopes.
	helper string
	// partial is sticky: once any command's walk hit the cap, project deny
	// entries may have gone unhidden, and jas sandbox check reports it.
	partial atomic.Bool
}

// newBwrap returns a backend whose probe runs at most once, so one per
// session.
func newBwrap() *bwrap { return &bwrap{} }

func (*bwrap) Name() string    { return "bwrap" }
func (*bwrap) Hides() Coverage { return CoverHomeProject }
func (*bwrap) Surfaces() []string {
	if d := runUserDir(); d != "" {
		return append(slices.Clone(bwrapSurfaces), d+" (namespace)")
	}
	return slices.Clone(bwrapSurfaces)
}

// Partial reports whether any command's project walk hit its cap.
func (b *bwrap) Partial() bool { return b.partial.Load() }

func (b *bwrap) Available() error {
	b.once.Do(func() { b.bin, b.helper, b.err = probeBwrap() })
	return b.err
}

// ContainsIPC needs the scope-only helper: /tmp and the runtime dir are
// hidden on every kernel, but abstract sockets live in the shared network
// namespace.
func (b *bwrap) ContainsIPC() bool { return b.Available() == nil && b.helper != "" }

// Limits lists what bwrap cannot enforce here, for jas sandbox check;
// nil when the probe has not succeeded.
func (b *bwrap) Limits() []string {
	if b.Available() != nil {
		return nil
	}
	if b.helper == "" {
		return []string{bwrapNoScopeLimit, bwrapSystemBusLimit, bwrapOtherSocketsLimit}
	}
	return []string{bwrapSystemBusLimit, bwrapOtherSocketsLimit}
}

const (
	bwrapNoScopeLimit      = "kernel lacks Landlock ABI 6; commands can reach abstract sockets (X11) outside the sandbox"
	bwrapSystemBusLimit    = "the D-Bus system bus (/run/dbus/system_bus_socket) is reachable; polkit gates what it does for a command"
	bwrapOtherSocketsLimit = "other pathname UNIX sockets stay reachable: under the home folder (Docker Desktop's ~/.docker/desktop/docker.sock, a gpg-agent outside the runtime dir) and elsewhere in /run"
)

// host reads the runtime dir at each command: it appears when the owner
// logs in and goes when they log out.
func (b *bwrap) host(sh string) bwrapHost {
	h := bwrapHost{runUser: runUserDir(), engineSockets: hostEngineSockets()}
	if b.helper != "" {
		h.helper, h.sh = b.helper, sh
	}
	return h
}

// hostEngineSockets is read at each command: a container engine may start
// after the session does.
func hostEngineSockets() []string {
	return presentSockets(containerEngineSockets, socketAt)
}

// socketAt resolves p and reports whether a socket is there; a /dev/null
// bind onto a directory would fail every command.
func socketAt(p string) (string, bool) {
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		return "", false
	}
	fi, err := os.Lstat(r)
	return r, err == nil && fi.Mode()&os.ModeSocket != 0
}

// runUserDir is the owner's /run/user/<uid>, "" when it does not exist.
func runUserDir() string {
	d := filepath.Join("/run/user", strconv.Itoa(os.Getuid()))
	if fi, err := os.Stat(d); err == nil && fi.IsDir() {
		return d
	}
	return ""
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
	// The helper execs this exact sh, so it must be absolute.
	if b.helper != "" && !filepath.IsAbs(cmd.Path) {
		return fmt.Errorf("bwrap: sh resolved to %q, not an absolute path", cmd.Path)
	}
	if err := checkBwrapSpec(spec); err != nil {
		return err
	}
	matches, partial := walkDeny(spec.Root, spec.Patterns, walkMaxEntries, walkMaxTime)
	if partial {
		b.partial.Store(true)
	}
	cmd.Args = append([]string{"bwrap"}, bwrapArgs(spec, matches, b.host(cmd.Path), cmd.Args[2])...)
	cmd.Path = b.bin
	return nil
}

// probeBwrap runs true through the same argument builder as real commands,
// against a temp tree with a deny folder, a deny directory and a deny file,
// so it exercises every mount kind a command uses: some kernels and
// container policies allow bind mounts in a user namespace but refuse
// tmpfs or device mounts. With the scope-only helper available it runs
// through the helper too, so a helper that cannot start inside the
// namespace surfaces here rather than as every command failing.
func probeBwrap() (bin, helper string, err error) {
	if bin, err = exec.LookPath("bwrap"); err != nil {
		return "", "", fmt.Errorf("bwrap not installed: %w", err)
	}
	sh, err := exec.LookPath("sh")
	if err != nil {
		return "", "", fmt.Errorf("bwrap probe: %w", err)
	}
	if helper, err = scopeHelper(); err != nil {
		return "", "", fmt.Errorf("bwrap probe: %w", err)
	}
	tmp, err := os.MkdirTemp("", "jas-bwrap-probe-")
	if err != nil {
		return "", "", fmt.Errorf("bwrap probe: %w", err)
	}
	defer os.RemoveAll(tmp)
	if tmp, err = filepath.EvalSymlinks(tmp); err != nil {
		return "", "", fmt.Errorf("bwrap probe: %w", err)
	}
	root, deny := filepath.Join(tmp, "root"), filepath.Join(tmp, "deny")
	err = errors.Join(
		os.MkdirAll(filepath.Join(root, "secrets"), 0o700),
		os.MkdirAll(deny, 0o700),
		os.WriteFile(filepath.Join(root, ".env"), nil, 0o600),
	)
	if err != nil {
		return "", "", fmt.Errorf("bwrap probe: %w", err)
	}
	spec := Spec{Root: root, Writable: []string{root}, DenyDirs: []string{deny}, Patterns: []string{".env*", "secrets/**"}}
	matches, _ := walkDeny(root, spec.Patterns, walkMaxEntries, walkMaxTime)
	h := bwrapHost{runUser: runUserDir(), helper: helper, sh: sh, engineSockets: hostEngineSockets()}
	return bin, helper, runProbe(bin, bwrapArgs(spec, matches, h, "true"))
}

// scopeHelper is the jas binary when the kernel has the Landlock ABI 6
// scopes, "" when it lacks them.
func scopeHelper() (string, error) {
	if abi, err := llsys.LandlockGetABIVersion(); err != nil || abi < landlockScopeABI {
		return "", nil
	}
	return helperBinary()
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
