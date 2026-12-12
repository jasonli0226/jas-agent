package scenario

import "fmt"

// Result is a bootstrap draft and its rendered YAML.
type Result struct {
	Draft Draft
	YAML  []byte
	Facts Facts
}

// Bootstrap drafts a scenario for the repo at root: scan, classify, merge
// the defaults, render, and check the draft with the runtime loader. date
// (YYYY-MM-DD) goes in the header. It writes nothing.
func Bootstrap(root, date string) (Result, error) {
	facts, warnings, err := Scan(root)
	if err != nil {
		return Result{}, fmt.Errorf("scan %s: %w", root, err)
	}
	types, stacks := Classify(facts)
	d, err := BuildDraft(facts, types, stacks)
	if err != nil {
		return Result{}, err
	}
	d.Warnings = append(warnings, d.Warnings...)
	if facts.Has("file:.mcp.json") {
		d.Warnings = append(d.Warnings, ".mcp.json found; MCP servers are not converted")
	}
	b, err := Render(d, date)
	if err != nil {
		return Result{}, err
	}
	if _, err := Parse(b); err != nil {
		return Result{}, fmt.Errorf("bootstrap produced an invalid draft (jas bug): %w", err)
	}
	return Result{Draft: d, YAML: b, Facts: facts}, nil
}
