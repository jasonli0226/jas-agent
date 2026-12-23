package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/internal/gitx"
	"github.com/jasonli0226/jas-agent/scenario"
	"github.com/jasonli0226/jas-agent/tools"
)

// gitSnapshotTimeout bounds each git tree snapshot.
const gitSnapshotTimeout = 30 * time.Second

// scenarioCheck is the scenario's check command, "" without one.
func scenarioCheck(e *env) string {
	if e.scenario == nil {
		return ""
	}
	return e.scenario.Check
}

// trackChanges reports whether the run changed anything: a write or edit
// succeeded (x's Touched hook, composed with any hook already set; a shell
// call does not count), or, in a git repo, the tree differs from its
// snapshot taken now (gitTreeSnapshot). Outside git, or when a snapshot fails, only
// write/edit count.
func trackChanges(x *core.Executor, root string) func() bool {
	var wrote atomic.Bool
	prev := x.Touched
	x.Touched = func(tool, path string) {
		if path != "" && (tool == "write" || tool == "edit") {
			wrote.Store(true)
		}
		if prev != nil {
			prev(tool, path)
		}
	}
	before, inGit := gitTreeSnapshot(root)
	return func() bool {
		if wrote.Load() {
			return true
		}
		if !inGit {
			return false
		}
		after, ok := gitTreeSnapshot(root)
		return ok && after != before
	}
}

// gitTreeSnapshot fingerprints the work tree of root's repository: git
// status (untracked files included), a hash of the unstaged and staged
// diffs, and each untracked file's size and mtime. The diff hash catches an
// edit to a file that was already modified, which leaves status unchanged.
// ok is false outside git or when git fails.
func gitTreeSnapshot(root string) (string, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), gitSnapshotTimeout)
	defer cancel()
	top, err := gitx.ReadOnly(ctx, root, "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return "", false
	}
	dir := strings.TrimSpace(string(top))
	status, err := gitx.ReadOnly(ctx, dir, "status", "--porcelain", "-z", "--untracked-files=all").Output()
	if err != nil {
		return "", false
	}
	h := sha256.New()
	h.Write(status)
	// --cached works on an unborn branch, where git diff HEAD fails.
	for _, args := range [][]string{{"diff", "--binary"}, {"diff", "--cached", "--binary"}} {
		cmd := gitx.ReadOnly(ctx, dir, append(args, "--no-ext-diff", "--no-textconv")...)
		cmd.Stdout = h
		if cmd.Run() != nil {
			return "", false
		}
	}
	for _, rel := range untrackedPaths(status) {
		if fi, err := os.Lstat(filepath.Join(dir, rel)); err == nil {
			fmt.Fprintf(h, "%s\x00%d\x00%d\x00", rel, fi.Size(), fi.ModTime().UnixNano())
		}
	}
	return hex.EncodeToString(h.Sum(nil)), true
}

// untrackedPaths are the untracked entries of git status --porcelain -z.
func untrackedPaths(status []byte) []string {
	var paths []string
	fields := strings.Split(string(status), "\x00")
	for i := 0; i < len(fields); i++ {
		f := fields[i]
		if len(f) < 4 {
			continue
		}
		switch {
		case strings.HasPrefix(f, "?? "):
			paths = append(paths, f[3:])
		case f[0] == 'R' || f[0] == 'C':
			i++ // a rename or copy is followed by its source path
		}
	}
	return paths
}

// runCheckHook is jas run's RunConfig.Check: round 1 runs the scenario's
// check only when changed reports a change, and round 2 only when round 1
// ran or something changed since; each run is logged as check_ran with its
// round. A failure returns the fix-round message; a round-1 failure also
// says so on stderr (both modes: --json readers take stdout only).
func runCheckHook(e *env, log core.EventLog, changed func() bool) func(ctx context.Context, round int, final string) core.CheckOutcome {
	spec := core.CheckSpec{
		Cmd: e.scenario.Check, Dir: e.root, Env: tools.ShellEnv(e.policy.Env), Timeout: scenario.DefaultTimeout,
	}
	ran := false
	return func(ctx context.Context, round int, _ string) core.CheckOutcome {
		if (round == 1 || !ran) && !changed() {
			return core.CheckOutcome{}
		}
		ran = true
		r := core.RunCheck(ctx, spec, tools.RunShell)
		if err := core.LogCheckRound(log, spec, r, e.red.Redact, round); err != nil {
			fmt.Fprintln(os.Stderr, core.Sanitize(e.red.Redact("jas: check_ran: "+err.Error())))
		}
		if r.ExitCode == 0 {
			return core.CheckOutcome{}
		}
		if round == 1 && ctx.Err() == nil {
			fmt.Fprintln(os.Stderr, checkFailedNotice(spec.Cmd, r, e.red.Redact))
		}
		return core.CheckOutcome{Fix: core.CheckFixMessage(spec.Cmd, r, e.red.Redact), Failed: true}
	}
}

// checkFailedNotice is the stderr line for a round-1 check failure,
// redacted and safe for a terminal.
func checkFailedNotice(cmd string, r core.CheckResult, redact func(string) string) string {
	status := fmt.Sprintf("exit %d", r.ExitCode)
	switch {
	case r.TimedOut:
		status = "timed out"
	case r.ExitCode < 0:
		status = "could not run"
	}
	return core.SanitizeLine(redact(fmt.Sprintf("jas: check failed: %s (%s); one fix round if turns remain", cmd, status)))
}
