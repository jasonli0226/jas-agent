//go:build linux

package sandbox

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"

	ll "github.com/landlock-lsm/go-landlock/landlock"
	llsys "github.com/landlock-lsm/go-landlock/landlock/syscall"
	"golang.org/x/sys/unix"
)

// Access rights the helper grants. Device ioctls are in none of them, so
// TIOCSTI on a terminal opened by path is refused.
const (
	accessRO ll.AccessFSSet = llsys.AccessFSExecute | llsys.AccessFSReadFile | llsys.AccessFSReadDir
	accessRW                = accessRO | llsys.AccessFSWriteFile | llsys.AccessFSRemoveDir |
		llsys.AccessFSRemoveFile | llsys.AccessFSMakeChar | llsys.AccessFSMakeDir |
		llsys.AccessFSMakeReg | llsys.AccessFSMakeSock | llsys.AccessFSMakeFifo |
		llsys.AccessFSMakeBlock | llsys.AccessFSMakeSym | llsys.AccessFSTruncate |
		llsys.AccessFSRefer
	// accessFileOnly is what the kernel accepts on a rule for a non-directory.
	accessFileOnly ll.AccessFSSet = llsys.AccessFSExecute | llsys.AccessFSWriteFile |
		llsys.AccessFSReadFile | llsys.AccessFSTruncate | llsys.AccessFSIoctlDev
)

// landlockABIs are go-landlock's presets by ABI version, for the access
// rights a kernel handles.
var landlockABIs = []ll.Config{ll.V1, ll.V2, ll.V3, ll.V4, ll.V5, ll.V6, ll.V7, ll.V8, ll.V9, ll.V10, ll.V11}

// MaybeRunHelper runs the __sandbox helper when jas was started as one and
// never returns then; otherwise it returns at once. Call it first in main,
// before anything starts goroutines or handles signals.
func MaybeRunHelper() {
	if len(os.Args) < 2 || os.Args[1] != helperArg {
		return
	}
	err := runHelper(os.Args[2:], os.Environ())
	fmt.Fprintf(os.Stderr, "jas: sandbox helper: %v\n", err)
	os.Exit(helperFailExit)
}

// runHelper confines this thread with the spec's Landlock ruleset and
// execs the command in place; it returns only on failure. args are
// "--", the absolute program path, then its argv, optionally after
// --scope-only. Security invariant: every failure returns before exec, so
// the command never runs unconfined.
func runHelper(args, environ []string) error {
	if len(args) > 0 && args[0] == scopeOnlyArg {
		return runScopeOnly(args[1:], environ)
	}
	if !execArgs(args) {
		return errors.New("usage: jas __sandbox [--scope-only] -- /abs/program argv0 [args...]")
	}
	raw, env, ok := takeVar(environ, specEnv)
	if !ok {
		return fmt.Errorf("%s not set", specEnv)
	}
	var spec Spec
	dec := json.NewDecoder(bytes.NewReader([]byte(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&spec); err != nil {
		return fmt.Errorf("decode %s: %w", specEnv, err)
	}
	abi, err := llsys.LandlockGetABIVersion()
	if err != nil {
		return fmt.Errorf("kernel lacks Landlock: %w", err)
	}
	if abi < 1 {
		return fmt.Errorf("kernel lacks Landlock (ABI %d)", abi)
	}
	rules, err := buildLandlockRules(spec)
	if err != nil {
		return err
	}
	fd, flags, err := landlockConfig().NewRulesetFD()
	if err != nil {
		return fmt.Errorf("create ruleset: %w", err)
	}
	if fd < 0 {
		return errors.New("Landlock would enforce nothing")
	}
	defer unix.Close(fd)
	if err := addLandlockRules(fd, rules, handledFS(abi)); err != nil {
		return err
	}
	return restrictAndExec(fd, flags, args[1:], env)
}

// runScopeOnly applies only the signal and abstract-socket scopes, for a
// command bwrap already confines. Not best effort: a kernel without them
// fails here rather than running the command with X11 reachable.
func runScopeOnly(args, environ []string) error {
	if !execArgs(args) {
		return errors.New("usage: jas __sandbox --scope-only -- /abs/program argv0 [args...]")
	}
	_, env, _ := takeVar(environ, specEnv)
	fd, flags, err := ll.Config{Scoped: landlockScopes}.NewRulesetFD()
	if err != nil {
		return fmt.Errorf("create scope ruleset: %w", err)
	}
	if fd < 0 {
		return errors.New("Landlock would enforce nothing")
	}
	defer unix.Close(fd)
	return restrictAndExec(fd, flags, args[1:], env)
}

func execArgs(args []string) bool {
	return len(args) >= 3 && args[0] == "--" && filepath.IsAbs(args[1])
}

// restrictAndExec enforces the ruleset on this thread and execs prog[0]
// with argv prog[1:].
func restrictAndExec(fd int, flags uint32, prog, env []string) error {
	// The domain applies to this thread only; it must be the thread that
	// execs, so it is never unlocked.
	runtime.LockOSThread()
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return fmt.Errorf("prctl(PR_SET_NO_NEW_PRIVS): %w", err)
	}
	if err := llsys.LandlockRestrictSelf(fd, flags); err != nil {
		return fmt.Errorf("landlock_restrict_self: %w", err)
	}
	return syscall.Exec(prog[0], prog[1:], env)
}

// landlockConfig handles every file access right through ABI 9: device
// ioctls (ABI 5: no TIOCSTI into jas's terminal) and pathname UNIX socket
// connects (ABI 9: no asking the D-Bus session bus or ssh-agent to act
// outside the sandbox). It scopes signals and abstract UNIX sockets (ABI
// 6: no signalling jas, no X11 keystrokes). The network stays open. Best
// effort drops what an older kernel lacks; Limits reports it.
func landlockConfig() ll.Config {
	return ll.Config{HandledAccessFS: ll.V9.HandledAccessFS, Scoped: landlockScopes}.BestEffort()
}

const landlockScopes = ll.ScopedSet(llsys.ScopeSignal | llsys.ScopeAbstractUnixSocket)

// handledFS is the part of landlockConfig's file rights the kernel at abi
// handles, as best effort reduces it; a rule may only grant within it.
func handledFS(abi int) ll.AccessFSSet {
	return ll.V9.HandledAccessFS & landlockABIs[min(abi, len(landlockABIs))-1].HandledAccessFS
}

func addLandlockRules(rulesetFD int, r landlockRules, handled ll.AccessFSSet) error {
	groups := []struct {
		paths  []string
		access ll.AccessFSSet
	}{
		{r.RODirs, accessRO},
		{r.ROFiles, accessRO},
		{r.RWDirs, accessRW},
		{r.RWFiles, accessRW},
		{r.UnixDirs, llsys.AccessFSResolveUnix},
	}
	for _, g := range groups {
		for _, p := range g.paths {
			if err := addLandlockRule(rulesetFD, p, g.access&handled, r.Deny); err != nil {
				return err
			}
		}
	}
	return nil
}

// addLandlockRule grants access on path. Security invariant: the check is
// made on the object actually opened, read back from /proc/self/fd, so a
// path swapped for a symlink to a deny folder after the list was built is
// refused rather than granted. A path gone since the listing is skipped.
func addLandlockRule(rulesetFD int, path string, access ll.AccessFSSet, deny []string) error {
	fd, err := unix.Open(path, unix.O_PATH|unix.O_CLOEXEC, 0)
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("open %s: %w", path, err)
	}
	defer unix.Close(fd)
	opened, err := os.Readlink("/proc/self/fd/" + strconv.Itoa(fd))
	if err != nil {
		return fmt.Errorf("verify %s: %w", path, err)
	}
	if hit := overlaps(opened, deny); len(hit) > 0 {
		return fmt.Errorf("grant on %s (opened %s) would expose deny folder %s", path, opened, hit[0])
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return fmt.Errorf("stat %s: %w", path, err)
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR {
		access &= accessFileOnly
	}
	if access == 0 {
		return nil
	}
	attr := llsys.PathBeneathAttr{ParentFd: fd, AllowedAccess: uint64(access)}
	if err := llsys.LandlockAddPathBeneathRule(rulesetFD, &attr, 0); err != nil {
		return fmt.Errorf("landlock_add_rule %s: %w", path, err)
	}
	return nil
}

// takeVar returns name's value and env without every entry for it.
func takeVar(env []string, name string) (value string, rest []string, ok bool) {
	rest = make([]string, 0, len(env))
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		if k == name {
			value, ok = v, true
			continue
		}
		rest = append(rest, kv)
	}
	return value, rest, ok
}
