//go:build linux

package sandbox

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"

	ll "github.com/landlock-lsm/go-landlock/landlock"
	llsys "github.com/landlock-lsm/go-landlock/landlock/syscall"
	"golang.org/x/sys/unix"
)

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
// execs the command in place; it returns only on failure. Security
// invariant: every failure returns before exec, so the command never runs
// unconfined.
func runHelper(args, environ []string) error {
	if len(args) < 2 || args[0] != "--" {
		return errors.New("usage: jas __sandbox -- command [args...]")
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
	bin, err := exec.LookPath(args[1])
	if err != nil {
		return err
	}
	fd, flags, err := landlockConfig().NewRulesetFD(landlockFSRules(rules, abi)...)
	if err != nil {
		return fmt.Errorf("build ruleset: %w", err)
	}
	if fd < 0 {
		return errors.New("Landlock would enforce nothing")
	}
	defer unix.Close(fd)
	// The domain applies to this thread only; it must be the thread that
	// execs, so it is never unlocked.
	runtime.LockOSThread()
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return fmt.Errorf("prctl(PR_SET_NO_NEW_PRIVS): %w", err)
	}
	if err := llsys.LandlockRestrictSelf(fd, flags); err != nil {
		return fmt.Errorf("landlock_restrict_self: %w", err)
	}
	return syscall.Exec(bin, args[1:], env)
}

// landlockConfig handles every file access right through ABI 6, including
// device ioctls (ABI 5: no TIOCSTI into jas's terminal), and scopes
// signals (ABI 6: no signalling jas or other host processes). Pathname
// UNIX sockets (ABI 9) and the network are left unrestricted. Best effort
// drops what an older kernel lacks; Limits reports it.
func landlockConfig() ll.Config {
	return ll.Config{
		HandledAccessFS: ll.V6.HandledAccessFS,
		Scoped:          ll.ScopedSet(llsys.ScopeSignal),
	}.BestEffort()
}

// landlockFSRules turns the list into rules. Writable folders get "refer"
// so mv and git can move files between folders in the root, but only from
// ABI 2: best effort turns a refer request on ABI 1 into no ruleset at all.
// Missing paths are skipped: one may vanish between listing and applying.
func landlockFSRules(r landlockRules, abi int) []ll.Rule {
	rwDirs := ll.RWDirs(r.RWDirs...).IgnoreIfMissing()
	if abi >= 2 {
		rwDirs = rwDirs.WithRefer()
	}
	return []ll.Rule{
		ll.RODirs(r.RODirs...).IgnoreIfMissing(),
		ll.ROFiles(r.ROFiles...).IgnoreIfMissing(),
		rwDirs,
		ll.RWFiles(r.RWFiles...).IgnoreIfMissing(),
	}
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
