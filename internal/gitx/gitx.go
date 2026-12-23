// Package gitx builds the git commands jas runs on a project it may not trust.
package gitx

import (
	"context"
	"os"
	"os/exec"
)

// ReadOnly is a git command in dir that inspects the work tree without
// running anything the repository's own config names: the project may be
// untrusted, and a core.fsmonitor or diff.external in its .git/config would
// otherwise run on status or diff. Callers that diff must also pass
// --no-ext-diff and --no-textconv. GIT_OPTIONAL_LOCKS=0 keeps status from
// taking index.lock under a git command the user is running. Every git
// child of jas goes through here, so a new call site cannot forget it.
func ReadOnly(ctx context.Context, dir string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir, "-c", "core.fsmonitor=false"}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0")
	return cmd
}
