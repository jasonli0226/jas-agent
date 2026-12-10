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
			{Generated{"package-lock.json", "npm install --package-lock-only --no-audit --no-fund"}, []string{"lock:package-lock.json"}}}},
		{"yarn berry", factsOf("lock:yarn.lock", "file:.yarnrc.yml"), []sourced[Generated]{
			{Generated{"yarn.lock", "yarn install --mode=update-lockfile"}, []string{"lock:yarn.lock", "file:.yarnrc.yml"}}}},
		{"yarn classic", factsOf("lock:yarn.lock"), []sourced[Generated]{
			{Generated{"yarn.lock", "yarn install --ignore-scripts --non-interactive"}, []string{"lock:yarn.lock"}}}},
		{"pnpm", factsOf("lock:pnpm-lock.yaml"), []sourced[Generated]{
			{Generated{"pnpm-lock.yaml", "pnpm install --lockfile-only"}, []string{"lock:pnpm-lock.yaml"}}}},
		{"cargo", factsOf("lock:Cargo.lock"), []sourced[Generated]{
			{Generated{"Cargo.lock", "cargo update --workspace"}, []string{"lock:Cargo.lock"}}}},
		{"uv", factsOf("lock:uv.lock"), []sourced[Generated]{
			{Generated{"uv.lock", "uv lock"}, []string{"lock:uv.lock"}}}},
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
