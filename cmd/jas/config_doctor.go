package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/sandbox"
	"github.com/jasonli0226/jas-agent/settings"
)

type doctorReport struct {
	OK       bool               `json:"ok"`
	Findings []settings.Finding `json:"findings"`
}

// configDoctor checks the configuration a session started in cwd would read
// and exits 2 when the next session cannot work. It is read-only: stored
// trust is read without asking, and nothing is written.
func configDoctor(ctx context.Context, home, root, cwd string, asJSON bool, out io.Writer) error {
	var found []settings.Finding
	load := func(scope settings.Scope, path string) settings.DoctorFile {
		df := settings.DoctorFile{Scope: scope, Path: displayPath(path, root)}
		f, err := settings.LoadFile(path)
		if err != nil {
			found = append(found, settings.Finding{Level: settings.LevelFail, File: df.Path,
				Message: "cannot read the file or it is not valid JSON"})
		}
		df.File = f
		return df
	}
	global := load(settings.ScopeGlobal, settings.GlobalConfigPath(home))
	var project, local settings.DoctorFile
	if root != "" {
		project = load(settings.ScopeProject, settings.ProjectConfigPath(root))
		local = load(settings.ScopeLocal, settings.LocalConfigPath(root))
	}
	files := settings.Layers{Global: global.File, Project: project.File, Local: local.File}
	trusted := root != "" && storedProjectTrust(root, cwd, home)

	view, _ := files.ForProject(true)
	name, src := settings.ResolveProfile(nil, os.Getenv, view)
	// Profile findings name the source, never the profile: the name is a
	// setting value. An invalid name is reported by Doctor's own checks.
	if name != settings.DefaultProfile && settings.ValidProfileName(name) == nil && !profileExists(home, name) {
		f := settings.Finding{Level: settings.LevelWarn, Key: "profile", File: string(src),
			Message: "the profile it names does not exist; sessions use default", Fix: "jas profile list"}
		if src == settings.SourceFlag || src == envProfileSource {
			f.Level, f.Message = settings.LevelFail, "the profile it names does not exist; sessions refuse to start"
		}
		found = append(found, f)
		name = settings.DefaultProfile
	}
	prof, warns, err := loadProfile(home, name, src)
	if len(warns) > 0 {
		found = append(found, settings.Finding{Level: settings.LevelWarn, Key: "profile",
			Message: "the active profile's profile.yaml has problems", Fix: "jas profile show --resolved"})
	}
	docFiles := []settings.DoctorFile{global}
	profileBroken := err != nil
	if profileBroken {
		found = append(found, settings.Finding{Level: settings.LevelFail, Key: "profile",
			Message: "the active profile does not load: a missing parent, a loop, a chain over 3, or a bad profile.yaml or config.json",
			Fix:     "jas profile show --resolved"})
	} else {
		parents := prof.parentFiles()
		for i := len(parents) - 1; i >= 0; i-- {
			docFiles = append(docFiles, settings.DoctorFile{Scope: settings.ScopeProfile, Profile: parents[i].Name, Parent: true,
				Path: displayPath(settings.ProfileConfigPath(home, parents[i].Name), root), File: parents[i].File})
		}
		docFiles = append(docFiles, settings.DoctorFile{Scope: settings.ScopeProfile, Profile: prof.name,
			Path: displayPath(settings.ProfileConfigPath(home, prof.name), root), File: prof.layer})
		files = files.WithProfileChain(prof.name, prof.layer, parents)
	}
	if root != "" {
		docFiles = append(docFiles, project, local)
	}
	auth, err := settings.LoadAuth(filepath.Join(home, authFile))
	if err != nil {
		found = append(found, settings.Finding{Level: settings.LevelFail, File: displayPath(filepath.Join(home, authFile), root),
			Message: "cannot read the file or it is not valid JSON"})
	}
	found = append(found, settings.Doctor(settings.DoctorInput{Files: docFiles, Trusted: trusted, HasProject: files.HasProject(),
		Env: os.Getenv, Auth: auth, Layers: files, Incomplete: profileBroken})...)
	found = append(found, sandboxFindings(ctx)...)
	return writeDoctor(found, asJSON, out)
}

// sandboxFindings reports a sandbox level this machine cannot meet. An
// invalid level is skipped: Doctor already reports it.
func sandboxFindings(ctx context.Context) []settings.Finding {
	r, err := sandboxCheck(ctx)
	if err != nil {
		return nil
	}
	const fix = "jas sandbox check"
	none := r.Backend == "none"
	switch {
	case sandbox.Level(r.Level) == sandbox.LevelAuto && none:
		return []settings.Finding{{Level: settings.LevelInfo, Key: "sandbox",
			Message: "no sandbox backend on this machine; auto runs commands unconfined", Fix: fix}}
	case sandbox.Level(r.Level) == sandbox.LevelRequired && none,
		sandbox.Level(r.Level) == sandbox.LevelStrict && !r.StrictOK:
		return []settings.Finding{{Level: settings.LevelFail, Key: "sandbox",
			Message: "this machine cannot meet the sandbox level, so sessions refuse to start", Fix: fix}}
	}
	return nil
}

// writeDoctor prints the findings redacted and sanitized: a message can
// quote a profile warning or a JSON error from a file.
func writeDoctor(found []settings.Finding, asJSON bool, out io.Writer) error {
	red := errorRedactor()
	clean := func(s string) string { return core.Sanitize(red.Redact(s)) }
	counts := map[settings.FindingLevel]int{}
	rep := doctorReport{Findings: []settings.Finding{}}
	for _, f := range found {
		f.Key, f.File, f.Message, f.Fix = clean(f.Key), clean(f.File), clean(f.Message), clean(f.Fix)
		rep.Findings = append(rep.Findings, f)
		counts[f.Level]++
	}
	rep.OK = counts[settings.LevelFail] == 0
	if asJSON {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		if err := enc.Encode(rep); err != nil {
			return err
		}
	} else {
		for _, f := range rep.Findings {
			fmt.Fprintln(out, strings.Join(nonEmpty(string(f.Level), f.Key, f.File, f.Message), "  "))
			if f.Fix != "" {
				fmt.Fprintln(out, "  fix: "+f.Fix)
			}
		}
		if len(rep.Findings) == 0 {
			fmt.Fprintln(out, "no problems found")
		} else {
			fmt.Fprintf(out, "%d fail, %d warn, %d info\n", counts[settings.LevelFail], counts[settings.LevelWarn], counts[settings.LevelInfo])
		}
	}
	if !rep.OK {
		return &core.ExitError{Code: core.ExitUsage, Reason: fmt.Sprintf("config doctor: %d failing check(s)", counts[settings.LevelFail])}
	}
	return nil
}

func nonEmpty(parts ...string) []string {
	var out []string
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// displayPath shows a project file relative to root and a file under the
// user's home with ~, so a report reads the same on every machine.
func displayPath(path, root string) string {
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	if root != "" {
		if rel, err := filepath.Rel(root, path); err == nil && !strings.HasPrefix(rel, "..") {
			return rel
		}
	}
	if uh, err := os.UserHomeDir(); err == nil && uh != "" {
		if rel, err := filepath.Rel(uh, path); err == nil && !strings.HasPrefix(rel, "..") {
			return filepath.Join("~", rel)
		}
	}
	return path
}
