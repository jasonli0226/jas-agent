package scenario

import (
	"slices"
	"strings"
)

// Pick is a type or stack bootstrap chose, with the sources that chose it.
type Pick struct {
	Name     string
	Evidence []string
}

// Stacks is the closed set of stacks bootstrap can name, languages first.
var Stacks = []string{"go", "node", "typescript", "python", "rust",
	"react", "vite", "next", "vue", "svelte", "express", "nestjs", "prisma",
	"fastapi", "django", "tensorflow", "torch", "terraform"}

// signal names a type or stack; any one of its rules picks it. A rule is an
// all-of list of terms: a fact key, "stack:<name>" (a stack already
// picked), or "!<fact key>" (the fact is absent).
type signal struct {
	name  string
	rules [][]string
}

func anyOf(terms ...string) [][]string {
	out := make([][]string, len(terms))
	for i, t := range terms {
		out[i] = []string{t}
	}
	return out
}

var stackSignals = []signal{
	{"go", anyOf("file:go.mod")},
	{"node", anyOf("file:package.json")},
	{"typescript", anyOf("file:tsconfig.json", "dep:npm:typescript")},
	{"python", anyOf("file:pyproject.toml", "file:requirements.txt")},
	{"rust", anyOf("file:Cargo.toml")},
	{"react", anyOf("dep:npm:react")},
	{"vite", anyOf("dep:npm:vite")},
	{"next", anyOf("dep:npm:next")},
	{"vue", anyOf("dep:npm:vue")},
	{"svelte", anyOf("dep:npm:svelte")},
	{"express", anyOf("dep:npm:express")},
	{"nestjs", anyOf("dep:npm:@nestjs/core")},
	{"prisma", anyOf("dep:npm:prisma", "dep:npm:@prisma/client", "file:prisma/schema.prisma")},
	{"fastapi", anyOf("dep:py:fastapi")},
	{"django", anyOf("dep:py:django")},
	{"tensorflow", anyOf("dep:py:tensorflow")},
	{"torch", anyOf("dep:py:torch")},
	{"terraform", anyOf("glob:tf")},
}

// typeSignals follow the order of Types. Layout facts (dir:*) never pick a
// type on their own.
var typeSignals = []signal{
	{"web", anyOf("stack:react", "stack:vite", "stack:next", "stack:vue", "stack:svelte")},
	{"server", anyOf("stack:nestjs", "stack:express", "stack:fastapi", "stack:django",
		"dep:go:github.com/gin-gonic/gin", "dep:go:github.com/labstack/echo/v4",
		"dep:cargo:axum", "dep:cargo:actix-web")},
	{"cli", append([][]string{{"file:go.mod", "dir:cmd"}}, anyOf("dep:go:github.com/spf13/cobra",
		"manifest:npm-bin", "manifest:py-scripts", "dep:cargo:clap")...)},
	{"library", [][]string{{"manifest:npm-exports"}, {"manifest:pypi"}, {"manifest:cargo-lib", "!manifest:cargo-bin"}}},
	{"ml", append(anyOf("stack:tensorflow", "stack:torch", "dep:py:scikit-learn", "dep:py:keras"),
		[]string{"glob:ipynb", "stack:python"})},
	{"infra", anyOf("glob:tf", "file:Chart.yaml", "file:Pulumi.yaml")},
}

// Classify maps facts to types (in Types order) and stacks (in Stacks
// order). With no type found, types is [other]. library is dropped when
// web, server or cli was found.
func Classify(f Facts) (types, stacks []Pick) {
	stacks = pickAll(stackSignals, f, nil)
	types = pickAll(typeSignals, f, stacks)
	app := slices.ContainsFunc(types, func(p Pick) bool {
		return p.Name == "web" || p.Name == "server" || p.Name == "cli"
	})
	if app {
		types = slices.DeleteFunc(types, func(p Pick) bool { return p.Name == "library" })
	}
	slices.SortStableFunc(types, func(a, b Pick) int {
		return slices.Index(Types, a.Name) - slices.Index(Types, b.Name)
	})
	if len(types) == 0 {
		types = []Pick{{Name: "other"}}
	}
	return types, stacks
}

func pickAll(sigs []signal, f Facts, stacks []Pick) []Pick {
	out := []Pick{}
	for _, s := range sigs {
		var ev []string
		matched := false
		for _, rule := range s.rules {
			if e, ok := matchRule(rule, f, stacks); ok {
				matched = true
				ev = appendUnique(ev, e...)
			}
		}
		if matched {
			out = append(out, Pick{Name: s.name, Evidence: ev})
		}
	}
	return out
}

// matchRule reports whether every term holds, and the evidence of the
// positive terms.
func matchRule(rule []string, f Facts, stacks []Pick) ([]string, bool) {
	var ev []string
	for _, term := range rule {
		switch {
		case strings.HasPrefix(term, "!"):
			if f.Has(term[1:]) {
				return nil, false
			}
		case strings.HasPrefix(term, "stack:"):
			i := slices.IndexFunc(stacks, func(p Pick) bool { return p.Name == term[len("stack:"):] })
			if i < 0 {
				return nil, false
			}
			ev = append(ev, stacks[i].Evidence...)
		default:
			if !f.Has(term) {
				return nil, false
			}
			ev = append(ev, f.Source(term))
		}
	}
	return ev, true
}

func appendUnique(dst []string, src ...string) []string {
	for _, s := range src {
		if !slices.Contains(dst, s) {
			dst = append(dst, s)
		}
	}
	return dst
}
