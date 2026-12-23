package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/internal/fsread"
	"github.com/jasonli0226/jas-agent/scenario"
)

const (
	bootstrapUsage = "usage: jas bootstrap [--json] [--dry-run] [--no-llm] [--trust-project] [--max-tokens N] [--timeout D] | jas bootstrap --check [--json]"
	// scenarioDraftFile is where a draft goes when a scenario already exists.
	scenarioDraftFile = ".jas/scenario.draft.yaml"
)

type evidenced struct {
	Name     string   `json:"name"`
	Evidence []string `json:"evidence"`
}

type fieldReport struct {
	Value      any      `json:"value"`
	Evidence   []string `json:"evidence"`
	ModelAdded bool     `json:"model_added"`
}

// agentsReport is the AGENTS.md draft a study proposed and what became of
// it. Text is redacted; Diff is null for a new file.
type agentsReport struct {
	Mode    string   `json:"mode"`
	Text    string   `json:"text"`
	Diff    []string `json:"diff"`
	Written bool     `json:"written"`
	Outcome string   `json:"-"` // bootstrap_result agents_md
	Warning string   `json:"-"` // also in the report's warnings
	err     error
}

var bootstrapFieldOrder = []string{"check", "edit_check", "protect", "generated", "tools"}

// bootstrapReport is the --json output and the source of the text report.
type bootstrapReport struct {
	Path           string                 `json:"path"`
	WroteDraftFile bool                   `json:"wrote_draft_file"`
	DryRun         bool                   `json:"dry_run"`
	Types          []evidenced            `json:"types"`
	Stacks         []evidenced            `json:"stacks"`
	Fields         map[string]fieldReport `json:"fields"`
	Warnings       []string               `json:"warnings"`
	ScenarioYAML   string                 `json:"scenario_yaml"`
	Diff           []string               `json:"diff"` // null when no scenario existed
	LLMUsed        bool                   `json:"llm_used"`
	FallbackReason string                 `json:"fallback_reason"`
	SessionID      *string                `json:"session_id"` // null with --dry-run or when the session log could not be written
	Tokens         int                    `json:"tokens"`
	Removed        []string               `json:"removed"`
	AgentsMD       *agentsReport          `json:"agents_md"`
	Notes          []string               `json:"notes"`
	ProviderError  string                 `json:"provider_error"` // "" unless fallback_reason is provider_error

	model    string   // the model that studied, for the text report
	proposed []string // "<field>: <value>  — <evidence>" for each model value
}

// bootstrapArgs are the jas bootstrap flags.
type bootstrapArgs struct {
	json, dryRun, noLLM, trust, check bool
	maxTokens                         int
	timeout                           time.Duration
}

func parseBootstrap(args []string) (bootstrapArgs, error) {
	fs := flag.NewFlagSet("bootstrap", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	ba := bootstrapArgs{maxTokens: bootstrapMaxTokens, timeout: bootstrapTimeout}
	fs.BoolVar(&ba.json, "json", false, "print the report as one JSON object")
	fs.BoolVar(&ba.dryRun, "dry-run", false, "write nothing; show the draft (implies --no-llm)")
	fs.BoolVar(&ba.noLLM, "no-llm", false, "draft from the scan alone; call no model")
	fs.BoolVar(&ba.trust, "trust-project", false, "load project context for the study without asking")
	fs.BoolVar(&ba.check, "check", false, "validate .jas/scenario.yaml; draft and run nothing")
	maxTokens := fs.String("max-tokens", "", "end the study before a request that would cross this many total tokens")
	timeout := fs.String("timeout", "", "end the study after this wall-clock duration")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return ba, usageErr("%s", bootstrapUsage)
	}
	if ba.check {
		var extra []string
		fs.Visit(func(f *flag.Flag) {
			if f.Name != "check" && f.Name != "json" {
				extra = append(extra, "--"+f.Name)
			}
		})
		if len(extra) > 0 {
			return ba, usageErr("--check takes only --json, got %s", strings.Join(extra, " "))
		}
		return ba, nil
	}
	var err error
	if *maxTokens != "" {
		if ba.maxTokens, err = strconv.Atoi(*maxTokens); err != nil || ba.maxTokens <= 0 {
			return ba, usageErr("--max-tokens must be a positive integer, got %q", *maxTokens)
		}
	}
	if *timeout != "" {
		if ba.timeout, err = time.ParseDuration(*timeout); err != nil || ba.timeout <= 0 {
			return ba, usageErr("--timeout must be a positive duration such as 10m, got %q", *timeout)
		}
	}
	return ba, nil
}

// bootstrapCmd runs jas bootstrap: draft .jas/scenario.yaml from a scan of
// the repo. An existing scenario is never touched; the draft then goes to
// .jas/scenario.draft.yaml with a diff.
func bootstrapCmd(ctx context.Context, args []string) error {
	return bootstrapRun(ctx, args, os.Stdout)
}

func bootstrapRun(ctx context.Context, args []string, out io.Writer) error {
	ba, err := parseBootstrap(args)
	if err != nil {
		return err
	}
	cwd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("getwd: %w", err)
	}
	root := core.FindRoot(cwd)
	if ba.check {
		return bootstrapCheck(root, ba.json, out)
	}
	e, reason, err := bootstrapSetup(ctx, ba, root)
	if err != nil {
		return err
	}
	date := time.Now().Format("2006-01-02")
	res, err := scenario.Bootstrap(root, date)
	if err != nil {
		return err
	}
	existing, exists, err := readExistingScenario(root)
	if err != nil {
		return err
	}
	log, sessionID := openBootstrapLog(e, root, ba.dryRun)
	defer log.close()
	sr := studyResult{Draft: res.Draft, Reason: reason}
	if reason == "" {
		if sr, err = runStudy(ctx, e, res, ba, log); err != nil {
			return err
		}
		// The scenario is committed: model free text is redacted before it is
		// written, as everywhere else it is shown.
		sr.Draft = sr.Draft.Redacted(e.red.Redact)
		if res, err = refinedResult(res, sr, date); err != nil {
			return err
		}
	} else if err := log.noStudy(e); err != nil {
		e.warn("bootstrap: session log: " + err.Error())
	}
	rep := newBootstrapReport(res, ba.dryRun)
	addStudy(&rep, sr, e.cfg.Model, e.red.Redact)
	if sessionID != "" {
		rep.SessionID = &sessionID
	}
	if exists {
		rep.Path, rep.WroteDraftFile = scenarioDraftFile, !ba.dryRun
		rep.Diff = scenarioDiff(existing, string(res.YAML), e.red.Redact)
	}
	if !ba.dryRun {
		if err := writeAtomic(root, rep.Path, res.YAML); err != nil {
			return err
		}
	}
	logResult := func() {
		if err := log.result(bootstrapResultEvent(rep, res.Draft, agentsOutcome(rep.AgentsMD))); err != nil {
			e.warn("bootstrap: session log: " + err.Error())
		}
	}
	if sr.Agents != nil {
		ar := applyAgentsDraft(ctx, e, root, *sr.Agents, ba.json, ba.dryRun, date)
		if ar.err != nil {
			return ar.err
		}
		if ar.Warning != "" {
			rep.Warnings = append(rep.Warnings, ar.Warning)
		}
		rep.AgentsMD = &ar
		if ctx.Err() != nil {
			// The scenario is already written: Ctrl-C at the prompt still
			// leaves a record of it.
			logResult()
			return errInterrupted()
		}
	}
	logResult()
	if ba.json {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return enc.Encode(rep)
	}
	printBootstrapReport(out, rep)
	return nil
}

// refinedResult is res with the study's draft when the study was used.
func refinedResult(res scenario.Result, sr studyResult, date string) (scenario.Result, error) {
	if !sr.Used {
		return res, nil
	}
	b, err := scenario.Render(sr.Draft, date)
	if err != nil {
		return res, err
	}
	if _, err := scenario.Parse(b); err != nil {
		return res, fmt.Errorf("bootstrap produced an invalid refined draft (jas bug): %w", err)
	}
	return scenario.Result{Draft: sr.Draft, YAML: b, Facts: res.Facts}, nil
}

// addStudy fills the report's study fields. Everything the model wrote
// passes redact.
func addStudy(rep *bootstrapReport, sr studyResult, model string, redact func(string) string) {
	rep.LLMUsed, rep.FallbackReason, rep.Tokens, rep.ProviderError = sr.Used, sr.Reason, sr.Tokens, sr.ProviderErr
	rep.model = model
	rep.ScenarioYAML = redact(rep.ScenarioYAML)
	rep.Notes = redactAll(sr.Notes, redact)
	rep.Removed = redactAll(rep.Removed, redact)
	rep.proposed = redactAll(proposedRows(sr.Draft), redact)
	for k, f := range rep.Fields {
		f.Value = redactValue(f.Value, redact)
		rep.Fields[k] = f
	}
}

// redactValue is a fieldReport value with redact applied to every string.
func redactValue(v any, redact func(string) string) any {
	switch x := v.(type) {
	case string:
		return redact(x)
	case []string:
		out := make([]string, len(x))
		for i, s := range x {
			out[i] = redact(s)
		}
		return out
	case []scenario.EditCheck:
		out := make([]scenario.EditCheck, len(x))
		for i, ec := range x {
			out[i] = scenario.EditCheck{Glob: redact(ec.Glob), Run: redact(ec.Run)}
		}
		return out
	case []scenario.Generated:
		out := make([]scenario.Generated, len(x))
		for i, g := range x {
			out[i] = scenario.Generated{Path: redact(g.Path), Regenerate: redact(g.Regenerate)}
		}
		return out
	case map[string]string:
		out := make(map[string]string, len(x))
		for k, s := range x {
			out[redact(k)] = redact(s)
		}
		return out
	}
	return v
}

func redactAll(xs []string, redact func(string) string) []string {
	out := make([]string, 0, len(xs))
	for _, x := range xs {
		out = append(out, core.Sanitize(redact(x)))
	}
	return out
}

// proposedRows lists the values the model added or changed, each with its
// evidence.
func proposedRows(d scenario.Draft) []string {
	var rows []string
	add := func(model bool, label string, ev []string) {
		if !model {
			return
		}
		if len(ev) > 0 {
			label += "  — " + strings.Join(ev, ", ")
		}
		rows = append(rows, label)
	}
	for _, p := range d.Types {
		add(p.Model, "types: "+p.Name, p.Evidence)
	}
	for _, p := range d.Stacks {
		add(p.Model, "stacks: "+p.Name, p.Evidence)
	}
	if d.Check.Value != "" {
		add(d.Check.Model, "check: "+d.Check.Value, d.Check.Evidence)
	}
	for _, x := range d.EditCheck {
		add(x.Model, "edit_check: "+x.Value.Glob+": "+x.Value.Run, x.Evidence)
	}
	for _, x := range d.Protect {
		add(x.Model, "protect: "+x.Value, x.Evidence)
	}
	for _, x := range d.Generated {
		add(x.Model, "generated: "+x.Value.Path, x.Evidence)
	}
	for _, x := range d.Tools {
		add(x.Model, "tools: "+x.Value.Name+": "+x.Value.Tool.Run, x.Evidence)
	}
	return rows
}

func readExistingScenario(root string) (string, bool, error) {
	b, err := fsread.ReadRegular(filepath.Join(root, filepath.FromSlash(scenario.File)), scenario.MaxFileBytes)
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("read %s: %w", scenario.File, err)
	}
	return string(b), true, nil
}

// scenarioDiff is the plain diff rows from old to draft; empty, not nil,
// when they match.
func scenarioDiff(old, draft string, redact func(string) string) []string {
	rows := core.FormatDiffPlain(core.ComputeDiff(core.Change{Path: scenario.File, Old: old, New: draft}, redact))
	if rows == nil {
		rows = []string{}
	}
	return rows
}

// writeAtomic writes b to root/rel through a temp file and a rename, so a
// failure never leaves a partial file. It creates the parent directory.
func writeAtomic(root, rel string, b []byte) error {
	return writeAtomicPerm(root, rel, b, 0o644) // the file is meant to be committed
}

// writeAtomicPerm is writeAtomic with the file's permission bits.
func writeAtomicPerm(root, rel string, b []byte, perm fs.FileMode) error {
	path := filepath.Join(root, filepath.FromSlash(rel))
	dir := filepath.Dir(path)
	if fi, err := os.Lstat(dir); err == nil && fi.Mode()&fs.ModeSymlink != 0 {
		return fmt.Errorf("%s is a symlink; refusing to write outside the repo", filepath.Dir(rel))
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create %s: %w", filepath.Dir(rel), err)
	}
	tmp, err := os.CreateTemp(dir, ".bootstrap-*.tmp")
	if err != nil {
		return fmt.Errorf("write %s: %w", rel, err)
	}
	defer os.Remove(tmp.Name())             // no-op after a successful rename
	if err := tmp.Chmod(perm); err != nil { // CreateTemp makes it 0600
		tmp.Close()
		return fmt.Errorf("write %s: %w", rel, err)
	}
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return fmt.Errorf("write %s: %w", rel, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("write %s: %w", rel, err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("write %s: %w", rel, err)
	}
	return nil
}

func newBootstrapReport(res scenario.Result, dryRun bool) bootstrapReport {
	d := res.Draft
	rep := bootstrapReport{
		Path:         scenario.File,
		DryRun:       dryRun,
		Types:        evidencedPicks(d.Types),
		Stacks:       evidencedPicks(d.Stacks),
		Fields:       map[string]fieldReport{},
		Warnings:     append([]string{}, d.Warnings...),
		ScenarioYAML: string(res.YAML),
		Removed:      append([]string{}, d.Removed...),
	}
	if d.Check.Value != "" {
		rep.Fields["check"] = fieldReport{d.Check.Value, d.Check.Evidence, d.Check.Model}
	}
	if len(d.EditCheck) > 0 {
		var vals []scenario.EditCheck
		var ev []string
		model := false
		for _, e := range d.EditCheck {
			vals, ev, model = append(vals, e.Value), appendNew(ev, e.Evidence...), model || e.Model
		}
		rep.Fields["edit_check"] = fieldReport{vals, ev, model}
	}
	if len(d.Protect) > 0 {
		var vals, ev []string
		model := false
		for _, p := range d.Protect {
			vals, ev, model = append(vals, p.Value), appendNew(ev, p.Evidence...), model || p.Model
		}
		rep.Fields["protect"] = fieldReport{vals, ev, model}
	}
	if len(d.Generated) > 0 {
		var vals []scenario.Generated
		var ev []string
		model := false
		for _, g := range d.Generated {
			vals, ev, model = append(vals, g.Value), appendNew(ev, g.Evidence...), model || g.Model
		}
		rep.Fields["generated"] = fieldReport{vals, ev, model}
	}
	if len(d.Tools) > 0 {
		vals := map[string]string{}
		var ev []string
		model := false
		for _, t := range d.Tools {
			vals[t.Value.Name] = t.Value.Tool.Run
			ev, model = appendNew(ev, t.Evidence...), model || t.Model
		}
		rep.Fields["tools"] = fieldReport{vals, ev, model}
	}
	return rep
}

func evidencedPicks(ps []scenario.Pick) []evidenced {
	out := []evidenced{}
	for _, p := range ps {
		ev := p.Evidence
		if ev == nil {
			ev = []string{}
		}
		out = append(out, evidenced{p.Name, ev})
	}
	return out
}

func appendNew(dst []string, src ...string) []string {
	for _, s := range src {
		if !slices.Contains(dst, s) {
			dst = append(dst, s)
		}
	}
	return dst
}

func printBootstrapReport(w io.Writer, rep bootstrapReport) {
	verb := "drafted"
	if rep.DryRun {
		verb = "would draft"
	}
	fmt.Fprintf(w, "jas bootstrap: %s %s", verb, rep.Path)
	if rep.Diff != nil {
		fmt.Fprintf(w, " (%s already exists and is unchanged)", scenario.File)
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w)
	row := func(label, value string, ev []string) {
		line := fmt.Sprintf("  %-10s  %s", label, value)
		if len(ev) > 0 {
			line += "  — " + strings.Join(ev, ", ")
		}
		fmt.Fprintln(w, line)
	}
	for _, p := range rep.Types {
		row("types", p.Name, p.Evidence)
	}
	for _, p := range rep.Stacks {
		row("stacks", p.Name, p.Evidence)
	}
	for _, key := range bootstrapFieldOrder {
		if f, ok := rep.Fields[key]; ok {
			row(key, fieldText(f.Value), f.Evidence)
		}
	}
	if len(rep.Warnings) > 0 {
		fmt.Fprintln(w, "\nwarnings:")
		for _, x := range rep.Warnings {
			fmt.Fprintln(w, "  "+x)
		}
	}
	printStudy(w, rep)
	printAgentsReport(w, rep.AgentsMD)
	if rep.DryRun {
		fmt.Fprintf(w, "\n%s", rep.ScenarioYAML)
	}
	if rep.Diff != nil {
		fmt.Fprintf(w, "\nchanges from %s:\n", scenario.File)
		if len(rep.Diff) == 0 {
			fmt.Fprintln(w, "  none")
		}
		for _, r := range rep.Diff {
			fmt.Fprintln(w, r)
		}
	}
	if rep.DryRun {
		fmt.Fprintf(w, "\nNext: run jas bootstrap without --dry-run to write %s.\n", rep.Path)
		return
	}
	fmt.Fprintf(w, "\nNext: review %s, then start jas to trust it.\n", rep.Path)
}

func printStudy(w io.Writer, rep bootstrapReport) {
	switch {
	case rep.LLMUsed:
		fmt.Fprintf(w, "\nstudy: used %s, %d tokens\n", core.Sanitize(rep.model), rep.Tokens)
	case rep.ProviderError != "":
		fmt.Fprintf(w, "\nstudy: skipped (%s: %s)\n", rep.FallbackReason, core.Sanitize(rep.ProviderError))
	default:
		fmt.Fprintf(w, "\nstudy: skipped (%s)\n", rep.FallbackReason)
	}
	list := func(title string, rows []string) {
		if len(rows) == 0 {
			return
		}
		fmt.Fprintf(w, "\n%s:\n", title)
		for _, r := range rows {
			fmt.Fprintln(w, "  "+r)
		}
	}
	list("proposed by the model, check these", rep.proposed)
	list("removed by the model", rep.Removed)
	list("notes", rep.Notes)
}

// fieldText is a field value on one report line.
func fieldText(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []string:
		return strings.Join(x, ", ")
	case []scenario.EditCheck:
		var parts []string
		for _, e := range x {
			parts = append(parts, e.Glob+": "+e.Run)
		}
		return strings.Join(parts, "; ")
	case []scenario.Generated:
		var parts []string
		for _, g := range x {
			parts = append(parts, g.Path)
		}
		return strings.Join(parts, ", ")
	case map[string]string:
		var parts []string
		for _, k := range slices.Sorted(maps.Keys(x)) {
			parts = append(parts, k+": "+x[k])
		}
		return strings.Join(parts, "; ")
	}
	return fmt.Sprint(v)
}
