package main

import (
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
)

const (
	baseAgents  = "# Base\nIntro.\n\n## Safety\nNever commit secrets or .env files.\n\n## Testing\nRun go test ./...\n"
	testingOnly = "## Testing\nRun make test before every commit.\n"
)

// A child that only overrides ## Testing keeps the parent's Safety and
// carries one Testing section, the child's (#347).
func TestMergeAgents_SectionOverride(t *testing.T) {
	got, warns := mergeAgents([]agentsText{{"base", baseAgents}, {"ds", testingOnly}})
	assert.Contains(t, got, "Never commit secrets")
	assert.Contains(t, got, "Run make test before every commit.")
	assert.NotContains(t, got, "Run go test ./...")
	assert.Eq(t, strings.Count(got, "## Testing"), 1)
	// The replaced section stays where the parent had it.
	assertBefore(t, got, "# Base", "## Safety", "## Testing", "make test")
	assert.Eq(t, len(warns), 1)
	assert.Contains(t, warns[0], `ds AGENTS.md: "## Testing" replaces base's section`)
}

// A child's preamble and new sections follow the parent's text, as plain
// concatenation placed them, so text with no heading is never dropped and
// a child without headings reads as before.
func TestMergeAgents_NewSectionsAndPreambles(t *testing.T) {
	got, warns := mergeAgents([]agentsText{{"base", baseAgents}, {"ds", "Child intro.\n\n## Style\nShort names.\n"}})
	assertBefore(t, got, "# Base", "Intro.", "## Safety", "## Testing", "Child intro.", "## Style", "Short names.")
	assert.Eq(t, len(warns), 0)
}

// Headings match exactly: case and level matter, ### stays in its section.
func TestMergeAgents_HeadingMatchIsExact(t *testing.T) {
	got, _ := mergeAgents([]agentsText{
		{"base", "## Testing\nA\n### Unit\nB\n"},
		{"ds", "## testing\nC\n"},
	})
	assertBefore(t, got, "## Testing", "A", "### Unit", "B", "## testing", "C")
}

// A ## line inside a code fence is not a heading.
func TestMergeAgents_IgnoresFencedHeadings(t *testing.T) {
	parent := "## Notes\n```md\n## Testing\nfenced\n```\n"
	got, warns := mergeAgents([]agentsText{{"base", parent}, {"ds", "## Testing\nreal\n"}})
	assert.Contains(t, got, "fenced")
	assert.Contains(t, got, "real")
	assert.Eq(t, len(warns), 0)
}

// The grandchild's section wins over both ancestors'; each replacement warns.
func TestMergeAgents_ThreeLevels(t *testing.T) {
	got, warns := mergeAgents([]agentsText{
		{"root", "## Testing\nR\n"}, {"mid", "## Testing\nM\n"}, {"leaf", "## Testing\nL\n"},
	})
	assert.Eq(t, strings.TrimSpace(got), "## Testing\nL")
	assert.Eq(t, len(warns), 2)
	assert.Contains(t, warns[1], `leaf AGENTS.md: "## Testing" replaces mid's section`)
}

// A paragraph the child copies word for word from an ancestor warns.
func TestMergeAgents_WarnsOnRepeatedParagraph(t *testing.T) {
	_, warns := mergeAgents([]agentsText{
		{"base", baseAgents},
		{"ds", "## Style\nNever commit secrets or .env files.\n\nok\n"},
	})
	assert.Eq(t, len(warns), 1)
	assert.Contains(t, warns[0], "ds AGENTS.md repeats a paragraph from base: Never commit secrets")
}

func TestMergeAgents_SinglePartUnchanged(t *testing.T) {
	got, warns := mergeAgents([]agentsText{{"base", baseAgents}})
	assert.Eq(t, got, baseAgents)
	assert.Eq(t, len(warns), 0)
}
