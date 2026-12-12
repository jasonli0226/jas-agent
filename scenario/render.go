package scenario

import (
	"bytes"
	"fmt"
	"strings"

	"go.yaml.in/yaml/v3"
)

// draftHeader opens every draft; %s is the date (YYYY-MM-DD).
const draftHeader = "# drafted by jas bootstrap %s — review, then trust\n" +
	"# Nothing here is active until you trust this project on the next jas start.\n"

// Render writes d as scenario YAML: the header, then each field with its
// evidence as a line comment. Empty fields are left out.
func Render(d Draft, date string) ([]byte, error) {
	root := &yaml.Node{Kind: yaml.MappingNode}
	add := func(key string, val *yaml.Node) { root.Content = append(root.Content, scalar(key), val) }

	add("types", pickSeq(d.Types))
	if len(d.Stacks) > 0 {
		add("stacks", pickSeq(d.Stacks))
	}
	if d.Check.Value != "" {
		add("check", withComment(scalar(d.Check.Value), d.Check.Evidence, d.Check.Model))
	}
	if len(d.EditCheck) > 0 {
		seq := &yaml.Node{Kind: yaml.SequenceNode}
		for _, ec := range d.EditCheck {
			m := flowMap("glob", ec.Value.Glob, "run", ec.Value.Run)
			seq.Content = append(seq.Content, withComment(m, ec.Evidence, ec.Model))
		}
		add("edit_check", seq)
	}
	if len(d.Protect) > 0 {
		seq := &yaml.Node{Kind: yaml.SequenceNode}
		for _, p := range d.Protect {
			seq.Content = append(seq.Content, withComment(scalar(p.Value), p.Evidence, p.Model))
		}
		add("protect", seq)
	}
	if len(d.Generated) > 0 {
		seq := &yaml.Node{Kind: yaml.SequenceNode}
		for _, g := range d.Generated {
			m := flowMap("path", g.Value.Path, "regenerate", g.Value.Regenerate)
			seq.Content = append(seq.Content, withComment(m, g.Evidence, g.Model))
		}
		add("generated", seq)
	}
	if len(d.Tools) > 0 {
		m := &yaml.Node{Kind: yaml.MappingNode}
		for _, t := range d.Tools {
			kv := []string{"run", t.Value.Tool.Run}
			if t.Value.Tool.Description != "" {
				kv = append(kv, "description", t.Value.Tool.Description)
			}
			if t.Value.Tool.Approve != "" {
				kv = append(kv, "approve", t.Value.Tool.Approve)
			}
			m.Content = append(m.Content, scalar(t.Value.Name), withComment(flowMap(kv...), t.Evidence, t.Model))
		}
		add("tools", m)
	}

	var buf bytes.Buffer
	fmt.Fprintf(&buf, draftHeader, date)
	if d.RefinedBy != "" {
		fmt.Fprintf(&buf, "# refined by %s\n", d.RefinedBy)
	}
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(root); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func scalar(v string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Value: v} }

func withComment(n *yaml.Node, ev []string, model bool) *yaml.Node {
	if len(ev) > 0 {
		n.LineComment = "# " + modelPrefix(model) + strings.Join(ev, ", ")
	}
	return n
}

// modelPrefix tells the reader a value came from the study model, not a
// repo fact, so it gets the closer look.
func modelPrefix(model bool) string {
	if model {
		return "model: "
	}
	return ""
}

// flowMap is a one-line {k: v, …} mapping of string pairs.
func flowMap(kv ...string) *yaml.Node {
	m := &yaml.Node{Kind: yaml.MappingNode, Style: yaml.FlowStyle}
	for i := 0; i+1 < len(kv); i += 2 {
		m.Content = append(m.Content, scalar(kv[i]), scalar(kv[i+1]))
	}
	return m
}

// pickSeq is a flow sequence of pick names, commented "name: ev, ev; …".
func pickSeq(ps []Pick) *yaml.Node {
	seq := &yaml.Node{Kind: yaml.SequenceNode, Style: yaml.FlowStyle}
	var notes []string
	for _, p := range ps {
		seq.Content = append(seq.Content, scalar(p.Name))
		if len(p.Evidence) > 0 {
			notes = append(notes, p.Name+": "+modelPrefix(p.Model)+strings.Join(p.Evidence, ", "))
		}
	}
	if len(notes) > 0 {
		seq.LineComment = "# " + strings.Join(notes, "; ")
	}
	return seq
}
