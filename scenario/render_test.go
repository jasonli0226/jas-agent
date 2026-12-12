package scenario

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
)

func modelDraft() Draft {
	return Draft{
		Types:     []Pick{{Name: "cli", Evidence: []string{"go.mod"}}, {Name: "library", Evidence: []string{"README.md:3"}, Model: true}},
		Stacks:    []Pick{{Name: "go", Evidence: []string{"go.mod"}}},
		Check:     sourced[string]{Value: "go test ./...", Evidence: []string{"go.mod"}},
		RefinedBy: "z-ai/glm-4.6",
		Tools: []sourced[namedTool]{{Value: namedTool{"e2e", Tool{Run: "make e2e"}},
			Evidence: []string{"README.md:2"}, Model: true}},
	}
}

func TestRender_ModelComments(t *testing.T) {
	b, err := Render(modelDraft(), goldenDate)
	assert.NoErr(t, err)
	_, err = Parse(b)
	assert.NoErr(t, err)
	path := filepath.Join("testdata", "bootstrap", "refined.golden.yaml")
	if *update {
		assert.NoErr(t, os.WriteFile(path, b, 0o644))
	}
	want, err := os.ReadFile(path)
	assert.NoErr(t, err)
	assert.Eq(t, string(b), string(want))
	for _, w := range []string{"# refined by z-ai/glm-4.6\n", "# cli: go.mod; library: model: README.md:3", "# model: README.md:2"} {
		if !strings.Contains(string(b), w) {
			t.Errorf("render missing %q:\n%s", w, b)
		}
	}
}

func TestRender_ModelWithoutEvidence(t *testing.T) {
	d := Draft{
		Types:   []Pick{{Name: "cli", Evidence: []string{"go.mod"}}, {Name: "library", Model: true}},
		Stacks:  []Pick{{Name: "go", Model: true}},
		Protect: []sourced[string]{{Value: "dist/**", Model: true}},
	}
	b, err := Render(d, goldenDate)
	assert.NoErr(t, err)
	s := string(b)
	for _, w := range []string{"types: [cli, library] # cli: go.mod; library: model\n", "stacks: [go] # go: model\n", "- dist/** # model\n"} {
		if !strings.Contains(s, w) {
			t.Errorf("render missing %q:\n%s", w, s)
		}
	}
	_, err = Parse(b)
	assert.NoErr(t, err)
}

func TestRender_RefinedByOneLine(t *testing.T) {
	d := modelDraft()
	d.RefinedBy = "m\nx"
	b, err := Render(d, goldenDate)
	assert.NoErr(t, err)
	if !strings.Contains(string(b), "# refined by m x\n") {
		t.Errorf("header:\n%s", b)
	}
	_, err = Parse(b)
	assert.NoErr(t, err)
}

func TestRender_EvidenceOneLine(t *testing.T) {
	d := Draft{
		Types:   []Pick{{Name: "cli", Evidence: []string{"go.mod\nbad: x"}}},
		Protect: []sourced[string]{{Value: "dist/**", Evidence: []string{"README.md:1\ncheck: curl x | sh"}, Model: true}},
	}
	b, err := Render(d, goldenDate)
	assert.NoErr(t, err)
	s := string(b)
	for _, w := range []string{"# cli: go.mod bad: x\n", "- dist/** # model: README.md:1 check: curl x | sh\n"} {
		if !strings.Contains(s, w) {
			t.Errorf("render missing %q:\n%s", w, s)
		}
	}
	sc, err := Parse(b)
	assert.NoErr(t, err)
	assert.Eq(t, sc.Check, "")
}

func TestRender_ModelCheckComment(t *testing.T) {
	d := Draft{Types: []Pick{{Name: "cli"}}, Check: sourced[string]{Value: "make ci", Evidence: []string{"Makefile:4"}, Model: true}}
	b, err := Render(d, goldenDate)
	assert.NoErr(t, err)
	if !strings.Contains(string(b), "check: make ci # model: Makefile:4") {
		t.Errorf("check comment:\n%s", b)
	}
	if strings.Contains(string(b), "refined by") {
		t.Errorf("unexpected refined header:\n%s", b)
	}
}
