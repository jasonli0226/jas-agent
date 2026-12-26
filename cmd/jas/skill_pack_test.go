package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
	"github.com/jasonli0226/jas-agent/internal/testutil"
	"github.com/jasonli0226/jas-agent/settings"
)

func skillMD(name string) string {
	return "---\nname: " + name + "\ndescription: test skill " + name + "\n---\nbody\n"
}

// packEnv gives each test its own jas home and working directory, and
// returns the default profile's skills folder.
func packEnv(t *testing.T) string {
	t.Helper()
	home := testutil.TempHome(t)
	t.Setenv("JAS_HOME", home)
	t.Setenv("JAS_PROFILE", "")
	t.Chdir(t.TempDir())
	settings.EnsureDefaultProfile(home)
	return filepath.Join(settings.ProfileDir(home, settings.DefaultProfile), "skills")
}

func newPack(t *testing.T) string {
	t.Helper()
	src := t.TempDir()
	writeFile(t, filepath.Join(src, "skills", "lesson-plan", "SKILL.md"), skillMD("lesson-plan"))
	writeFile(t, filepath.Join(src, "skills", "lesson-plan", "refs", "rubric.md"), "see ../../lesson-check/SKILL.md\n")
	writeFile(t, filepath.Join(src, "skills", "lesson-check", "SKILL.md"), skillMD("lesson-check"))
	writeFile(t, filepath.Join(src, "README.md"), "pack readme\n")
	return src
}

func readMarker(t *testing.T, dir string) skillSourceRecord {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, skillMarker))
	assert.NoErr(t, err)
	var rec skillSourceRecord
	assert.NoErr(t, json.Unmarshal(data, &rec))
	return rec
}

func TestSkillPack_InstallsEverySkillSideBySide(t *testing.T) {
	dest := packEnv(t)
	src := newPack(t)
	assert.NoErr(t, skillCmd([]string{"install", src}))

	got, err := os.ReadFile(filepath.Join(dest, "lesson-plan", "refs", "rubric.md"))
	assert.NoErr(t, err)
	assert.Contains(t, string(got), "lesson-check")
	assert.Eq(t, isRegular(filepath.Join(dest, "lesson-check", "SKILL.md")), true)
	rec := readMarker(t, filepath.Join(dest, "lesson-plan"))
	assert.Eq(t, rec.Path, "skills/lesson-plan")
	home, _ := settingsHome()
	assert.Eq(t, strings.Join(profileSkillNames(home, settings.DefaultProfile), ","), "lesson-check,lesson-plan")
}

func TestSkillPack_SkillFilter(t *testing.T) {
	dest := packEnv(t)
	src := newPack(t)
	assert.NoErr(t, skillCmd([]string{"install", src, "--skill", "lesson-check"}))
	assert.Eq(t, dirExists(filepath.Join(dest, "lesson-check")), true)
	assert.Eq(t, dirExists(filepath.Join(dest, "lesson-plan")), false)

	err := skillCmd([]string{"install", "--skill=nope", src})
	assert.Contains(t, err.Error(), `no skill "nope"`)
}

func TestSkillPack_ReinstallReplacesOnlyMarkedSkills(t *testing.T) {
	dest := packEnv(t)
	src := newPack(t)
	assert.NoErr(t, skillCmd([]string{"install", src}))
	assert.NoErr(t, os.Remove(filepath.Join(src, "skills", "lesson-plan", "refs", "rubric.md")))
	assert.NoErr(t, skillCmd([]string{"install", src}))
	_, err := os.Stat(filepath.Join(dest, "lesson-plan", "refs", "rubric.md"))
	assert.Eq(t, os.IsNotExist(err), true)

	writeFile(t, filepath.Join(dest, "mine", "SKILL.md"), skillMD("mine"))
	other := t.TempDir()
	writeFile(t, filepath.Join(other, "skills", "mine", "SKILL.md"), skillMD("mine")+"replaced\n")
	err = skillCmd([]string{"install", other})
	assert.Contains(t, err.Error(), "not installed by jas skill install")
	got, _ := os.ReadFile(filepath.Join(dest, "mine", "SKILL.md"))
	assert.NotContains(t, string(got), "replaced")
}

func TestSkillPack_SkipsSymlinks(t *testing.T) {
	dest := packEnv(t)
	src := newPack(t)
	secret := filepath.Join(t.TempDir(), "secret")
	writeFile(t, secret, "token\n")
	if err := os.Symlink(secret, filepath.Join(src, "skills", "lesson-plan", "leak")); err != nil {
		t.Skipf("symlink: %v", err)
	}
	captureStderr(t, func() { assert.NoErr(t, skillCmd([]string{"install", src})) })
	_, err := os.Lstat(filepath.Join(dest, "lesson-plan", "leak"))
	assert.Eq(t, os.IsNotExist(err), true)
}

func TestSkillPack_RemoveOnlyMarked(t *testing.T) {
	dest := packEnv(t)
	assert.NoErr(t, skillCmd([]string{"install", newPack(t)}))
	writeFile(t, filepath.Join(dest, "mine", "SKILL.md"), skillMD("mine"))

	assert.NoErr(t, skillCmd([]string{"remove", "lesson-plan"}))
	assert.Eq(t, dirExists(filepath.Join(dest, "lesson-plan")), false)
	assert.Eq(t, dirExists(filepath.Join(dest, "lesson-check")), true)

	err := skillCmd([]string{"remove", "mine", "--profile", settings.DefaultProfile})
	assert.Contains(t, err.Error(), "delete it by hand")
	assert.Eq(t, dirExists(filepath.Join(dest, "mine")), true)

	err = skillCmd([]string{"remove", "../escape"})
	assert.Contains(t, err.Error(), "invalid skill name")
}

func TestSkillPack_RootSkillNamedAfterSource(t *testing.T) {
	dest := packEnv(t)
	src := filepath.Join(t.TempDir(), "solo-skill")
	writeFile(t, filepath.Join(src, "SKILL.md"), skillMD("solo-skill"))
	assert.NoErr(t, skillCmd([]string{"install", src}))
	assert.Eq(t, isRegular(filepath.Join(dest, "solo-skill", "SKILL.md")), true)
}

func TestSkillPack_GitSourceRecordsCommit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dest := packEnv(t)
	src := newPack(t)
	for _, args := range [][]string{
		{"init", "-q"}, {"add", "."},
		{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false", "commit", "-qm", "pack"},
	} {
		if out, err := exec.Command("git", append([]string{"-C", src}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	head, err := exec.Command("git", "-C", src, "rev-parse", "HEAD").Output()
	assert.NoErr(t, err)

	captureStderr(t, func() { assert.NoErr(t, skillCmd([]string{"install", "file://" + src})) })
	rec := readMarker(t, filepath.Join(dest, "lesson-check"))
	assert.Eq(t, rec.Commit, strings.TrimSpace(string(head)))
	assert.Eq(t, rec.Source, "file://"+src)
}

func TestSkillPack_MissingProfile(t *testing.T) {
	packEnv(t)
	err := skillCmd([]string{"install", newPack(t), "--profile", "ghost"})
	assert.Contains(t, err.Error(), "jas profile new ghost")
}

// The jas-run forms keep their meaning: a flag value is not a source.
func TestSkillPack_HasPositional(t *testing.T) {
	assert.Eq(t, hasPositional([]string{"--agent", "claude-code", "--project"}), false)
	assert.Eq(t, hasPositional([]string{"--agent=agents"}), false)
	assert.Eq(t, hasPositional([]string{"--profile", "x", "./pack"}), true)
}

func TestSkillPack_SkipsGitFile(t *testing.T) {
	dest := packEnv(t)
	src := newPack(t)
	writeFile(t, filepath.Join(src, "skills", "lesson-plan", ".git"), "gitdir: /home/someone/repo/.git\n")
	assert.NoErr(t, skillCmd([]string{"install", src}))
	_, err := os.Lstat(filepath.Join(dest, "lesson-plan", ".git"))
	assert.Eq(t, os.IsNotExist(err), true)
}

// A root skill installed from "." is named after the folder, not ".".
func TestSkillPack_RootSkillFromDotUsesFolderName(t *testing.T) {
	dest := packEnv(t)
	src := filepath.Join(t.TempDir(), "solo-skill")
	writeFile(t, filepath.Join(src, "SKILL.md"), skillMD("solo-skill"))
	t.Chdir(src)
	assert.NoErr(t, skillCmd([]string{"install", "."}))
	assert.Eq(t, isRegular(filepath.Join(dest, "solo-skill", "SKILL.md")), true)
}

// An unmarked skill anywhere in the pack stops the install before any
// skill is copied, so it never ends half-applied.
func TestSkillPack_UnmarkedTargetInstallsNothing(t *testing.T) {
	dest := packEnv(t)
	writeFile(t, filepath.Join(dest, "lesson-plan", "SKILL.md"), skillMD("lesson-plan"))
	err := skillCmd([]string{"install", newPack(t)})
	assert.Contains(t, err.Error(), "not installed by jas skill install")
	assert.Eq(t, dirExists(filepath.Join(dest, "lesson-check")), false)
}

// --skill installs a well-named skill even when a sibling folder's name is
// not a valid skill name.
func TestSkillPack_FilterIgnoresBadSibling(t *testing.T) {
	dest := packEnv(t)
	src := newPack(t)
	writeFile(t, filepath.Join(src, "skills", "Bad_Name", "SKILL.md"), skillMD("bad"))
	assert.NoErr(t, skillCmd([]string{"install", src, "--skill", "lesson-check"}))
	assert.Eq(t, dirExists(filepath.Join(dest, "lesson-check")), true)
	err := skillCmd([]string{"install", src})
	assert.Contains(t, err.Error(), `"Bad_Name"`)
}

func TestSkillPack_InvalidRootNameSaysWhich(t *testing.T) {
	packEnv(t)
	src := filepath.Join(t.TempDir(), "Lesson_Design")
	writeFile(t, filepath.Join(src, "SKILL.md"), skillMD("lesson-design"))
	err := skillCmd([]string{"install", src})
	assert.Contains(t, err.Error(), `"Lesson_Design"`)
}

// A failed swap keeps the installed copy.
func TestSkillPack_SwapRestoresOnFailure(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "s")
	writeFile(t, filepath.Join(target, "SKILL.md"), "old")
	err := swapIn(filepath.Join(dir, "missing-stage"), target, true)
	if err == nil {
		t.Fatal("swapIn succeeded without a stage")
	}
	got, rerr := os.ReadFile(filepath.Join(target, "SKILL.md"))
	assert.NoErr(t, rerr)
	assert.Eq(t, string(got), "old")
}
