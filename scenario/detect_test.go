package scenario

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
)

// writeTree creates files (slash paths → content) under root.
func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, body := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		assert.NoErr(t, os.MkdirAll(filepath.Dir(p), 0o755))
		assert.NoErr(t, os.WriteFile(p, []byte(body), 0o644))
	}
}

func scanTree(t *testing.T, files map[string]string) (Facts, []string) {
	t.Helper()
	root := t.TempDir()
	writeTree(t, root, files)
	f, warn, err := Scan(root)
	assert.NoErr(t, err)
	return f, warn
}

func wantFacts(t *testing.T, f Facts, keys ...string) {
	t.Helper()
	for _, k := range keys {
		if !f.Has(k) {
			t.Errorf("missing fact %s; have %v", k, f.All())
		}
	}
}

func TestScan_Markers(t *testing.T) {
	f, _ := scanTree(t, map[string]string{
		"go.mod":                    "module x\n",
		"cmd/x/main.go":             "package main\n",
		"Makefile":                  "all:\n",
		"prisma/migrations/0/m.sql": "",
	})
	wantFacts(t, f, "file:go.mod", "dir:cmd", "file:Makefile", "dir:prisma/migrations")
	assert.Eq(t, f.Source("file:go.mod"), "go.mod")
	assert.Eq(t, f.Source("dir:prisma/migrations"), "prisma/migrations")
	assert.Eq(t, f.Has("file:package.json"), false)
}

func TestScan_PackageJSON(t *testing.T) {
	f, _ := scanTree(t, map[string]string{"package.json": `{
  "dependencies": {"react": "1"},
  "devDependencies": {"vite": "1"},
  "scripts": {"lint": "eslint .", "test": "vitest"},
  "bin": "x.js",
  "prettier": {}
}`})
	wantFacts(t, f, "dep:npm:react", "dep:npm:vite", "script:lint", "script:test",
		"manifest:npm-bin", "config:prettier")
	if !strings.HasPrefix(f.Source("script:lint"), "package.json") {
		t.Errorf("script:lint source = %q", f.Source("script:lint"))
	}
}

func TestScan_GoMod(t *testing.T) {
	f, _ := scanTree(t, map[string]string{"go.mod": `module x

require github.com/spf13/cobra v1.8.0

require (
	github.com/gin-gonic/gin v1.9.0
	golang.org/x/sys v0.1.0 // indirect
)
`})
	wantFacts(t, f, "dep:go:github.com/spf13/cobra", "dep:go:github.com/gin-gonic/gin", "dep:go:golang.org/x/sys")
}

func TestScan_Pyproject(t *testing.T) {
	f, _ := scanTree(t, map[string]string{"pyproject.toml": `[project]
name = "x"
dependencies = ["fastapi>=0.1", "pytest"]

[project.scripts]
x = "x:main"

[tool.ruff]
line-length = 100
`})
	wantFacts(t, f, "dep:py:fastapi", "dep:py:pytest", "manifest:pypi", "manifest:py-scripts", "config:ruff")
}

func TestScan_PyprojectMultiline(t *testing.T) {
	f, _ := scanTree(t, map[string]string{"pyproject.toml": `[project]
dependencies = [
    "Torch[cuda] ~= 2.0",  # comment
    'pandas',
]

[tool.poetry.dependencies]
python = "^3.11"
Django = "5"
`, "requirements.txt": "# deps\nscikit-learn==1.4\n-r other.txt\nnumpy ; python_version > '3'\n"})
	wantFacts(t, f, "dep:py:torch", "dep:py:pandas", "dep:py:django", "dep:py:scikit-learn", "dep:py:numpy")
	assert.Eq(t, f.Has("dep:py:python"), false)
	assert.Eq(t, f.Has("manifest:pypi"), false)
}

func TestScan_Cargo(t *testing.T) {
	f, _ := scanTree(t, map[string]string{"Cargo.toml": `[package]
name = "x"

[dependencies]
axum = "0.7"
clap = { version = "4" }

[dev-dependencies]
insta = "1"

[lib]
path = "src/lib.rs"
`})
	wantFacts(t, f, "dep:cargo:axum", "dep:cargo:clap", "dep:cargo:insta", "manifest:cargo-lib")
	assert.Eq(t, f.Has("manifest:cargo-bin"), false)
	assert.Eq(t, f.Has("dep:cargo:path"), false)
}

func TestScan_CargoBin(t *testing.T) {
	f, _ := scanTree(t, map[string]string{"Cargo.toml": "[package]\nname = \"x\"\n", "src/main.rs": "fn main() {}\n"})
	wantFacts(t, f, "manifest:cargo-bin")
}

func TestScan_ConfigsAndLocks(t *testing.T) {
	f, _ := scanTree(t, map[string]string{
		".prettierrc.json": "{}", "eslint.config.js": "", "ruff.toml": "",
		"yarn.lock": "", ".yarnrc.yml": "", "uv.lock": "", ".mcp.json": "{}",
	})
	wantFacts(t, f, "config:prettier", "config:eslint", "config:ruff",
		"lock:yarn.lock", "file:.yarnrc.yml", "lock:uv.lock", "file:.mcp.json")
}

func TestScan_InvalidPackageJSON(t *testing.T) {
	f, warn := scanTree(t, map[string]string{"package.json": "{"})
	wantFacts(t, f, "file:package.json")
	for _, x := range f.All() {
		if strings.HasPrefix(x.Key, "dep:npm:") {
			t.Errorf("unexpected fact %v", x)
		}
	}
	if len(warn) != 1 || !strings.HasPrefix(warn[0], "package.json: ") {
		t.Errorf("warnings = %q", warn)
	}
}

func TestScan_EnvNeverRead(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		".env": "KEY=1", "secrets/key.txt": "x", "package.json": "{}",
	})
	s := newScanner(root)
	var reads []string
	read := s.read
	s.read = func(abs string) ([]byte, error) {
		reads = append(reads, filepath.ToSlash(abs))
		return read(abs)
	}
	f, _, _ := s.scan()
	wantFacts(t, f, "file:.env", "file:package.json")
	for _, r := range reads {
		if strings.HasSuffix(r, "/.env") || strings.Contains(r, "/secrets/") {
			t.Errorf("read denied path %s", r)
		}
	}
	if !slices.ContainsFunc(reads, func(r string) bool { return strings.HasSuffix(r, "/package.json") }) {
		t.Errorf("package.json not read: %v", reads)
	}
}
