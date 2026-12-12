package scenario

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

//go:embed defaults.yaml
var defaultsYAML []byte

// fragment is one entry of defaults.yaml: scenario fields that apply when
// every fact in When was found.
type fragment struct {
	When      []string        `yaml:"when"`
	Order     int             `yaml:"order"`
	Check     string          `yaml:"check"`
	EditCheck []EditCheck     `yaml:"edit_check"`
	Protect   []string        `yaml:"protect"`
	Tools     map[string]Tool `yaml:"tools"`
}

type defaults struct {
	Stacks map[string][]fragment `yaml:"stacks"`
	Types  map[string][]fragment `yaml:"types"`
}

func loadDefaults(b []byte) (defaults, error) {
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	var d defaults
	if err := dec.Decode(&d); err != nil && !errors.Is(err, io.EOF) {
		return defaults{}, fmt.Errorf("bootstrap defaults: %w", err)
	}
	return d, nil
}

type namedTool struct {
	Name string
	Tool Tool
}

// Draft is a scenario bootstrap proposes, each value with its evidence.
type Draft struct {
	Types, Stacks []Pick
	Check         sourced[string] // Value "" when none
	EditCheck     []sourced[EditCheck]
	Protect       []sourced[string]
	Generated     []sourced[Generated]
	Tools         []sourced[namedTool] // sorted by name
	Warnings      []string
	RefinedBy     string   // model that refined the draft; "" for stage 1 alone
	Removed       []string // "<field>: <value>" for stage-1 values the model dropped
}

// Redacted is a copy of d with redact applied to its free text: evidence,
// tool descriptions and removed values. Commands, globs and paths are kept
// as they are: they were checked against the repo and must run as written.
func (d Draft) Redacted(redact func(string) string) Draft {
	out := d
	out.Types, out.Stacks = redactPicks(d.Types, redact), redactPicks(d.Stacks, redact)
	out.Check.Evidence = redactAll(d.Check.Evidence, redact)
	out.EditCheck = redactSourced(d.EditCheck, redact)
	out.Protect = redactSourced(d.Protect, redact)
	out.Generated = redactSourced(d.Generated, redact)
	out.Tools = redactSourced(d.Tools, redact)
	for i := range out.Tools {
		out.Tools[i].Value.Tool.Description = redact(out.Tools[i].Value.Tool.Description)
	}
	out.Removed = redactAll(d.Removed, redact)
	return out
}

func redactAll(xs []string, redact func(string) string) []string {
	if xs == nil {
		return nil
	}
	out := make([]string, len(xs))
	for i, x := range xs {
		out[i] = redact(x)
	}
	return out
}

func redactPicks(ps []Pick, redact func(string) string) []Pick {
	out := slices.Clone(ps)
	for i := range out {
		out[i].Evidence = redactAll(out[i].Evidence, redact)
	}
	return out
}

func redactSourced[T any](xs []sourced[T], redact func(string) string) []sourced[T] {
	out := slices.Clone(xs)
	for i := range out {
		out[i].Evidence = redactAll(out[i].Evidence, redact)
	}
	return out
}

// BuildDraft merges the embedded defaults for the picked stacks and types,
// keeping only fragments whose facts were found, then adds lockfiles and
// the Makefile override. The error is for a broken embedded defaults file.
func BuildDraft(f Facts, types, stacks []Pick) (Draft, error) {
	defs, err := loadDefaults(defaultsYAML)
	if err != nil {
		return Draft{}, err
	}
	return buildDraft(defs, f, types, stacks), nil
}

// owned is a fragment with the pick it came from.
type owned struct {
	frag  fragment
	owner Pick
}

func buildDraft(defs defaults, f Facts, types, stacks []Pick) Draft {
	d := Draft{Types: types, Stacks: stacks}
	var frags []owned
	for _, set := range []struct {
		picks []Pick
		table map[string][]fragment
	}{{stacks, defs.Stacks}, {types, defs.Types}} {
		for _, p := range set.picks {
			for _, fr := range set.table[p.Name] {
				if whenHolds(fr.When, f) {
					frags = append(frags, owned{fr, p})
				}
			}
		}
	}
	d.Check = mergeCheck(frags, f)
	toolOwner := map[string]string{}
	for _, o := range frags {
		ev := evidence(o, f)
		for _, ec := range o.frag.EditCheck {
			if !slices.ContainsFunc(d.EditCheck, func(s sourced[EditCheck]) bool { return s.Value.Glob == ec.Glob }) {
				d.EditCheck = append(d.EditCheck, sourced[EditCheck]{Value: ec, Evidence: ev})
			}
		}
		for _, p := range o.frag.Protect {
			if !slices.ContainsFunc(d.Protect, func(s sourced[string]) bool { return s.Value == p }) {
				d.Protect = append(d.Protect, sourced[string]{Value: p, Evidence: ev})
			}
		}
		for _, name := range sortedToolNames(o.frag.Tools) {
			if first, ok := toolOwner[name]; ok {
				d.Warnings = append(d.Warnings, fmt.Sprintf("tools.%s: %s and %s both define it; kept %s",
					name, first, o.owner.Name, first))
				continue
			}
			toolOwner[name] = o.owner.Name
			d.Tools = append(d.Tools, sourced[namedTool]{Value: namedTool{name, o.frag.Tools[name]}, Evidence: ev})
		}
	}
	slices.SortStableFunc(d.Tools, func(a, b sourced[namedTool]) int {
		return strings.Compare(a.Value.Name, b.Value.Name)
	})
	d.Generated = lockfiles(f)
	return d
}

func whenHolds(when []string, f Facts) bool {
	for _, k := range when {
		if !f.Has(k) {
			return false
		}
	}
	return true
}

// evidence is the sources of a fragment's when facts, or its owner's
// evidence when it has none.
func evidence(o owned, f Facts) []string {
	if len(o.frag.When) == 0 {
		return o.owner.Evidence
	}
	var ev []string
	for _, k := range o.frag.When {
		ev = appendUnique(ev, f.Source(k))
	}
	return ev
}

// mergeCheck joins the fragments' checks in order, unless the Makefile
// offers its own entry point, which wins.
func mergeCheck(frags []owned, f Facts) sourced[string] {
	if f.Has("make:check") {
		return sourced[string]{Value: "make check", Evidence: []string{f.Source("make:check")}}
	}
	if f.Has("make:test") {
		if f.Has("make:lint") {
			return sourced[string]{Value: "make lint && make test", Evidence: []string{f.Source("make:lint"), f.Source("make:test")}}
		}
		return sourced[string]{Value: "make test", Evidence: []string{f.Source("make:test")}}
	}
	var withCheck []owned
	for _, o := range frags {
		if o.frag.Check != "" {
			withCheck = append(withCheck, o)
		}
	}
	slices.SortStableFunc(withCheck, func(a, b owned) int { return a.frag.Order - b.frag.Order })
	var cmds, ev []string
	for _, o := range withCheck {
		if !slices.Contains(cmds, o.frag.Check) {
			cmds = append(cmds, o.frag.Check)
			ev = appendUnique(ev, evidence(o, f)...)
		}
	}
	return sourced[string]{Value: strings.Join(cmds, " && "), Evidence: ev}
}

func sortedToolNames(m map[string]Tool) []string {
	names := make([]string, 0, len(m))
	for n := range m {
		names = append(names, n)
	}
	slices.Sort(names)
	return names
}
