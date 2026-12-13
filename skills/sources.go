package skills

import (
	"path/filepath"
)

// ProjectSources lists the project skills directories, confined to root, in
// each folder from start up to root, nearest first so a subfolder's skill
// wins a name clash: .agents/skills (the cross-agent location pi and
// opencode share), then .claude/skills (where existing Claude Code skills
// live). A start outside root scans root only.
func ProjectSources(root, start string) []Source {
	confine := resolved(root)
	var out []Source
	for _, dir := range foldersUp(confine, resolved(start)) {
		out = append(out,
			Source{Dir: filepath.Join(dir, ".agents", "skills"), Scope: Project, Confine: confine},
			Source{Dir: filepath.Join(dir, ".claude", "skills"), Scope: Project, Confine: confine})
	}
	return out
}

// TrustDir is the folder the project trust decision is recorded under for a
// session started in start: the deepest folder below root whose skills
// directories gave one of found, else root. Every start below that folder
// discovers the same project skills, so they share one recorded decision,
// while root keeps its own.
func TrustDir(root, start string, found []Skill) string {
	confine := resolved(root)
	for _, dir := range foldersUp(confine, resolved(start)) {
		if dir == confine {
			break
		}
		agents := resolved(filepath.Join(dir, ".agents", "skills"))
		claude := resolved(filepath.Join(dir, ".claude", "skills"))
		for _, s := range found {
			if within(agents, s.Dir) || within(claude, s.Dir) {
				return rootRelative(root, confine, dir)
			}
		}
	}
	return root
}

// rootRelative re-bases dir, a path under the resolved confine, onto root as
// given, so trust keys keep root's spelling whether or not a subfolder
// matched (a symlinked root would otherwise key one repo two ways).
func rootRelative(root, confine, dir string) string {
	rel, err := filepath.Rel(confine, dir)
	if err != nil {
		return dir
	}
	return filepath.Join(root, rel)
}

// foldersUp lists start and each parent up to and including root, or just
// root when start is not inside it.
func foldersUp(root, start string) []string {
	if !within(root, start) {
		return []string{root}
	}
	var out []string
	for dir := start; ; dir = filepath.Dir(dir) {
		out = append(out, dir)
		if dir == root {
			return out
		}
	}
}

func resolved(path string) string {
	if r, err := filepath.EvalSymlinks(path); err == nil {
		return r
	}
	return path
}

// ProfileSources lists the active profile's skills directory, the only
// user-level place skills are read from besides the built-in manual. A skill
// resolving outside jasHome is warned about; an empty jasHome disables that
// check.
func ProfileSources(profileSkills, jasHome string) []Source {
	realHome := jasHome
	if r, err := filepath.EvalSymlinks(jasHome); err == nil && jasHome != "" {
		realHome = r
	}
	return []Source{{Dir: profileSkills, Scope: User, WarnOutside: realHome}}
}

// BuiltinSources lists jas's built-in manual skills directory. Put it after
// the profile and project sources so a same-named skill overrides it. An
// empty dir contributes nothing.
func BuiltinSources(manualDir string) []Source {
	if manualDir == "" {
		return nil
	}
	return []Source{{Dir: manualDir, Scope: User}}
}
