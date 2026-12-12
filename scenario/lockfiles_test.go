package scenario

import (
	"reflect"
	"testing"
)

func TestLockfiles(t *testing.T) {
	cases := []struct {
		name  string
		facts Facts
		want  []sourced[Generated]
	}{
		{"npm", factsOf("lock:package-lock.json"), []sourced[Generated]{
			{Value: Generated{"package-lock.json", "npm install --package-lock-only --no-audit --no-fund"}, Evidence: []string{"lock:package-lock.json"}}}},
		{"yarn berry", factsOf("lock:yarn.lock", "file:.yarnrc.yml"), []sourced[Generated]{
			{Value: Generated{"yarn.lock", "yarn install --mode=update-lockfile"}, Evidence: []string{"lock:yarn.lock", "file:.yarnrc.yml"}}}},
		{"yarn classic", factsOf("lock:yarn.lock"), []sourced[Generated]{
			{Value: Generated{"yarn.lock", "yarn install --ignore-scripts --non-interactive"}, Evidence: []string{"lock:yarn.lock"}}}},
		{"pnpm", factsOf("lock:pnpm-lock.yaml"), []sourced[Generated]{
			{Value: Generated{"pnpm-lock.yaml", "pnpm install --lockfile-only"}, Evidence: []string{"lock:pnpm-lock.yaml"}}}},
		{"cargo", factsOf("lock:Cargo.lock"), []sourced[Generated]{
			{Value: Generated{"Cargo.lock", "cargo update --workspace"}, Evidence: []string{"lock:Cargo.lock"}}}},
		{"uv", factsOf("lock:uv.lock"), []sourced[Generated]{
			{Value: Generated{"uv.lock", "uv lock"}, Evidence: []string{"lock:uv.lock"}}}},
		{"package.json without lock", factsOf("file:package.json"), nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := lockfiles(c.facts); !reflect.DeepEqual(got, c.want) {
				t.Errorf("lockfiles = %v, want %v", got, c.want)
			}
		})
	}
}
