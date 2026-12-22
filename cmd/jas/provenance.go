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
	// The project may be untrusted: a core.fsmonitor in its .git/config would
	// run a command on status. GIT_OPTIONAL_LOCKS=0 keeps status from taking
	// index.lock under a git command the user is running.
	cmd := exec.CommandContext(ctx, "git", "-C", root, "-c", "core.fsmonitor=false", "status", "--porcelain")
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0")
	status, err := cmd.Output()
	if err != nil { // a timeout on a huge tree: the commit alone is still worth keeping
		return
	}
	meta["git_dirty"] = len(status) > 0
}
