package main

import (
	"context"
	"strings"
	"time"

	"github.com/jasonli0226/jas-agent/internal/gitx"
)

const gitProvenanceTimeout = 5 * time.Second

// withGitProvenance records root's HEAD commit and whether its work tree has
// uncommitted changes, omitting both outside a git repository. Only the
// commit id and a boolean are kept: no remote, branch or identity, which can
// carry credentials or personal data into a shared receipt.
func withGitProvenance(meta map[string]any, root string) {
	ctx, cancel := context.WithTimeout(context.Background(), gitProvenanceTimeout)
	defer cancel()
	head, err := gitx.ReadOnly(ctx, root, "rev-parse", "--verify", "-q", "HEAD").Output()
	if err != nil {
		return
	}
	meta["git_head"] = strings.TrimSpace(string(head))
	status, err := gitx.ReadOnly(ctx, root, "status", "--porcelain").Output()
	if err != nil { // a timeout on a huge tree: the commit alone is still worth keeping
		return
	}
	meta["git_dirty"] = len(status) > 0
}
