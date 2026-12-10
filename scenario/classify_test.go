package scenario

import (
	"reflect"
	"testing"
)

// factsOf builds Facts whose sources equal their keys.
func factsOf(keys ...string) Facts {
	var f Facts
	for _, k := range keys {
		f.add(k, k)
	}
	return f
}

// factsWith builds Facts with explicit sources, in key order of pairs.
func factsWith(pairs ...string) Facts {
	var f Facts
	for i := 0; i+1 < len(pairs); i += 2 {
		f.add(pairs[i], pairs[i+1])
	}
	return f
}

func names(ps []Pick) []string {
	out := []string{}
	for _, p := range ps {
		out = append(out, p.Name)
	}
	return out
}

func TestClassify(t *testing.T) {
	cases := []struct {
		name          string
		facts         Facts
		types, stacks []string
	}{
		{"go cli", factsOf("file:go.mod", "dir:cmd"), []string{"cli"}, []string{"go"}},
		{"dirs alone", factsOf("dir:cmd", "dir:data", "dir:app"), []string{"other"}, []string{}},
		{"react ts", factsOf("file:package.json", "file:tsconfig.json", "dep:npm:react", "dep:npm:vite"),
			[]string{"web"}, []string{"node", "typescript", "react", "vite"}},
		{"nest prisma", factsOf("file:package.json", "dep:npm:@nestjs/core", "dep:npm:prisma"),
			[]string{"server"}, []string{"node", "nestjs", "prisma"}},
		{"library alone", factsOf("file:package.json", "manifest:npm-exports"), []string{"library"}, []string{"node"}},
		{"library loses to web", factsOf("file:package.json", "manifest:npm-exports", "dep:npm:react"),
			[]string{"web"}, []string{"node", "react"}},
		{"library loses to ml", factsOf("file:pyproject.toml", "manifest:pypi", "dep:py:torch"),
			[]string{"ml"}, []string{"python", "torch"}},
		{"library loses to infra", factsOf("file:package.json", "manifest:npm-exports", "glob:tf"),
			[]string{"infra"}, []string{"node", "terraform"}},
		{"cargo lib with bin", factsOf("file:Cargo.toml", "manifest:cargo-lib", "manifest:cargo-bin"),
			[]string{"other"}, []string{"rust"}},
		{"cargo lib", factsOf("file:Cargo.toml", "manifest:cargo-lib"), []string{"library"}, []string{"rust"}},
		{"rust server cli", factsOf("file:Cargo.toml", "dep:cargo:axum", "dep:cargo:clap"),
			[]string{"server", "cli"}, []string{"rust"}},
		{"python ml", factsOf("file:pyproject.toml", "dep:py:torch", "glob:ipynb"), []string{"ml"}, []string{"python", "torch"}},
		{"notebook without python", factsOf("glob:ipynb"), []string{"other"}, []string{}},
		{"notebook with python", factsOf("file:requirements.txt", "glob:ipynb"), []string{"ml"}, []string{"python"}},
		{"terraform", factsOf("glob:tf"), []string{"infra"}, []string{"terraform"}},
		{"helm", factsOf("file:Chart.yaml"), []string{"infra"}, []string{}},
		{"go gin", factsOf("file:go.mod", "dep:go:github.com/gin-gonic/gin"), []string{"server"}, []string{"go"}},
		{"ts via dep", factsOf("file:package.json", "dep:npm:typescript"), []string{"other"}, []string{"node", "typescript"}},
		{"prisma schema", factsOf("file:prisma/schema.prisma"), []string{"other"}, []string{"prisma"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			types, stacks := Classify(c.facts)
			if got := names(types); !reflect.DeepEqual(got, c.types) {
				t.Errorf("types = %v, want %v", got, c.types)
			}
			if got := names(stacks); !reflect.DeepEqual(got, c.stacks) {
				t.Errorf("stacks = %v, want %v", got, c.stacks)
			}
		})
	}
}

func TestClassify_Evidence(t *testing.T) {
	types, stacks := Classify(factsWith("file:go.mod", "go.mod", "dir:cmd", "cmd", "dep:go:github.com/spf13/cobra", "go.mod"))
	if got, want := types[0].Evidence, []string{"go.mod", "cmd"}; !reflect.DeepEqual(got, want) {
		t.Errorf("cli evidence = %v, want %v", got, want)
	}
	if got, want := stacks[0].Evidence, []string{"go.mod"}; !reflect.DeepEqual(got, want) {
		t.Errorf("go evidence = %v, want %v", got, want)
	}
}

func TestClassify_TypeFromStackEvidence(t *testing.T) {
	types, _ := Classify(factsWith("file:package.json", "package.json", "dep:npm:react", "package.json:4"))
	if got, want := types[0].Evidence, []string{"package.json:4"}; !reflect.DeepEqual(got, want) {
		t.Errorf("web evidence = %v, want %v", got, want)
	}
}
