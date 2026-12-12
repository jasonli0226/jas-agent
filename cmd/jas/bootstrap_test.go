package main

import (
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
	"github.com/jasonli0226/jas-agent/scenario"
)

// fixtureRepo copies a scenario/testdata/bootstrap fixture repo into a
// temp dir and returns its path.
func fixtureRepo(t *testing.T, name string) string {
	t.Helper()
	src := filepath.Join("..", "..", "scenario", "testdata", "bootstrap", name, "repo")
	dst := t.TempDir()
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		out := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(out, 0o755)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(out, b, 0o644)
	})
	assert.NoErr(t, err)
	return dst
}

func readScenario(t *testing.T, repo, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(repo, ".jas", name))
	assert.NoErr(t, err)
	return b
}

func TestBootstrap_WritesScenario(t *testing.T) {
	repo := fixtureRepo(t, "go-cli")
	out, errOut, code := runJasIn(t, repo, nil, "bootstrap")
	assert.Eq(t, code, 0)
	assert.Eq(t, errOut, "")
	_, err := scenario.Parse(readScenario(t, repo, "scenario.yaml"))
	assert.NoErr(t, err)
	if !strings.HasSuffix(out, "Next: review .jas/scenario.yaml, then start jas to trust it.\n") {
		t.Errorf("stdout:\n%s", out)
	}
	for _, want := range []string{"types", "cli", "go build ./... && go test ./..."} {
		if !strings.Contains(out, want) {
			t.Errorf("report missing %q:\n%s", want, out)
		}
	}
}

func TestBootstrap_ExistingNeverOverwritten(t *testing.T) {
	repo := fixtureRepo(t, "go-cli")
	assert.NoErr(t, os.MkdirAll(filepath.Join(repo, ".jas"), 0o755))
	assert.NoErr(t, os.WriteFile(filepath.Join(repo, ".jas", "scenario.yaml"), []byte("check: make\n"), 0o644))
	out, _, code := runJasIn(t, repo, nil, "bootstrap")
	assert.Eq(t, code, 0)
	assert.Eq(t, string(readScenario(t, repo, "scenario.yaml")), "check: make\n")
	readScenario(t, repo, "scenario.draft.yaml")
	if !strings.Contains(out, "- check: make") {
		t.Errorf("no diff row for the old check:\n%s", out)
	}
	if !strings.HasSuffix(out, "Next: review .jas/scenario.draft.yaml, then start jas to trust it.\n") {
		t.Errorf("stdout:\n%s", out)
	}
}

func TestBootstrap_ExistingInvalid(t *testing.T) {
	repo := fixtureRepo(t, "go-cli")
	assert.NoErr(t, os.MkdirAll(filepath.Join(repo, ".jas"), 0o755))
	assert.NoErr(t, os.WriteFile(filepath.Join(repo, ".jas", "scenario.yaml"), []byte("nope: [\n"), 0o644))
	_, _, code := runJasIn(t, repo, nil, "bootstrap")
	assert.Eq(t, code, 0)
	assert.Eq(t, string(readScenario(t, repo, "scenario.yaml")), "nope: [\n")
	readScenario(t, repo, "scenario.draft.yaml")
}

func TestBootstrap_DryRun(t *testing.T) {
	for _, args := range [][]string{{"bootstrap", "--dry-run"}, {"bootstrap", "--dry-run", "--json"}} {
		repo := fixtureRepo(t, "go-cli")
		out, _, code := runJasIn(t, repo, nil, args...)
		assert.Eq(t, code, 0)
		if _, err := os.Stat(filepath.Join(repo, ".jas")); !os.IsNotExist(err) {
			t.Errorf("%v created .jas (err %v)", args, err)
		}
		if !strings.Contains(out, "go build ./...") {
			t.Errorf("%v: draft not shown:\n%s", args, out)
		}
	}
}

func bootstrapJSON(t *testing.T, repo string, args ...string) map[string]any {
	t.Helper()
	out, errOut, code := runJasIn(t, repo, nil, append([]string{"bootstrap", "--json"}, args...)...)
	assert.Eq(t, code, 0)
	assert.Eq(t, errOut, "")
	var m map[string]any
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("not one JSON object: %v\n%s", err, out)
	}
	return m
}

func TestBootstrap_JSON(t *testing.T) {
	repo := fixtureRepo(t, "nest-prisma")
	m := bootstrapJSON(t, repo)
	assert.Eq(t, m["path"], any(".jas/scenario.yaml"))
	assert.Eq(t, m["wrote_draft_file"], any(false))
	assert.Eq(t, m["dry_run"], any(false))
	if m["diff"] != nil {
		t.Errorf("diff = %v, want null", m["diff"])
	}
	if _, ok := m["warnings"].([]any); !ok {
		t.Errorf("warnings = %#v, want an array", m["warnings"])
	}
	if _, err := scenario.Parse([]byte(m["scenario_yaml"].(string))); err != nil {
		t.Errorf("scenario_yaml: %v", err)
	}
	types := m["types"].([]any)
	assert.Eq(t, types[0].(map[string]any)["name"], any("server"))
	check := m["fields"].(map[string]any)["check"].(map[string]any)
	assert.Eq(t, check["value"], any("npm run lint && npx tsc --noEmit && npm test"))

	m = bootstrapJSON(t, repo)
	assert.Eq(t, m["path"], any(".jas/scenario.draft.yaml"))
	assert.Eq(t, m["wrote_draft_file"], any(true))
	if _, ok := m["diff"].([]any); !ok {
		t.Errorf("diff = %#v, want an array", m["diff"])
	}

	m = bootstrapJSON(t, repo, "--dry-run")
	assert.Eq(t, m["path"], any(".jas/scenario.draft.yaml"))
	assert.Eq(t, m["wrote_draft_file"], any(false)) // nothing written
	if _, ok := m["diff"].([]any); !ok {
		t.Errorf("dry run diff = %#v, want an array", m["diff"])
	}
	out, _, code := runJasIn(t, repo, nil, "bootstrap", "--dry-run")
	assert.Eq(t, code, 0)
	assert.Contains(t, out, "would draft .jas/scenario.draft.yaml (.jas/scenario.yaml already exists and is unchanged)")

	m = bootstrapJSON(t, fixtureRepo(t, "empty"))
	if w, ok := m["warnings"].([]any); !ok || len(w) != 0 {
		t.Errorf("warnings = %#v, want []", m["warnings"])
	}
}

func TestBootstrap_Subdir(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	repo := fixtureRepo(t, "go-cli")
	cmd := exec.Command("git", "init", "-q")
	cmd.Dir = repo
	assert.NoErr(t, cmd.Run())
	sub := filepath.Join(repo, "cmd", "tool")
	_, _, code := runJasIn(t, sub, nil, "bootstrap")
	assert.Eq(t, code, 0)
	readScenario(t, repo, "scenario.yaml")
	if _, err := os.Stat(filepath.Join(sub, ".jas")); !os.IsNotExist(err) {
		t.Errorf(".jas written in the subdir")
	}
}

func TestBootstrap_Rerun(t *testing.T) {
	repo := fixtureRepo(t, "react-ts")
	_, _, code := runJasIn(t, repo, nil, "bootstrap")
	assert.Eq(t, code, 0)
	first := readScenario(t, repo, "scenario.yaml")
	out, _, code := runJasIn(t, repo, nil, "bootstrap")
	assert.Eq(t, code, 0)
	assert.Eq(t, string(readScenario(t, repo, "scenario.yaml")), string(first))
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) > 1 && (f[1] == "+" || f[1] == "-") && !strings.Contains(line, "drafted by jas bootstrap") {
			t.Errorf("rerun changed more than the date: %q", line)
		}
	}
}

func TestBootstrap_UnwritableJas(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("permissions not enforced")
	}
	repo := fixtureRepo(t, "go-cli")
	jas := filepath.Join(repo, ".jas")
	assert.NoErr(t, os.MkdirAll(jas, 0o500))
	t.Cleanup(func() { os.Chmod(jas, 0o755) })
	_, errOut, code := runJasIn(t, repo, nil, "bootstrap")
	assert.Eq(t, code, 1)
	if !strings.Contains(errOut, ".jas") {
		t.Errorf("stderr does not name .jas: %q", errOut)
	}
	if _, err := os.Stat(filepath.Join(jas, "scenario.yaml")); !os.IsNotExist(err) {
		t.Errorf("scenario.yaml written")
	}
}

func TestBootstrap_Usage(t *testing.T) {
	_, errOut, code := runJasIn(t, t.TempDir(), nil, "bootstrap", "extra")
	assert.Eq(t, code, 2)
	if !strings.Contains(errOut, "usage: jas bootstrap [--json] [--dry-run]") {
		t.Errorf("stderr = %q", errOut)
	}
}

func TestBootstrap_FileMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no unix modes")
	}
	repo := fixtureRepo(t, "go-cli")
	_, _, code := runJasIn(t, repo, nil, "bootstrap")
	assert.Eq(t, code, 0)
	fi, err := os.Stat(filepath.Join(repo, ".jas", "scenario.yaml"))
	assert.NoErr(t, err)
	if fi.Mode().Perm()&0o044 != 0o044 {
		t.Errorf("mode = %v, want group and other readable", fi.Mode().Perm())
	}
}

func TestBootstrap_SymlinkedJasRefused(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	repo := fixtureRepo(t, "go-cli")
	outside := t.TempDir()
	assert.NoErr(t, os.Symlink(outside, filepath.Join(repo, ".jas")))
	_, errOut, code := runJasIn(t, repo, nil, "bootstrap")
	assert.Eq(t, code, 1)
	if !strings.Contains(errOut, ".jas") {
		t.Errorf("stderr = %q", errOut)
	}
	entries, _ := os.ReadDir(outside)
	assert.Eq(t, len(entries), 0)
}
