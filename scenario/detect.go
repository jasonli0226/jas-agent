package scenario

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/internal/fsread"
)

// Fact is one thing jas bootstrap found in a repo. Source is the
// repo-relative slash path that proves it, optionally with ":<line>".
type Fact struct{ Key, Source string }

// Facts is an ordered set of facts, unique by key; the first source wins.
type Facts struct {
	list []Fact
	idx  map[string]int
}

// Has reports whether key was found.
func (f Facts) Has(key string) bool { _, ok := f.idx[key]; return ok }

// Source is the source of key, or "" when it was not found.
func (f Facts) Source(key string) string {
	if i, ok := f.idx[key]; ok {
		return f.list[i].Source
	}
	return ""
}

// All returns the facts in the order they were found.
func (f Facts) All() []Fact { return append([]Fact(nil), f.list...) }

func (f *Facts) add(key, source string) {
	if f.idx == nil {
		f.idx = map[string]int{}
	}
	if _, ok := f.idx[key]; ok {
		return
	}
	f.idx[key] = len(f.list)
	f.list = append(f.list, Fact{key, source})
}

// Root marker files and directories bootstrap looks for (repo-relative).
var (
	markerFiles = []string{"go.mod", "package.json", "tsconfig.json", "pyproject.toml",
		"requirements.txt", "Cargo.toml", "Makefile", "Chart.yaml", "Pulumi.yaml",
		"index.html", "prisma/schema.prisma", ".mcp.json", ".env", ".yarnrc.yml"}
	markerDirs = []string{"cmd", "app", "pages", "src", "migrations", "prisma/migrations",
		"data", "data/raw", "experiments", "models", "dist", "build", "target"}
	lockFiles = []string{"package-lock.json", "yarn.lock", "pnpm-lock.yaml", "Cargo.lock", "uv.lock"}
	// configGlobs maps a tool to the root files that configure it.
	configGlobs = map[string][]string{
		"prettier": {".prettierrc", ".prettierrc.*", "prettier.config.*"},
		"eslint":   {".eslintrc", ".eslintrc.*", "eslint.config.*"},
		"ruff":     {"ruff.toml", ".ruff.toml"},
	}
)

// scanner reads a repo for facts. read and deny are fields so tests can
// watch what is opened.
type scanner struct {
	root  string
	deny  func(abs string) bool
	read  func(abs string) ([]byte, error)
	facts Facts
	warn  []string
}

func newScanner(root string) *scanner {
	return &scanner{
		root: root,
		deny: core.ExecPolicy{Root: root}.DenyMatcher(),
		read: func(abs string) ([]byte, error) { return fsread.ReadRegular(abs, MaxFileBytes) },
	}
}

// Scan collects the facts bootstrap drafts a scenario from. It reads files
// only, never runs anything, and never opens a path the deny floor matches.
// The error is non-nil only when root cannot be read.
func Scan(root string) (Facts, []string, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return Facts{}, nil, err
	}
	if r, err := filepath.EvalSymlinks(abs); err == nil {
		abs = r
	}
	if _, err := os.ReadDir(abs); err != nil {
		return Facts{}, nil, err
	}
	return newScanner(abs).scan()
}

func (s *scanner) scan() (Facts, []string, error) {
	for _, p := range markerFiles {
		if s.isFile(p) {
			s.facts.add("file:"+p, p)
		}
	}
	for _, p := range markerDirs {
		if s.isDir(p) {
			s.facts.add("dir:"+p, p)
		}
	}
	for _, p := range lockFiles {
		if s.isFile(p) {
			s.facts.add("lock:"+p, p)
		}
	}
	s.scanConfigs()
	s.scanMakefile()
	s.scanExts()
	s.scanPackageJSON()
	s.scanGoMod()
	s.scanRequirements()
	s.scanPyproject()
	s.scanCargo()
	return s.facts, s.warn, nil
}

func (s *scanner) abs(rel string) string { return filepath.Join(s.root, filepath.FromSlash(rel)) }

func (s *scanner) lstat(rel string) (os.FileInfo, bool) {
	fi, err := os.Lstat(s.abs(rel))
	return fi, err == nil
}

// isFile reports whether rel is a regular file, or a symlink to one. A FIFO
// or device never counts: reading one could block the scan forever.
func (s *scanner) isFile(rel string) bool {
	fi, ok := s.lstat(rel)
	if ok && fi.Mode()&os.ModeSymlink != 0 {
		fi, err := os.Stat(s.abs(rel))
		return err == nil && fi.Mode().IsRegular()
	}
	return ok && fi.Mode().IsRegular()
}

func (s *scanner) isDir(rel string) bool {
	fi, ok := s.lstat(rel)
	return ok && fi.IsDir()
}

// readFile reads a repo file unless policy refuses it. ok is false when the
// file is missing or refused; a refused file is never opened.
func (s *scanner) readFile(rel string) ([]byte, bool) {
	abs := s.abs(rel)
	if s.deny(abs) || !s.isFile(rel) {
		return nil, false
	}
	if s.isSymlink(rel) && !s.insideRoot(abs) {
		return nil, false
	}
	b, err := s.read(abs)
	if err != nil {
		s.warnf("%s: %v, skipped", rel, err)
		return nil, false
	}
	return b, true
}

func (s *scanner) warnf(format string, a ...any) { s.warn = append(s.warn, fmt.Sprintf(format, a...)) }

func (s *scanner) scanConfigs() {
	for _, tool := range []string{"prettier", "eslint", "ruff"} {
		for _, g := range configGlobs[tool] {
			m, _ := filepath.Glob(filepath.Join(s.root, g))
			if len(m) > 0 {
				s.facts.add("config:"+tool, filepath.Base(m[0]))
				break
			}
		}
	}
}

func (s *scanner) scanPackageJSON() {
	const p = "package.json"
	b, ok := s.readFile(p)
	if !ok {
		return
	}
	var pkg struct {
		Dependencies    map[string]any  `json:"dependencies"`
		DevDependencies map[string]any  `json:"devDependencies"`
		Scripts         map[string]any  `json:"scripts"`
		Bin             json.RawMessage `json:"bin"`
		Exports         json.RawMessage `json:"exports"`
		Prettier        json.RawMessage `json:"prettier"`
	}
	if err := json.Unmarshal(b, &pkg); err != nil {
		s.warnf("%s: invalid JSON, skipped", p)
		return
	}
	for _, deps := range []map[string]any{pkg.Dependencies, pkg.DevDependencies} {
		for _, name := range sortedKeys(deps) {
			s.facts.add("dep:npm:"+name, p)
		}
	}
	for _, name := range sortedKeys(pkg.Scripts) {
		s.facts.add("script:"+name, p+":"+lineOf(b, `"`+name+`"`))
	}
	if len(pkg.Bin) > 0 {
		s.facts.add("manifest:npm-bin", p)
	}
	if len(pkg.Exports) > 0 {
		s.facts.add("manifest:npm-exports", p)
	}
	if len(pkg.Prettier) > 0 {
		s.facts.add("config:prettier", p)
	}
}

func (s *scanner) scanGoMod() {
	const p = "go.mod"
	b, ok := s.readFile(p)
	if !ok {
		return
	}
	inBlock := false
	eachLine(b, func(line string) {
		line = stripComment(line, "//")
		switch {
		case line == "require (":
			inBlock = true
		case inBlock && line == ")":
			inBlock = false
		case inBlock:
			if f := strings.Fields(line); len(f) > 0 {
				s.facts.add("dep:go:"+f[0], p)
			}
		case strings.HasPrefix(line, "require "):
			if f := strings.Fields(line); len(f) > 1 && f[1] != "(" {
				s.facts.add("dep:go:"+f[1], p)
			}
		}
	})
}

func (s *scanner) scanRequirements() {
	const p = "requirements.txt"
	b, ok := s.readFile(p)
	if !ok {
		return
	}
	eachLine(b, func(line string) {
		line = stripComment(line, "#")
		if line == "" || strings.HasPrefix(line, "-") {
			return
		}
		if name := pyName(line); name != "" {
			s.facts.add("dep:py:"+name, p)
		}
	})
}

func (s *scanner) scanPyproject() {
	const p = "pyproject.toml"
	b, ok := s.readFile(p)
	if !ok {
		return
	}
	section, inDeps := "", false
	eachLine(b, func(line string) {
		line = stripComment(line, "#")
		if line == "" {
			return
		}
		if h, ok := tomlHeader(line); ok {
			section, inDeps = h, false
			switch {
			case h == "project.scripts":
				s.facts.add("manifest:py-scripts", p)
			case h == "tool.ruff" || strings.HasPrefix(h, "tool.ruff."):
				s.facts.add("config:ruff", p)
			}
			return
		}
		key, val, isKV := tomlKV(line)
		switch {
		case inDeps:
			s.addPyStrings(line, p)
			inDeps = !closesArray(line)
		case section == "project" && isKV && key == "name":
			s.facts.add("manifest:pypi", p)
		case section == "project" && isKV && key == "dependencies":
			s.addPyStrings(val, p)
			inDeps = !closesArray(val)
		case section == "tool.poetry.dependencies" && isKV && key != "python":
			s.facts.add("dep:py:"+strings.ToLower(key), p)
		}
	})
}

// addPyStrings adds a dep:py fact for every quoted requirement in text.
func (s *scanner) addPyStrings(text, src string) {
	for _, q := range quoted(text) {
		if name := pyName(q); name != "" {
			s.facts.add("dep:py:"+name, src)
		}
	}
}

func (s *scanner) scanCargo() {
	const p = "Cargo.toml"
	b, ok := s.readFile(p)
	if !ok {
		return
	}
	section := ""
	eachLine(b, func(line string) {
		line = stripComment(line, "#")
		if line == "" {
			return
		}
		if strings.HasPrefix(line, "[[bin]]") {
			s.facts.add("manifest:cargo-bin", p)
			section = "bin"
			return
		}
		if h, ok := tomlHeader(line); ok {
			section = h
			if h == "lib" {
				s.facts.add("manifest:cargo-lib", p)
			}
			return
		}
		if section != "dependencies" && section != "dev-dependencies" {
			return
		}
		if key, _, ok := tomlKV(line); ok {
			s.facts.add("dep:cargo:"+key, p)
		}
	})
	if s.isFile("src/main.rs") {
		s.facts.add("manifest:cargo-bin", "src/main.rs")
	}
}

// eachLine calls fn with every line of b, trimmed.
func eachLine(b []byte, fn func(string)) {
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		fn(strings.TrimSpace(sc.Text()))
	}
}

// stripComment drops text from the first marker outside quotes.
func stripComment(line, marker string) string {
	var q byte
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case q != 0:
			if c == q {
				q = 0
			}
		case c == '"' || c == '\'':
			q = c
		case strings.HasPrefix(line[i:], marker):
			return strings.TrimSpace(line[:i])
		}
	}
	return strings.TrimSpace(line)
}

// tomlHeader returns the name of a [table] header line.
func tomlHeader(line string) (string, bool) {
	if !strings.HasPrefix(line, "[") || strings.HasPrefix(line, "[[") || !strings.HasSuffix(line, "]") {
		return "", false
	}
	return strings.TrimSpace(line[1 : len(line)-1]), true
}

// tomlKV splits a key = value line; quoted keys are unquoted.
func tomlKV(line string) (key, val string, ok bool) {
	k, v, found := strings.Cut(line, "=")
	if !found {
		return "", "", false
	}
	key = strings.Trim(strings.TrimSpace(k), `"'`)
	return key, strings.TrimSpace(v), key != ""
}

// closesArray reports whether text has a ']' outside quoted strings.
func closesArray(text string) bool {
	var q byte
	for i := 0; i < len(text); i++ {
		c := text[i]
		switch {
		case q != 0:
			if c == q {
				q = 0
			}
		case c == '"' || c == '\'':
			q = c
		case c == ']':
			return true
		}
	}
	return false
}

// quoted returns the single- or double-quoted strings in text.
func quoted(text string) []string {
	var out []string
	for i := 0; i < len(text); i++ {
		c := text[i]
		if c != '"' && c != '\'' {
			continue
		}
		end := strings.IndexByte(text[i+1:], c)
		if end < 0 {
			break
		}
		out = append(out, text[i+1:i+1+end])
		i += end + 1
	}
	return out
}

// pyName is the lower-cased distribution name of a requirement string.
func pyName(req string) string {
	req = strings.TrimSpace(req)
	if i := strings.IndexAny(req, "<>=!~[; @("); i >= 0 {
		req = req[:i]
	}
	return strings.ToLower(strings.TrimSpace(req))
}

// lineOf is the 1-based line of the first occurrence of needle in b, as text.
func lineOf(b []byte, needle string) string {
	i := bytes.Index(b, []byte(needle))
	if i < 0 {
		return "1"
	}
	return fmt.Sprint(bytes.Count(b[:i], []byte("\n")) + 1)
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
