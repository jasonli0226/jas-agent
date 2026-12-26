package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jasonli0226/jas-agent/internal/gitx"
	"github.com/jasonli0226/jas-agent/settings"
)

// skillMarker sits in each skill `jas skill install <source>` copied into a
// profile. Re-installs and removes touch only directories that carry it, so a
// skill written by hand is never replaced or deleted. Discovery skips hidden
// files, so the marker is not part of the skill.
const skillMarker = ".jas-source"

const maxSkillNameLen = 64

var skillNameRE = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

type skillSourceRecord struct {
	Source    string    `json:"source"`
	Commit    string    `json:"commit,omitempty"`
	Path      string    `json:"path"` // the skill's folder within the source
	Installed time.Time `json:"installed"`
}

type packArgs struct {
	source  string
	names   []string // install: --skill filter; remove: the skills to remove
	profile string
}

// parsePackArgs reads `install <source>` / `remove <name>...` arguments with
// --profile and --skill (comma list, repeatable) anywhere among them.
func parsePackArgs(args []string, allowSkill bool) (packArgs, []string, error) {
	var a packArgs
	var pos []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		name, val, hasVal := strings.Cut(arg, "=")
		switch name {
		case "--profile", "-profile", "--skill", "-skill":
			if name == "--skill" || name == "-skill" {
				if !allowSkill {
					return a, nil, fmt.Errorf("--skill applies to install only")
				}
			}
			if !hasVal {
				if i+1 >= len(args) {
					return a, nil, fmt.Errorf("%s needs a value", name)
				}
				i++
				val = args[i]
			}
			if strings.TrimLeft(name, "-") == "profile" {
				a.profile = val
				continue
			}
			for _, n := range strings.Split(val, ",") {
				if n = strings.TrimSpace(n); n != "" {
					a.names = append(a.names, n)
				}
			}
		default:
			if strings.HasPrefix(arg, "-") {
				return a, nil, fmt.Errorf("unknown flag %s", arg)
			}
			pos = append(pos, arg)
		}
	}
	return a, pos, nil
}

// packProfileSkills resolves --profile (default: the active profile) to its
// skills/ folder. The profile must exist; install never creates one.
func packProfileSkills(home, profile string) (string, error) {
	if profile == "" {
		name, err := activeProfileName(home)
		if err != nil {
			return "", err
		}
		profile = name
	}
	if err := settings.ValidProfileName(profile); err != nil {
		return "", err
	}
	dir := settings.ProfileDir(home, profile)
	if profile == settings.DefaultProfile {
		settings.EnsureDefaultProfile(home)
	}
	if !dirExists(dir) {
		return "", fmt.Errorf("no profile %q (create it with: jas profile new %s)", profile, profile)
	}
	return filepath.Join(dir, "skills"), nil
}

func skillPackInstall(a packArgs) error {
	home, err := settingsHome()
	if err != nil {
		return err
	}
	dest, err := packProfileSkills(home, a.profile)
	if err != nil {
		return err
	}
	root, rec, cleanup, err := fetchSkillSource(a.source)
	if err != nil {
		return err
	}
	defer cleanup()
	found, err := findPackSkills(root, rec.Source)
	if err != nil {
		return err
	}
	if len(a.names) > 0 {
		found, err = pickPackSkills(found, a.names)
		if err != nil {
			return err
		}
	}
	if err := validPackNames(found); err != nil {
		return err
	}
	// Every target is checked before any copy, so a refusal installs nothing.
	for _, s := range found {
		if err := checkPackTarget(filepath.Join(dest, s.name)); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return err
	}
	for _, s := range found {
		r := rec
		r.Path = s.rel
		r.Installed = time.Now().UTC()
		if err := installPackSkill(s.dir, filepath.Join(dest, s.name), r); err != nil {
			return err
		}
	}
	return nil
}

// fetchSkillSource returns a local directory holding the source: the path
// itself, or a shallow clone of a git URL in a temp directory.
func fetchSkillSource(src string) (root string, rec skillSourceRecord, cleanup func(), err error) {
	cleanup = func() {}
	if info, statErr := os.Stat(src); statErr == nil {
		if !info.IsDir() {
			return "", rec, cleanup, fmt.Errorf("%s is not a directory", src)
		}
		abs, err := filepath.Abs(src)
		if err != nil {
			return "", rec, cleanup, err
		}
		return abs, skillSourceRecord{Source: abs}, cleanup, nil
	}
	tmp, err := os.MkdirTemp("", "jas-skill-*")
	if err != nil {
		return "", rec, cleanup, err
	}
	cleanup = func() { _ = os.RemoveAll(tmp) }
	dir := filepath.Join(tmp, "src")
	// ext:: runs an arbitrary command; never allow it for a URL from a README.
	clone := gitx.ReadOnly(context.Background(), tmp, "-c", "protocol.ext.allow=never", "clone", "--depth", "1", "--quiet", "--", src, dir)
	clone.Stdout, clone.Stderr = os.Stderr, os.Stderr
	if err := clone.Run(); err != nil {
		cleanup()
		return "", rec, func() {}, fmt.Errorf("%s is not a directory, and git clone failed: %w", src, err)
	}
	rec = skillSourceRecord{Source: src}
	if out, err := gitx.ReadOnly(context.Background(), dir, "rev-parse", "HEAD").Output(); err == nil {
		rec.Commit = strings.TrimSpace(string(out))
	}
	return dir, rec, cleanup, nil
}

type packSkill struct {
	name, dir, rel string
}

// findPackSkills lists the skills in a source: each folder with a SKILL.md
// under skills/, else under the root, else the root itself (named after the
// source). Folder names are kept, so skills that refer to each other by
// relative path still resolve once installed side by side.
func findPackSkills(root, src string) ([]packSkill, error) {
	for _, base := range []string{filepath.Join(root, "skills"), root} {
		entries, err := os.ReadDir(base)
		if err != nil {
			continue
		}
		var out []packSkill
		for _, e := range entries {
			dir := filepath.Join(base, e.Name())
			if !e.IsDir() || strings.HasPrefix(e.Name(), ".") || !isRegular(filepath.Join(dir, "SKILL.md")) {
				continue
			}
			rel, _ := filepath.Rel(root, dir)
			out = append(out, packSkill{name: e.Name(), dir: dir, rel: filepath.ToSlash(rel)})
		}
		if len(out) > 0 {
			return out, nil
		}
	}
	if isRegular(filepath.Join(root, "SKILL.md")) {
		name := strings.TrimSuffix(filepath.Base(strings.TrimRight(src, "/")), ".git")
		return []packSkill{{name: name, dir: root, rel: "."}}, nil
	}
	return nil, fmt.Errorf("no skills in %s: want skills/<name>/SKILL.md, <name>/SKILL.md or SKILL.md", src)
}

func validPackNames(found []packSkill) error {
	for _, s := range found {
		if len(s.name) > maxSkillNameLen || !skillNameRE.MatchString(s.name) {
			return fmt.Errorf("skill %q (from %s): name must be 1-%d characters of a-z, 0-9 and -; rename the folder and install from it", s.name, s.rel, maxSkillNameLen)
		}
	}
	return nil
}

func pickPackSkills(found []packSkill, names []string) ([]packSkill, error) {
	var out []packSkill
	for _, n := range names {
		i := slices.IndexFunc(found, func(s packSkill) bool { return s.name == n })
		if i < 0 {
			have := make([]string, len(found))
			for j, s := range found {
				have[j] = s.name
			}
			return nil, fmt.Errorf("no skill %q in the source (it has: %s)", n, strings.Join(have, ", "))
		}
		out = append(out, found[i])
	}
	return out, nil
}

// checkPackTarget refuses a target folder jas skill install did not create.
func checkPackTarget(target string) error {
	if dirExists(target) && !isRegular(filepath.Join(target, skillMarker)) {
		return fmt.Errorf("%s exists and was not installed by jas skill install; move it away first", target)
	}
	return nil
}

// installPackSkill copies src into a hidden staging folder beside target,
// then swaps it in, so a failed copy leaves the installed skill as it was.
func installPackSkill(src, target string, rec skillSourceRecord) error {
	if err := checkPackTarget(target); err != nil {
		return err
	}
	existed := dirExists(target)
	stage, err := os.MkdirTemp(filepath.Dir(target), "."+filepath.Base(target)+".new-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	skipped, err := copySkillTree(src, stage)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(stage, skillMarker), append(data, '\n'), 0o644); err != nil {
		return err
	}
	if err := swapIn(stage, target, existed); err != nil {
		return err
	}
	for _, s := range skipped {
		fmt.Fprintf(os.Stderr, "jas: skipped %s (not a regular file or folder)\n", s)
	}
	verb := "installed"
	if existed {
		verb = "updated"
	}
	fmt.Printf("%s: %s\n", target, verb)
	return nil
}

// swapIn moves stage to target. The old copy is deleted only once the new
// one is in place; a failed move puts it back.
func swapIn(stage, target string, existed bool) error {
	if !existed {
		return os.Rename(stage, target)
	}
	old := stage + ".old"
	if err := os.Rename(target, old); err != nil {
		return err
	}
	if err := os.Rename(stage, target); err != nil {
		if rerr := os.Rename(old, target); rerr != nil {
			return fmt.Errorf("%w (the previous copy is at %s)", err, old)
		}
		return err
	}
	return os.RemoveAll(old)
}

// copySkillTree copies regular files and folders only. A symlink in a
// downloaded pack could point anywhere on this machine, and the copy would
// put that file inside the profile, where the model's tools may read it.
func copySkillTree(src, dst string) (skipped []string, err error) {
	err = filepath.WalkDir(src, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		switch {
		case d.Name() == ".git" && d.IsDir():
			return filepath.SkipDir
		case d.Name() == ".git", d.Name() == skillMarker:
			// A .git file points at a folder on this machine.
			return nil
		}
		out := filepath.Join(dst, rel)
		switch {
		case d.IsDir():
			return os.MkdirAll(out, 0o755)
		case d.Type().IsRegular():
			return copySkillFile(path, out)
		default:
			skipped = append(skipped, filepath.ToSlash(rel))
			return nil
		}
	})
	return skipped, err
}

func copySkillFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_EXCL, info.Mode().Perm()|0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func isRegular(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular()
}

// skillPackRemove deletes named skills from the profile, but only ones that
// jas skill install put there.
func skillPackRemove(a packArgs) error {
	home, err := settingsHome()
	if err != nil {
		return err
	}
	dest, err := packProfileSkills(home, a.profile)
	if err != nil {
		return err
	}
	var errs []error
	for _, n := range a.names {
		if len(n) > maxSkillNameLen || !skillNameRE.MatchString(n) {
			errs = append(errs, fmt.Errorf("invalid skill name %q", n))
			continue
		}
		target := filepath.Join(dest, n)
		switch {
		case !dirExists(target):
			fmt.Printf("%s: not installed\n", target)
		case !isRegular(filepath.Join(target, skillMarker)):
			errs = append(errs, fmt.Errorf("%s was not installed by jas skill install; delete it by hand", target))
		default:
			if err := os.RemoveAll(target); err != nil {
				return err
			}
			fmt.Printf("%s: removed\n", target)
		}
	}
	return errors.Join(errs...)
}

// listPackSkills prints the active profile's skills that came from a
// source. It is best effort and creates nothing: list stays read-only and
// still reports jas-run when the profile cannot be resolved.
func listPackSkills() {
	home, err := settingsHome()
	if err != nil {
		return
	}
	name, err := activeProfileName(home)
	if err != nil || settings.ValidProfileName(name) != nil {
		return
	}
	dest := filepath.Join(settings.ProfileDir(home, name), "skills")
	entries, err := os.ReadDir(dest)
	if err != nil {
		return
	}
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(dest, e.Name(), skillMarker))
		if err != nil {
			continue
		}
		var rec skillSourceRecord
		if json.Unmarshal(data, &rec) != nil {
			continue
		}
		from := rec.Source
		if rec.Commit != "" {
			from += " @ " + shortCommit(rec.Commit)
		}
		fmt.Printf("%s: from %s\n", filepath.Join(dest, e.Name()), from)
	}
}

func shortCommit(c string) string {
	if len(c) > 12 {
		return c[:12]
	}
	return c
}
