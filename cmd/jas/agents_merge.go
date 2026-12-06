package main

import (
	"fmt"
	"strings"
)

// agentsText is one profile's AGENTS.md text, as the prompt would carry it.
type agentsText struct {
	name, text string
}

// agentsSection is a run of an AGENTS.md: the preamble before the first
// "## " heading (heading ""), or a "## " heading line with everything up to
// the next one. Deeper headings stay inside their section.
type agentsSection struct {
	heading string // the trimmed "## …" line; "" for the preamble
	body    string // the section's text, its heading line included
}

// minRepeatParagraph is the shortest paragraph (in bytes) that warns when a
// child repeats it word for word; shorter ones ("ok", a rule line) are noise.
const minRepeatParagraph = 20

// mergeAgents merges a profile chain's AGENTS.md texts, root first, by
// section: a child's "## " section replaces the section with the exact same
// heading where the parent had it; everything else a profile has (its
// preamble before any heading, and new sections) follows what came before,
// as plain concatenation would place it. No text is dropped without a
// heading match. The warnings name every replacement and every paragraph a
// child repeats from an ancestor, since a weaker restatement under the same
// heading fully replaces the parent's.
func mergeAgents(parts []agentsText) (string, []string) {
	if len(parts) == 1 {
		return parts[0].text, nil
	}
	var (
		blocks []string              // merged bodies in order
		at     = map[string]int{}    // heading -> index in blocks
		owner  = map[string]string{} // heading -> profile that set it
		seen   = map[string]string{} // ancestor paragraph -> its profile
		warns  []string
	)
	for _, p := range parts {
		warns = append(warns, repeatedParagraphs(p, seen)...)
		for _, s := range splitSections(p.text) {
			i, ok := at[s.heading]
			switch {
			case s.heading == "" || !ok:
				if s.heading != "" {
					at[s.heading] = len(blocks)
				}
				blocks = append(blocks, s.body)
			case owner[s.heading] != p.name:
				warns = append(warns, fmt.Sprintf("%s %s: %q replaces %s's section", p.name, profileAgentsFile, s.heading, owner[s.heading]))
				blocks[i] = s.body
			default: // the same heading twice in one file: keep both
				blocks[i] += "\n\n" + s.body
			}
			if s.heading != "" {
				owner[s.heading] = p.name
			}
		}
		for _, para := range paragraphs(p.text) {
			if _, ok := seen[para]; !ok {
				seen[para] = p.name
			}
		}
	}
	return strings.Join(blocks, "\n\n") + "\n", warns
}

// splitSections cuts text at "## " heading lines outside code fences. Each
// body is trimmed of surrounding blank lines; empty ones are dropped.
func splitSections(text string) []agentsSection {
	var (
		out     []agentsSection
		cur     agentsSection
		lines   []string
		inFence bool
	)
	flush := func() {
		cur.body = strings.Trim(strings.Join(lines, "\n"), "\n")
		if strings.TrimSpace(cur.body) != "" {
			out = append(out, cur)
		}
	}
	for _, line := range strings.Split(text, "\n") {
		if isFence(line) {
			inFence = !inFence
		}
		if !inFence && strings.HasPrefix(line, "## ") {
			flush()
			cur, lines = agentsSection{heading: strings.TrimRight(line, " \t\r")}, nil
		}
		lines = append(lines, line)
	}
	flush()
	return out
}

// isFence reports whether line opens or closes a fenced code block.
func isFence(line string) bool {
	t := strings.TrimLeft(line, " ")
	return strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~")
}

// paragraphs are text's blank-line-separated blocks with heading lines
// removed, trimmed, at least minRepeatParagraph long.
func paragraphs(text string) []string {
	var out []string
	for _, block := range strings.Split(text, "\n\n") {
		var keep []string
		for _, line := range strings.Split(block, "\n") {
			if !strings.HasPrefix(line, "#") {
				keep = append(keep, line)
			}
		}
		if para := strings.TrimSpace(strings.Join(keep, "\n")); len(para) >= minRepeatParagraph {
			out = append(out, para)
		}
	}
	return out
}

// repeatedParagraphs warns once per paragraph of p that an ancestor (in
// seen) already has word for word.
func repeatedParagraphs(p agentsText, seen map[string]string) []string {
	var warns []string
	for _, para := range paragraphs(p.text) {
		if from, ok := seen[para]; ok && from != p.name {
			first, _, _ := strings.Cut(para, "\n")
			warns = append(warns, fmt.Sprintf("%s %s repeats a paragraph from %s: %s", p.name, profileAgentsFile, from, first))
		}
	}
	return warns
}
