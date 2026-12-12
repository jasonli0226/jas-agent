package main

import (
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
	"strings"
	"time"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/scenario"
)

const (
	bootstrapUsage = "usage: jas bootstrap [--json] [--dry-run]"
	// scenarioDraftFile is where a draft goes when a scenario already exists.
	scenarioDraftFile = ".jas/scenario.draft.yaml"
)

type evidenced struct {
	Name     string   `json:"name"`
	Evidence []string `json:"evidence"`
}

type fieldReport struct {
	Value    any      `json:"value"`
	Evidence []string `json:"evidence"`
}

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
}

// bootstrapCmd runs jas bootstrap: draft .jas/scenario.yaml from a scan of
// the repo. An existing scenario is never touched; the draft then goes to
// .jas/scenario.draft.yaml with a diff.
func bootstrapCmd(args []string) error {
	fs := flag.NewFlagSet("bootstrap", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	asJSON := fs.Bool("json", false, "print the report as one JSON object")
	dryRun := fs.Bool("dry-run", false, "write nothing; show the draft")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return usageErr("%s", bootstrapUsage)
	}
	cwd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("getwd: %w", err)
	}
	root := core.FindRoot(cwd)
	res, err := scenario.Bootstrap(root, time.Now().Format("2006-01-02"))
	if err != nil {
		return err
	}
	existing, exists, err := readExistingScenario(root)
	if err != nil {
		return err
	}
	rep := newBootstrapReport(res, *dryRun)
	if exists {
		rep.Path, rep.WroteDraftFile = scenarioDraftFile, !*dryRun
		rep.Diff = scenarioDiff(existing, string(res.YAML))
	}
	if !*dryRun {
		if err := writeAtomic(root, rep.Path, res.YAML); err != nil {
			return err
		}
	}
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(rep)
	}
	printBootstrapReport(os.Stdout, rep)
	return nil
}

func readExistingScenario(root string) (string, bool, error) {
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(scenario.File)))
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
func scenarioDiff(old, draft string) []string {
	redact := newRedactor(os.Getenv("JAS_API_KEY")).Redact
	rows := core.FormatDiffPlain(core.ComputeDiff(core.Change{Path: scenario.File, Old: old, New: draft}, redact))
	if rows == nil {
		rows = []string{}
	}
	return rows
}

// writeAtomic writes b to root/rel through a temp file and a rename, so a
// failure never leaves a partial file. It creates the parent directory.
func writeAtomic(root, rel string, b []byte) error {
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
	defer os.Remove(tmp.Name())              // no-op after a successful rename
	if err := tmp.Chmod(0o644); err != nil { // CreateTemp makes it 0600; the file is meant to be committed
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
	}
	if d.Check.Value != "" {
		rep.Fields["check"] = fieldReport{d.Check.Value, d.Check.Evidence}
	}
	if len(d.EditCheck) > 0 {
		var vals []scenario.EditCheck
		var ev []string
		for _, e := range d.EditCheck {
			vals, ev = append(vals, e.Value), appendNew(ev, e.Evidence...)
		}
		rep.Fields["edit_check"] = fieldReport{vals, ev}
	}
	if len(d.Protect) > 0 {
		var vals, ev []string
		for _, p := range d.Protect {
			vals, ev = append(vals, p.Value), appendNew(ev, p.Evidence...)
		}
		rep.Fields["protect"] = fieldReport{vals, ev}
	}
	if len(d.Generated) > 0 {
		var vals []scenario.Generated
		var ev []string
		for _, g := range d.Generated {
			vals, ev = append(vals, g.Value), appendNew(ev, g.Evidence...)
		}
		rep.Fields["generated"] = fieldReport{vals, ev}
	}
	if len(d.Tools) > 0 {
		vals := map[string]string{}
		var ev []string
		for _, t := range d.Tools {
			vals[t.Value.Name] = t.Value.Tool.Run
			ev = appendNew(ev, t.Evidence...)
		}
		rep.Fields["tools"] = fieldReport{vals, ev}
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
	for _, key := range []string{"check", "edit_check", "protect", "generated", "tools"} {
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
