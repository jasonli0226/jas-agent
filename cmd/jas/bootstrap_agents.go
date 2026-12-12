package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/scenario"
)

const (
	agentsFile = "AGENTS.md"

	agentsModeNew       = "new"
	agentsModeAdditions = "additions"

	agentsWritten        = "written"
	agentsDeclined       = "declined"
	agentsHeadless       = "not_written_headless"
	agentsRefusedSymlink = "refused_symlink"

	agentsClaudeNote  = "writing AGENTS.md makes jas load it instead of CLAUDE.md"
	agentsChangedNote = "AGENTS.md changed while waiting; not written"
)

// agentsPlan is what a yes writes: content replaces AGENTS.md, shown is the
// part of it that is new. old and existed are the file as it was planned
// against, checked again before the write.
type agentsPlan struct {
	content, shown string
	old            []byte
	existed        bool
	perm           fs.FileMode
}

// applyAgentsDraft shows the study's AGENTS.md draft and writes it only on
// an interactive yes. The text is model output steered by repo text, and
// AGENTS.md becomes instructions for every later session, so nothing is
// written without a human answer and the text is redacted first.
func applyAgentsDraft(ctx context.Context, e *env, root string, a scenario.AgentsDraft, asJSON, dryRun bool, date string) agentsReport {
	ar := agentsReport{Mode: a.Mode, Text: e.red.Redact(a.Text)}
	plan, ok := planAgents(&ar, root, date, e.red.Redact)
	if !ok {
		return ar
	}
	if dryRun || asJSON || !e.interactive {
		ar.Outcome = agentsHeadless
		return ar
	}
	prompt := "write AGENTS.md? [y/N] "
	if ar.Mode == agentsModeAdditions {
		prompt = "apply these additions to AGENTS.md? [y/N] "
	}
	// The whole text that will be written, never only the diff: the diff is
	// capped, and an unseen tail would reach AGENTS.md on a yes.
	fmt.Fprintf(os.Stderr, "\nAGENTS.md %s proposed by the model, written as shown:\n", ar.Mode)
	fmt.Fprintln(os.Stderr, strings.TrimRight(core.SanitizeText(plan.shown), "\n"))
	if ar.Warning != "" {
		fmt.Fprintln(os.Stderr, ar.Warning)
	}
	answer := strings.ToLower(strings.TrimSpace(askLine(ctx, e.stdin, os.Stderr, prompt)))
	if ctx.Err() != nil || (answer != "y" && answer != "yes") {
		ar.Outcome = agentsDeclined
		return ar
	}
	if !unchangedSince(root, plan) {
		ar.Outcome, ar.Warning = agentsDeclined, agentsChangedNote
		return ar
	}
	if err := writeAtomicPerm(root, agentsFile, []byte(plan.content), plan.perm); err != nil {
		ar.err = err
		return ar
	}
	ar.Written, ar.Outcome = true, agentsWritten
	return ar
}

// planAgents fixes ar's mode from the file on disk and builds what a yes
// writes. It returns false when nothing can be written (ar says why).
func planAgents(ar *agentsReport, root, date string, redact func(string) string) (agentsPlan, bool) {
	path := filepath.Join(root, agentsFile)
	fi, err := os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		ar.Mode = agentsModeNew
		if _, err := os.Lstat(filepath.Join(root, "CLAUDE.md")); err == nil {
			ar.Warning = agentsClaudeNote
		}
		c := withNewline(ar.Text)
		return agentsPlan{content: c, shown: c, perm: 0o644}, true
	case err != nil:
		ar.err = fmt.Errorf("read %s: %w", agentsFile, err)
	case fi.Mode()&fs.ModeSymlink != 0:
		// Like the context-file loader: a symlink may point outside the repo.
		ar.Outcome, ar.Warning = agentsRefusedSymlink, "AGENTS.md is a symlink; not read or written"
	case !fi.Mode().IsRegular():
		ar.err = fmt.Errorf("%s is not a regular file", agentsFile)
	default:
		old, err := os.ReadFile(path)
		if err != nil {
			ar.err = fmt.Errorf("read %s: %w", agentsFile, err)
			return agentsPlan{}, false
		}
		ar.Mode = agentsModeAdditions
		added := "\n## Added by jas bootstrap " + date + "\n\n" + ar.Text + "\n"
		content := withNewline(string(old)) + added
		ar.Diff = core.FormatDiffPlain(core.ComputeDiff(core.Change{Path: agentsFile, Old: string(old), New: content}, redact))
		if ar.Diff == nil {
			ar.Diff = []string{}
		}
		return agentsPlan{content: content, shown: added, old: old, existed: true, perm: fi.Mode().Perm()}, true
	}
	return agentsPlan{}, false
}

// unchangedSince reports whether AGENTS.md is still what plan was built
// from, so an edit made while the prompt waited is never overwritten.
func unchangedSince(root string, plan agentsPlan) bool {
	path := filepath.Join(root, agentsFile)
	fi, err := os.Lstat(path)
	if !plan.existed {
		return errors.Is(err, fs.ErrNotExist)
	}
	if err != nil || !fi.Mode().IsRegular() {
		return false
	}
	b, err := os.ReadFile(path)
	return err == nil && bytes.Equal(b, plan.old)
}

func withNewline(s string) string {
	if s == "" || strings.HasSuffix(s, "\n") {
		return s
	}
	return s + "\n"
}

// printAgentsDraft shows the draft (a new file) or the diff (additions).
// The text is already redacted; it is escaped here for the terminal.
func printAgentsDraft(w io.Writer, ar agentsReport) {
	if ar.Mode == agentsModeAdditions && len(ar.Diff) > 0 {
		fmt.Fprintln(w, "\nAGENTS.md additions proposed by the model:")
		for _, r := range ar.Diff {
			fmt.Fprintln(w, r)
		}
	} else {
		fmt.Fprintf(w, "\nAGENTS.md draft proposed by the model (%s):\n", ar.Mode)
		fmt.Fprintln(w, strings.TrimRight(core.SanitizeText(ar.Text), "\n"))
	}
}

// agentsOutcome is the bootstrap_result agents_md value.
func agentsOutcome(ar *agentsReport) string {
	if ar == nil {
		return agentsNone
	}
	return ar.Outcome
}

func printAgentsReport(w io.Writer, ar *agentsReport) {
	if ar == nil {
		return
	}
	if ar.Outcome == agentsRefusedSymlink {
		fmt.Fprintln(w, "\nAGENTS.md: not written (it is a symlink)")
		return
	}
	printAgentsDraft(w, *ar)
	switch ar.Outcome {
	case agentsWritten:
		fmt.Fprintln(w, "AGENTS.md: written; jas asks to trust it at the next start")
	case agentsDeclined:
		fmt.Fprintln(w, "AGENTS.md: not written")
	default:
		fmt.Fprintln(w, "AGENTS.md: not written (no terminal to ask); run jas bootstrap on a terminal to write it")
	}
}
