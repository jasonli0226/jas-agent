package main

import (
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

	agentsClaudeNote = "jas will load AGENTS.md instead of CLAUDE.md"
)

// applyAgentsDraft shows the study's AGENTS.md draft and writes it only on
// an interactive yes. The text is model output steered by repo text, and
// AGENTS.md becomes instructions for every later session, so nothing is
// written without a human answer and the text is redacted first.
func applyAgentsDraft(ctx context.Context, e *env, root string, a scenario.AgentsDraft, asJSON, dryRun bool, date string) agentsReport {
	text := e.red.Redact(a.Text)
	ar := agentsReport{Mode: a.Mode, Text: text}
	path := filepath.Join(root, agentsFile)
	fi, err := os.Lstat(path)
	var content string
	switch {
	case errors.Is(err, fs.ErrNotExist):
		ar.Mode, content = agentsModeNew, withNewline(text)
		if _, err := os.Lstat(filepath.Join(root, "CLAUDE.md")); err == nil {
			ar.Warning = agentsClaudeNote
		}
	case err != nil:
		ar.err = fmt.Errorf("read %s: %w", agentsFile, err)
		return ar
	case fi.Mode()&fs.ModeSymlink != 0:
		// Like the context-file loader: a symlink may point outside the repo.
		ar.Outcome, ar.Warning = agentsRefusedSymlink, "AGENTS.md is a symlink; not read or written"
		return ar
	case !fi.Mode().IsRegular():
		ar.err = fmt.Errorf("%s is not a regular file", agentsFile)
		return ar
	default:
		old, err := os.ReadFile(path)
		if err != nil {
			ar.err = fmt.Errorf("read %s: %w", agentsFile, err)
			return ar
		}
		ar.Mode = agentsModeAdditions
		content = withNewline(string(old)) + "\n## Added by jas bootstrap " + date + "\n\n" + text + "\n"
		ar.Diff = core.FormatDiffPlain(core.ComputeDiff(core.Change{Path: agentsFile, Old: string(old), New: content}, e.red.Redact))
		if ar.Diff == nil {
			ar.Diff = []string{}
		}
	}
	if dryRun || asJSON || !e.interactive {
		ar.Outcome = agentsHeadless
		return ar
	}
	prompt := "write AGENTS.md? [y/N] "
	if ar.Mode == agentsModeAdditions {
		prompt = "apply these additions to AGENTS.md? [y/N] "
	}
	printAgentsDraft(os.Stderr, ar)
	if ar.Warning != "" {
		fmt.Fprintln(os.Stderr, ar.Warning)
	}
	answer := strings.ToLower(strings.TrimSpace(askLine(ctx, e.stdin, os.Stderr, prompt)))
	if ctx.Err() != nil || (answer != "y" && answer != "yes") {
		ar.Outcome = agentsDeclined
		return ar
	}
	if err := writeAtomic(root, agentsFile, []byte(content)); err != nil {
		ar.err = err
		return ar
	}
	ar.Written, ar.Outcome = true, agentsWritten
	return ar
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
