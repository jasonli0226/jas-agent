package scenario

import (
	"maps"
	"slices"
)

// merge replaces the stage-1 fields with the answer's. A value equal to a
// stage-1 value keeps the stage-1 evidence; any other is marked Model.
func (s *Study) merge(a answer) Draft {
	base := s.base.Draft
	d := Draft{Generated: base.Generated, Warnings: base.Warnings}
	d.Types = mergePicks(base.Types, a.Types, "types", &d.Removed)
	d.Stacks = mergePicks(base.Stacks, a.Stacks, "stacks", &d.Removed)

	var check []sourced[string]
	if a.Check != nil {
		check = []sourced[string]{{Value: a.Check.Value, Evidence: a.Check.Evidence, Model: true}}
	}
	var baseCheck []sourced[string]
	if base.Check.Value != "" {
		baseCheck = []sourced[string]{base.Check}
	}
	if c := mergeSourced(baseCheck, check, eqValue[string], keepBase[string], func(v string) string { return "check: " + v }, &d.Removed); len(c) > 0 {
		d.Check = c[0]
	}

	var ecs []sourced[EditCheck]
	for _, ec := range a.EditCheck {
		ecs = append(ecs, sourced[EditCheck]{Value: EditCheck{ec.Glob, ec.Run}, Evidence: ec.Evidence, Model: true})
	}
	d.EditCheck = mergeSourced(base.EditCheck, ecs, eqValue[EditCheck], keepBase[EditCheck],
		func(v EditCheck) string { return "edit_check: " + v.Glob + ": " + v.Run }, &d.Removed)

	var prot []sourced[string]
	for _, pr := range a.Protect {
		prot = append(prot, sourced[string]{Value: pr.Path, Evidence: pr.Evidence, Model: true})
	}
	d.Protect = mergeSourced(base.Protect, prot, eqValue[string], keepBase[string], func(v string) string { return "protect: " + v }, &d.Removed)

	var tls []sourced[namedTool]
	for _, name := range slices.Sorted(maps.Keys(a.Tools)) {
		t := a.Tools[name]
		tool := Tool{Run: t.Run, Description: t.Description}
		// A tool the user must approve stays approve-gated whatever the model
		// proposes, and so does a gated run the model moves to another name.
		if i := slices.IndexFunc(base.Tools, func(b sourced[namedTool]) bool { return b.Value.Name == name }); i >= 0 {
			tool.Approve = base.Tools[i].Value.Tool.Approve
		}
		if len(s.gated[t.Run]) > 0 {
			tool.Approve = approveAlways
		}
		tls = append(tls, sourced[namedTool]{Value: namedTool{name, tool}, Evidence: t.Evidence, Model: true})
	}
	d.Tools = mergeSourced(base.Tools, tls, sameTool, keepTool,
		func(v namedTool) string { return "tools: " + v.Name + ": " + v.Tool.Run }, &d.Removed)
	return d
}

func eqValue[T comparable](base, ans T) bool { return base == ans }

func keepBase[T any](base, _ sourced[T]) sourced[T] { return base }

func sameTool(base, ans namedTool) bool {
	return base.Name == ans.Name && base.Tool.Run == ans.Tool.Run
}

// keepTool keeps the stage-1 tool unless the model rewrote its description;
// that rewrite is the model's, and falls back to the stage-1 evidence so its
// "# model:" comment is never blank.
func keepTool(base, ans sourced[namedTool]) sourced[namedTool] {
	desc := ans.Value.Tool.Description
	if desc == "" || desc == base.Value.Tool.Description {
		return base
	}
	out := base
	out.Value.Tool.Description = desc
	out.Model = true
	if len(ans.Evidence) > 0 {
		out.Evidence = ans.Evidence
	}
	return out
}

func mergeSourced[T any](base, ans []sourced[T], eq func(base, ans T) bool, keep func(base, ans sourced[T]) sourced[T],
	show func(T) string, removed *[]string) []sourced[T] {
	out := make([]sourced[T], 0, len(ans))
	for _, v := range ans {
		if i := slices.IndexFunc(base, func(b sourced[T]) bool { return eq(b.Value, v.Value) }); i >= 0 {
			v = keep(base[i], v)
		}
		out = append(out, v)
	}
	for _, b := range base {
		if !slices.ContainsFunc(ans, func(v sourced[T]) bool { return eq(b.Value, v.Value) }) {
			*removed = append(*removed, show(b.Value))
		}
	}
	return out
}

func mergePicks(base []Pick, names []string, field string, removed *[]string) []Pick {
	out := make([]Pick, 0, len(names))
	for _, n := range names {
		if i := slices.IndexFunc(base, func(b Pick) bool { return b.Name == n }); i >= 0 {
			out = append(out, base[i])
		} else {
			out = append(out, Pick{Name: n, Model: true})
		}
	}
	for _, b := range base {
		if !slices.Contains(names, b.Name) {
			*removed = append(*removed, field+": "+b.Name)
		}
	}
	return out
}
