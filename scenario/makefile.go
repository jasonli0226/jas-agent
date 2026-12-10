package scenario

import (
	"bufio"
	"bytes"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

// makeName is a plain target name: no variables, no patterns.
var makeName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_./-]*$`)

// makeTargets returns the Makefile's plain targets and their 1-based lines.
// A target is a column-0 "name:" rule outside any conditional or define
// block; dot-targets (.PHONY), pattern rules, double-colon rules,
// assignments (even with a ':' in the value) and recipe lines are not
// targets, so a name that only appears in .PHONY is never one.
func makeTargets(src []byte) map[string]int {
	out := map[string]int{}
	depth, defines := 0, 0
	sc := bufio.NewScanner(bytes.NewReader(src))
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimRight(sc.Text(), "\r")
		if line == "" || line[0] == '\t' || line[0] == ' ' || line[0] == '#' {
			continue
		}
		word := strings.Fields(line)[0]
		if word == "override" || word == "export" {
			if f := strings.Fields(line); len(f) > 1 {
				word = f[1]
			}
		}
		switch word {
		case "define":
			defines++
			continue
		case "endef":
			if defines > 0 {
				defines--
			}
			continue
		}
		if defines > 0 {
			continue
		}
		switch word {
		case "ifeq", "ifneq", "ifdef", "ifndef":
			depth++
			continue
		case "endif":
			if depth > 0 {
				depth--
			}
			continue
		}
		if depth > 0 {
			continue
		}
		head, rest, ok := strings.Cut(line, ":")
		if !ok || strings.Contains(head, "=") || strings.HasPrefix(rest, ":") || strings.HasPrefix(rest, "=") {
			continue
		}
		for _, name := range strings.Fields(head) {
			if makeName.MatchString(name) && !strings.HasPrefix(name, ".") {
				out[name] = n
			}
		}
	}
	return out
}

func (s *scanner) scanMakefile() {
	const p = "Makefile"
	b, ok := s.readFile(p)
	if !ok {
		return
	}
	targets := makeTargets(b)
	for _, name := range slices.Sorted(maps.Keys(targets)) {
		s.facts.add("make:"+name, fmt.Sprintf("%s:%d", p, targets[name]))
	}
}
