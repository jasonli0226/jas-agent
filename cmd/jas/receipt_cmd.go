package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/receipt"
)

const receiptUsage = "usage: jas receipt [--json|--md] <session-id|latest|path>\n       jas receipt verify [--json] [--require-sandbox] <session-id|latest|path>"

func receiptCmd(args []string, stdout io.Writer) error {
	verify := len(args) > 0 && args[0] == "verify"
	if verify {
		args = args[1:]
	}
	fs := flag.NewFlagSet("receipt", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	asJSON := fs.Bool("json", false, "print one JSON object")
	asMD := fs.Bool("md", false, "print a Markdown transcript")
	requireSandbox := fs.Bool("require-sandbox", false, "fail verify unless every open ran under a sandbox backend")
	if err := fs.Parse(args); err != nil || fs.NArg() != 1 || *asMD && (*asJSON || verify) || *requireSandbox && !verify {
		return usageErr(receiptUsage)
	}
	home, err := settingsHome()
	if err != nil {
		return err
	}
	path, err := receipt.Resolve(home, fs.Arg(0))
	if err != nil {
		return &core.ExitError{Code: core.ExitUsage, Reason: err.Error()}
	}
	f, err := os.Open(path)
	if err != nil {
		return &core.ExitError{Code: core.ExitUsage, Reason: err.Error()}
	}
	defer f.Close()
	if verify {
		return receiptVerify(f, path, *asJSON, *requireSandbox, stdout)
	}
	s, err := receipt.Summarize(f)
	var nv *receipt.NewerVersionError
	if errors.As(err, &nv) || errors.Is(err, receipt.ErrNoEvents) {
		return &core.ExitError{Code: core.ExitFailure, Reason: fmt.Sprintf("%s: %v", path, err)}
	}
	if err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}
	s.Path = path
	if *asMD {
		return receiptMarkdown(f, path, s, stdout)
	}
	if *asJSON {
		return writeReceiptJSON(stdout, s)
	}
	printSanitized(stdout, func(w io.Writer) { printSummary(w, s) })
	return nil
}

func receiptMarkdown(f *os.File, path string, s receipt.Summary, stdout io.Writer) error {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}
	// The log was redacted when written; redaction runs again
	// because the transcript is meant to leave the machine.
	md, err := receipt.Transcript(f, s, errorRedactor().Redact)
	if err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}
	printSanitized(stdout, func(w io.Writer) { io.WriteString(w, md) })
	return nil
}

func receiptVerify(r io.Reader, path string, asJSON, requireSandbox bool, stdout io.Writer) error {
	v, err := receipt.Verify(r)
	if err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}
	v.Path = path
	if asJSON {
		if err := writeReceiptJSON(stdout, v); err != nil {
			return err
		}
	} else {
		printSanitized(stdout, func(w io.Writer) { printVerify(w, v, requireSandbox) })
	}
	if v.OK {
		if requireSandbox && !v.Sandboxed {
			return &core.ExitError{Code: core.ExitFailure, Reason: core.SanitizeLine("receipt verify failed: " + unsandboxedReason(v.Sandbox))}
		}
		return nil
	}
	for _, p := range v.Problems {
		if p.Fails() {
			return &core.ExitError{Code: core.ExitFailure, Reason: core.SanitizeLine(fmt.Sprintf("receipt verify failed: line %d: %s: %s", p.Line, p.Kind, p.Detail))}
		}
	}
	return &core.ExitError{Code: core.ExitFailure, Reason: "receipt verify failed"}
}

// printSanitized escapes control and format runes in everything print
// writes: receipt text comes from a log file that may be crafted, and any
// path can be passed, so it must not drive the terminal.
func printSanitized(w io.Writer, print func(io.Writer)) {
	var b strings.Builder
	print(&b)
	io.WriteString(w, core.SanitizeText(b.String()))
}

func writeReceiptJSON(w io.Writer, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "%s\n", b)
	return err
}

func printSummary(w io.Writer, s receipt.Summary) {
	fmt.Fprintf(w, "path: %s\n", s.Path)
	if s.SessionID != "" {
		fmt.Fprintf(w, "session: %s\n", s.SessionID)
	}
	if s.Ended {
		fmt.Fprintf(w, "ended: %s", s.Status)
		if s.ExitCode != nil {
			fmt.Fprintf(w, ", exit %d", *s.ExitCode)
		}
		if s.Reason != "" {
			fmt.Fprintf(w, " (%s)", s.Reason)
		}
		fmt.Fprintln(w)
	} else {
		fmt.Fprintln(w, "ended: no (the session is open, or jas was killed)")
	}
	fmt.Fprintf(w, "opens: %d, turns: %d, duration: %dms\n", s.Opens, s.Turns, s.DurationMS)
	fmt.Fprintf(w, "tokens: prompt %d, completion %d, cached %d\n", s.PromptTokens, s.CompletionTokens, s.CachedTokens)
	fmt.Fprintf(w, "tool calls: %d%s\n", s.ToolCalls, statusCounts(s.ToolResults))
	if tt := receipt.ToolTimeText(s.ToolTime); tt != "" {
		fmt.Fprintf(w, "tool time: %s\n", tt)
	}
	if s.Elided > 0 || s.Compactions > 0 {
		fmt.Fprintf(w, "context: elided %d, compacted %d\n", s.Elided, s.Compactions)
	}
	fmt.Fprintf(w, "approvals: granted %d, denied %d, unavailable %d; protect denied: %d\n",
		s.Approvals.Granted, s.Approvals.Denied, s.Approvals.Unavailable, s.ProtectDenied)
	if g := s.Guards; g != nil {
		fmt.Fprintf(w, "guards: clean %d, unsure %d, flagged %d, unavailable %d\n", g.Clean, g.Unsure, g.Flagged, g.Unavailable)
	}
	for _, c := range s.Checks {
		fmt.Fprintf(w, "check round %d: %s → exit %d\n", c.Round, c.Cmd, c.ExitCode)
	}
	printOutputChecks(w, s.OutputChecks)
	if s.ScenarioHash != "" {
		fmt.Fprintf(w, "scenario: %s\n", s.ScenarioHash)
	}
	if s.ProfileHash != "" {
		fmt.Fprintf(w, "profile: %s\n", s.ProfileHash)
	}
	if s.JasVersion != "" {
		fmt.Fprintf(w, "jas: %s\n", s.JasVersion)
	}
	if s.GitHead != "" {
		fmt.Fprintf(w, "git: %s%s\n", s.GitHead, dirtyNote(s.GitDirty))
	}
	if st := receipt.SandboxText(s.Sandbox); st != "" {
		fmt.Fprintf(w, "sandbox: %s\n", st)
	}
	if s.UnreadableLines > 0 {
		fmt.Fprintf(w, "unreadable lines: %d\n", s.UnreadableLines)
	}
	if s.FinalMessage != "" {
		fmt.Fprintf(w, "final message:\n%s\n", s.FinalMessage)
	}
}

func printOutputChecks(w io.Writer, checks []receipt.OutputCheck) {
	if len(checks) == 0 {
		return
	}
	if last := checks[len(checks)-1]; last.Valid {
		fmt.Fprintf(w, "output: valid (round %d)\n", last.Round)
		return
	}
	fmt.Fprintf(w, "output: invalid after %d rounds\n", len(checks))
}

func statusCounts(m map[string]int) string {
	if len(m) == 0 {
		return ""
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := " ("
	for i, k := range keys {
		if i > 0 {
			out += ", "
		}
		out += fmt.Sprintf("%s %d", k, m[k])
	}
	return out + ")"
}

const noOpens = "the log has no session_started or session_resumed"

func printVerify(w io.Writer, v receipt.VerifyResult, requireSandbox bool) {
	fmt.Fprintf(w, "path: %s\nsha256: %s\nevents: %d (seq %d..%d)\nended: %t\n", v.Path, v.SHA256, v.Events, v.FirstSeq, v.LastSeq, v.Ended)
	if st := receipt.SandboxText(v.Sandbox); st != "" {
		fmt.Fprintf(w, "sandbox: %s\n", st)
	}
	switch {
	case len(v.Sandbox) == 0:
		fmt.Fprintln(w, "note: "+noOpens)
	case !v.Sandboxed:
		fmt.Fprintln(w, "note: not every open had a sandbox backend; its shell commands could write the jas home, where the live log was")
	}
	for _, p := range v.Problems {
		fmt.Fprintf(w, "line %d: %s: %s\n", p.Line, p.Kind, p.Detail)
	}
	switch {
	case !v.OK:
		fmt.Fprintln(w, "FAILED")
	case requireSandbox && !v.Sandboxed:
		fmt.Fprintln(w, "FAILED: not sandboxed")
	default:
		fmt.Fprintln(w, "ok")
	}
}

func unsandboxedReason(opens []receipt.Sandbox) string {
	for i, s := range opens {
		switch {
		case s.Backend == "":
			return fmt.Sprintf("open %d recorded no sandbox", i+1)
		case !s.Protected():
			return fmt.Sprintf("open %d ran without a sandbox backend (%s)", i+1, s.Backend)
		}
	}
	return noOpens
}

func dirtyNote(dirty *bool) string {
	if dirty != nil && *dirty {
		return " (uncommitted changes)"
	}
	return ""
}
