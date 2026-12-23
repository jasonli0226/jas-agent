package core

import (
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
)

func TestPreviewLines(t *testing.T) {
	lines, n := PreviewLines("")
	assert.Eq(t, len(lines), 0)
	assert.Eq(t, n, 0)
	lines, n = PreviewLines("a\nb\n")
	assert.Eq(t, strings.Join(lines, "|"), "a|b")
	assert.Eq(t, n, 2)
	lines, n = PreviewLines("1\n2\n3\n4\n5\n6\n7")
	assert.Eq(t, len(lines), ReviewPreviewLines)
	assert.Eq(t, n, 7)
}

func TestCutRunes(t *testing.T) {
	assert.Eq(t, CutRunes("héllo", 5), "héllo")
	assert.Eq(t, CutRunes("héllo!", 5), "héll…")
}

func TestHumanSize(t *testing.T) {
	assert.Eq(t, HumanSize(12), "12 B")
	assert.Eq(t, HumanSize(2048), "2.0 KB")
	assert.Eq(t, HumanSize(3*1024*1024), "3.0 MB")
}

func TestVerdictLine(t *testing.T) {
	v := &Verdict{Class: VerdictFlagged, Model: "typesafe/jev-1.13-20260917", Scores: map[string]float64{
		"false_authority": 0.97, "addresses_agent": 0.98, "exfiltration": 0.99}}
	assert.Eq(t, VerdictLine(v), "guard flagged (typesafe/jev-1.13-20260917): addresses_agent 0.98 · exfiltration 0.99 · false_authority 0.97")
	u := &Verdict{Class: VerdictUnavailable, Err: "boom\x1b[31m red\nnext"}
	got := VerdictLine(u)
	assert.Contains(t, got, "guard unavailable: boom")
	assert.NotContains(t, got, "\x1b")
	assert.NotContains(t, got, "\n")
}
