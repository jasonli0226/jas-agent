package scenario

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
)

var update = flag.Bool("update", false, "rewrite bootstrap golden drafts")

const goldenDate = "2026-01-02"

func fixtures(t *testing.T) []string {
	t.Helper()
	dirs, err := os.ReadDir(filepath.Join("testdata", "bootstrap"))
	assert.NoErr(t, err)
	var out []string
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		out = append(out, d.Name())
	}
	if len(out) < 10 {
		t.Fatalf("found %d fixtures, want at least 10", len(out))
	}
	return out
}

func TestBootstrap_Golden(t *testing.T) {
	for _, name := range fixtures(t) {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join("testdata", "bootstrap", name)
			res, err := Bootstrap(filepath.Join(dir, "repo"), goldenDate)
			assert.NoErr(t, err)
			wantPath := filepath.Join(dir, "want.yaml")
			if *update {
				assert.NoErr(t, os.WriteFile(wantPath, res.YAML, 0o644))
			}
			want, err := os.ReadFile(wantPath)
			assert.NoErr(t, err)
			assert.Eq(t, string(res.YAML), string(want))
			if _, err := Parse(res.YAML); err != nil {
				t.Errorf("draft does not parse: %v", err)
			}
			for _, empty := range []string{"[]", "{}"} {
				if strings.Contains(string(res.YAML), empty) {
					t.Errorf("draft has an empty field %s", empty)
				}
			}
			if !strings.HasPrefix(string(res.YAML), "# drafted by jas bootstrap "+goldenDate+" — review, then trust\n"+
				"# Nothing here is active until you trust this project on the next jas start.\n") {
				t.Errorf("draft header wrong:\n%s", res.YAML)
			}
		})
	}
}

func TestBootstrap_Warnings(t *testing.T) {
	res, err := Bootstrap(filepath.Join("testdata", "bootstrap", "bad-package-json", "repo"), goldenDate)
	assert.NoErr(t, err)
	if len(res.Draft.Warnings) == 0 || !strings.HasPrefix(res.Draft.Warnings[0], "package.json:") {
		t.Errorf("warnings = %q", res.Draft.Warnings)
	}
	res, err = Bootstrap(filepath.Join("testdata", "bootstrap", "nest-prisma", "repo"), goldenDate)
	assert.NoErr(t, err)
	found := false
	for _, w := range res.Draft.Warnings {
		found = found || strings.Contains(w, ".mcp.json found; MCP servers are not converted")
	}
	if !found {
		t.Errorf("warnings = %q", res.Draft.Warnings)
	}
}

func TestRender_EvidenceComments(t *testing.T) {
	d := Draft{
		Types:   []Pick{{Name: "cli", Evidence: []string{"go.mod", "cmd"}}},
		Stacks:  []Pick{{Name: "go", Evidence: []string{"go.mod"}}},
		Check:   sourced[string]{Value: "go test ./...", Evidence: []string{"go.mod"}},
		Protect: []sourced[string]{{Value: "dist/**", Evidence: []string{"dist"}}},
		Tools: []sourced[namedTool]{{Value: namedTool{"plan", Tool{Run: "terraform plan", Approve: "always"}},
			Evidence: []string{"main.tf"}}},
	}
	b, err := Render(d, goldenDate)
	assert.NoErr(t, err)
	s := string(b)
	for _, want := range []string{
		"types: [cli] # cli: go.mod, cmd",
		"stacks: [go] # go: go.mod",
		"check: go test ./... # go.mod",
		"approve: always",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("render missing %q:\n%s", want, s)
		}
	}
	if live, _, _ := strings.Cut(s, templateHeader); strings.Contains(live, "edit_check") || strings.Contains(live, "generated") {
		t.Errorf("empty fields rendered:\n%s", s)
	}
	_, err = Parse(b)
	assert.NoErr(t, err)
}
