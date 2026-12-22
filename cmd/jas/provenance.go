package main

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"time"
)

const gitProvenanceTimeout = 5 * time.Second

// withGitProvenance records root's HEAD commit and whether its work tree has
// uncommitted changes, omitting both outside a git repository. Only the
// commit id and a boolean are kept: no remote, branch or identity, which can
// carry credentials or personal data into a shared receipt.
func withGitProvenance(meta map[string]any, root string) {
	ctx, cancel := context.WithTimeout(context.Background(), gitProvenanceTimeout)
	defer cancel()
	head, err := exec.CommandContext(ctx, "git", "-C", root, "rev-parse", "--verify", "-q", "HEAD").Output()
	if err != nil {
		return
	}
	meta["git_head"] = strings.TrimSpace(string(head))
	status, err := readOnlyGit(ctx, root, "status", "--porcelain").Output()
	if err != nil { // a timeout on a huge tree: the commit alone is still worth keeping
		return
	}
	meta["git_dirty"] = len(status) > 0
}

// readOnlyGit is a git command in dir that inspects the work tree without
// running anything the repository's own config names: the project may be
// untrusted, and a core.fsmonitor or diff.external in its .git/config would
// otherwise run on status or diff. Callers that diff must also pass
// --no-ext-diff and --no-textconv. GIT_OPTIONAL_LOCKS=0 keeps status from
// taking index.lock under a git command the user is running.
func readOnlyGit(ctx context.Context, dir string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir, "-c", "core.fsmonitor=false"}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0")
	return cmd
}
