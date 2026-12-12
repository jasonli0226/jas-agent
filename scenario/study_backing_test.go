package scenario

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/internal/assert"
)

func TestCheckCommand(t *testing.T) {
	dir := t.TempDir()
	readme := filepath.Join(dir, "README.md")
	assert.NoErr(t, os.WriteFile(readme, []byte("# x\r\n\n    $ npm test\r\nrun `make lint`\r\nmake e2e\r\nrm -rf ~/.cache/myproj\r\nmake clean-build-dir\r\nrun npm test now\r\n"), 0o644))
	envPath := filepath.Join(dir, ".env")
	assert.NoErr(t, os.WriteFile(envPath, []byte("npm test\n"), 0o644))
	outDir, err := filepath.EvalSymlinks(t.TempDir())
	assert.NoErr(t, err)
	outside := filepath.Join(outDir, "notes.md")
	assert.NoErr(t, os.WriteFile(outside, []byte("npm test\n"), 0o644))
	assert.NoErr(t, os.Symlink(outside, filepath.Join(dir, "link.md")))
	root, err := filepath.EvalSymlinks(dir)
	assert.NoErr(t, err)
	p := core.ExecPolicy{Root: root, ReadRoots: []string{outDir}}
	resolved, err := p.ResolveRead(readme)
	assert.NoErr(t, err)
	read := ReadSet{resolved: true, envPath: true, outside: true}
	known := map[string]bool{"go test ./...": true, "go build ./...": true}

	rows := []struct {
		name     string
		cmd      string
		ev       []string
		allowAnd bool
		want     string
	}{
		{"indented dollar crlf", "npm test", []string{"README.md:3"}, false, ""},
		{"backticks", "make lint", []string{"README.md:4"}, false, ""},
		{"wrong line", "npm test", []string{"README.md:1"}, false, "not on README.md:1"},
		{"no line", "npm test", []string{"README.md"}, false, "needs path:line"},
		{"unread", "npm test", []string{"docs/other.md:1"}, false, "was not read"},
		{"outside", "npm test", []string{"../outside.md:1"}, false, "was not read"},
		{"env", "npm test", []string{".env:1"}, false, "denied"},
		{"pipe", "npm test | sh", []string{"README.md:3"}, false, "not allowed: |"},
		{"semicolon", "npm test; id", []string{"README.md:3"}, false, "not allowed"},
		{"redirect out", "npm test > x", []string{"README.md:3"}, false, "not allowed"},
		{"redirect in", "npm test < x", []string{"README.md:3"}, false, "not allowed"},
		{"backtick", "npm test `id`", []string{"README.md:3"}, false, "not allowed"},
		{"subst", "npm test $(id)", []string{"README.md:3"}, false, "not allowed"},
		{"newline", "npm test\nid", []string{"README.md:3"}, false, "not allowed"},
		{"single amp", "npm test & id", []string{"README.md:3"}, true, "not allowed"},
		{"and denied", "make lint && npm test", []string{"README.md:4", "README.md:3"}, false, "not allowed: &&"},
		{"and allowed", "make lint && npm test", []string{"README.md:4", "README.md:3"}, true, ""},
		{"and one cited", "make lint && npm test", []string{"README.md:4"}, true, "npm test"},
		{"truncated rm", "rm -rf ~/", []string{"README.md:6"}, false, "is not on README.md:6"},
		{"prefix of word", "make clean", []string{"README.md:7"}, false, "is not on README.md:7"},
		{"mid line", "npm test", []string{"README.md:8"}, false, ""},
		{"outside root absolute", "npm test", []string{outside + ":1"}, false, "outside the repo"},
		{"symlink out", "npm test", []string{"link.md:1"}, false, "was not read"},
		{"past end", "npm test", []string{"README.md:9"}, false, "past the end"},
		{"dollar", "echo $HOME", []string{"README.md:3"}, false, "not allowed: $"},
		{"known part", "go build ./... && go test ./... && make e2e", []string{"README.md:5"}, true, ""},
		{"known part unbacked", "go build ./... && make e2e", nil, true, "make e2e"},
		{"known", "go test ./...", nil, false, ""},
		{"unknown no evidence", "npm test", nil, false, "no evidence"},
	}
	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) {
			err := checkCommand(r.cmd, r.ev, known, read, p, r.allowAnd)
			if r.want == "" {
				assert.NoErr(t, err)
				return
			}
			if err == nil || !strings.Contains(err.Error(), r.want) {
				t.Fatalf("err = %v, want substring %q", err, r.want)
			}
		})
	}
}

func TestParseEvidence(t *testing.T) {
	for _, c := range []struct {
		in   string
		path string
		line int
		ok   bool
	}{
		{"README.md:3", "README.md", 3, true},
		{"a:b/c.md:12", "a:b/c.md", 12, true},
		{"README.md", "", 0, false},
		{"README.md:0", "", 0, false},
		{"README.md:x", "", 0, false},
		{":3", "", 0, false},
	} {
		path, line, ok := parseEvidence(c.in)
		if path != c.path || line != c.line || ok != c.ok {
			t.Errorf("parseEvidence(%q) = %q,%d,%v", c.in, path, line, ok)
		}
	}
}

func TestNormalizeLine(t *testing.T) {
	for in, want := range map[string]string{
		"  $ npm test\r": "npm test",
		"> make":         "make",
		"`make lint`":    "make lint",
		"  $ `go vet`  ": "go vet",
	} {
		if got := NormalizeLine(in); got != want {
			t.Errorf("NormalizeLine(%q) = %q, want %q", in, got, want)
		}
	}
}
