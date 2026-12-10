package scenario

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
)

func picks(ns ...string) []Pick {
	out := []Pick{}
	for _, n := range ns {
		out = append(out, Pick{Name: n, Evidence: []string{"ev:" + n}})
	}
	return out
}

func TestDefaults_EveryStackHasEntry(t *testing.T) {
	d, err := loadDefaults(defaultsYAML)
	assert.NoErr(t, err)
	for _, s := range Stacks {
		if _, ok := d.Stacks[s]; !ok {
			t.Errorf("defaults.yaml has no entry for stack %s", s)
		}
	}
	for s := range d.Stacks {
		if !slices.Contains(Stacks, s) {
			t.Errorf("defaults.yaml stack %s is not in Stacks", s)
		}
	}
	for ty := range d.Types {
		if !slices.Contains(Types, ty) {
			t.Errorf("defaults.yaml type %s is not in Types", ty)
		}
	}
}

func TestDefaults_UnknownKeyRefused(t *testing.T) {
	_, err := loadDefaults([]byte("stacks:\n  go:\n    - chek: x\n"))
	if err == nil {
		t.Fatal("unknown fragment key accepted")
	}
}

func TestBuildDraft_WhenGates(t *testing.T) {
	d, err := BuildDraft(factsOf("file:package.json", "script:test"), picks("other"), picks("node"))
	assert.NoErr(t, err)
	assert.Eq(t, d.Check.Value, "npm test")
	if !reflect.DeepEqual(d.Check.Evidence, []string{"script:test"}) {
		t.Errorf("evidence = %v", d.Check.Evidence)
	}
}

func TestBuildDraft_CheckOrder(t *testing.T) {
	d, err := BuildDraft(factsOf("file:package.json", "script:lint", "script:test", "file:tsconfig.json"),
		picks("other"), picks("node", "typescript"))
	assert.NoErr(t, err)
	assert.Eq(t, d.Check.Value, "npm run lint && npx tsc --noEmit && npm test")
}

func TestBuildDraft_GoCheck(t *testing.T) {
	d, err := BuildDraft(factsOf("file:go.mod"), picks("cli"), picks("go"))
	assert.NoErr(t, err)
	assert.Eq(t, d.Check.Value, "go build ./... && go test ./...")
	assert.Eq(t, len(d.EditCheck), 0)
}

func TestBuildDraft_MakeCheckWins(t *testing.T) {
	d, err := BuildDraft(factsWith("file:go.mod", "go.mod", "make:check", "Makefile:3", "make:test", "Makefile:5"),
		picks("cli"), picks("go"))
	assert.NoErr(t, err)
	assert.Eq(t, d.Check.Value, "make check")
	if !reflect.DeepEqual(d.Check.Evidence, []string{"Makefile:3"}) {
		t.Errorf("evidence = %v", d.Check.Evidence)
	}
}

func TestBuildDraft_MakeTestWithLint(t *testing.T) {
	d, err := BuildDraft(factsWith("file:go.mod", "go.mod", "make:lint", "Makefile:1", "make:test", "Makefile:4"),
		picks("cli"), picks("go"))
	assert.NoErr(t, err)
	assert.Eq(t, d.Check.Value, "make lint && make test")
	if !reflect.DeepEqual(d.Check.Evidence, []string{"Makefile:1", "Makefile:4"}) {
		t.Errorf("evidence = %v", d.Check.Evidence)
	}
}

func TestBuildDraft_MakeTestAlone(t *testing.T) {
	d, err := BuildDraft(factsOf("file:package.json", "script:test", "make:test"), picks("other"), picks("node"))
	assert.NoErr(t, err)
	assert.Eq(t, d.Check.Value, "make test")
}

func TestBuildDraft_ProtectToolsAndLocks(t *testing.T) {
	f := factsOf("file:package.json", "dep:npm:prisma", "dir:prisma/migrations", "dir:dist",
		"script:build", "lock:package-lock.json")
	d, err := BuildDraft(f, picks("web"), picks("node", "prisma"))
	assert.NoErr(t, err)
	var prot []string
	for _, p := range d.Protect {
		prot = append(prot, p.Value)
	}
	if !reflect.DeepEqual(prot, []string{"prisma/migrations/**", "dist/**"}) {
		t.Errorf("protect = %v", prot)
	}
	var tools []string
	for _, tl := range d.Tools {
		tools = append(tools, tl.Value.Name)
	}
	if !reflect.DeepEqual(tools, []string{"build", "generate", "migrate"}) {
		t.Errorf("tools = %v", tools)
	}
	assert.Eq(t, d.Tools[2].Value.Tool.Approve, "always")
	if !reflect.DeepEqual(d.Tools[1].Evidence, []string{"ev:prisma"}) {
		t.Errorf("generate evidence = %v (want the stack's evidence)", d.Tools[1].Evidence)
	}
	assert.Eq(t, len(d.Generated), 1)
}

func TestBuildDraft_ToolCollision(t *testing.T) {
	defs, err := loadDefaults([]byte(`
stacks:
  go:
    - tools: {build: {run: go build}}
  node:
    - tools: {build: {run: npm run build}}
`))
	assert.NoErr(t, err)
	d := buildDraft(defs, Facts{}, picks("other"), picks("go", "node"))
	if len(d.Tools) != 1 || d.Tools[0].Value.Tool.Run != "go build" {
		t.Errorf("tools = %+v", d.Tools)
	}
	if len(d.Warnings) != 1 || !strings.Contains(d.Warnings[0], "tools.build") {
		t.Errorf("warnings = %q", d.Warnings)
	}
}

func TestBuildDraft_EditCheckUnion(t *testing.T) {
	defs, err := loadDefaults([]byte(`
stacks:
  typescript:
    - edit_check: [{glob: "**/*.ts", run: "a {file}"}]
  react:
    - edit_check: [{glob: "**/*.ts", run: "b {file}"}]
`))
	assert.NoErr(t, err)
	d := buildDraft(defs, Facts{}, picks("other"), picks("typescript", "react"))
	assert.Eq(t, len(d.EditCheck), 1)
	assert.Eq(t, d.EditCheck[0].Value.Run, "a {file}")
}
