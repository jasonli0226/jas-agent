package scenario

// sourced is a drafted value and the sources that justify it.
type sourced[T any] struct {
	Value    T
	Evidence []string
	Model    bool // proposed by the study model; Evidence is the model's
}

// lockfileRegen maps a root lockfile to the command that regenerates it.
// yarn.lock depends on Berry vs
// classic and is handled in lockfiles.
var lockfileRegen = []Generated{
	{"package-lock.json", "npm install --package-lock-only --no-audit --no-fund"},
	{"yarn.lock", ""},
	{"pnpm-lock.yaml", "pnpm install --lockfile-only"},
	{"Cargo.lock", "cargo update --workspace"},
	{"uv.lock", "uv lock"},
}

const (
	yarnBerryRegen   = "yarn install --mode=update-lockfile"
	yarnClassicRegen = "yarn install --ignore-scripts --non-interactive"
)

// lockfiles proposes a generated entry for each root lockfile found. A
// package.json without a lockfile gets none: the file does not exist.
func lockfiles(f Facts) []sourced[Generated] {
	var out []sourced[Generated]
	for _, g := range lockfileRegen {
		key := "lock:" + g.Path
		if !f.Has(key) {
			continue
		}
		ev := []string{f.Source(key)}
		if g.Path == "yarn.lock" {
			g.Regenerate = yarnClassicRegen
			if f.Has("file:.yarnrc.yml") {
				g.Regenerate = yarnBerryRegen
				ev = append(ev, f.Source("file:.yarnrc.yml"))
			}
		}
		out = append(out, sourced[Generated]{Value: g, Evidence: ev})
	}
	return out
}
