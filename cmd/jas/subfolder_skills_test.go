package main

import (
	"bufio"
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
	"github.com/jasonli0226/jas-agent/internal/testutil"
	"github.com/jasonli0226/jas-agent/providers/fake"
	"github.com/jasonli0226/jas-agent/skills"
)

func subfolderSkill(t *testing.T, dir, name string) {
	t.Helper()
	d := filepath.Join(dir, ".agents", "skills", name)
	assert.NoErr(t, os.MkdirAll(d, 0o755))
	assert.NoErr(t, os.WriteFile(filepath.Join(d, "SKILL.md"), []byte("---\nname: "+name+"\ndescription: SUBFOLDER-SKILL-4410\n---\n"), 0o644))
}

func TestRun_SubfolderProjectSkillListed(t *testing.T) {
	repo := gitRepo(t)
	app := filepath.Join(repo, "app")
	subfolderSkill(t, app, "web")
	url, bodies := testutil.FakeOpenAI(t, []fake.Turn{{Text: "a"}})
	env := []string{"JAS_HOME=" + t.TempDir(), "JAS_MODEL=m", "JAS_API_KEY=k", "JAS_BASE_URL=" + url}
	_, _, code := runJasIn(t, app, env, "run", "--trust-project", "q")
	assert.Eq(t, code, 0)
	assert.Contains(t, string(bodies()[0]), "SUBFOLDER-SKILL-4410")
}

func TestTrust_SubfolderSkillsRecordedUnderTheirFolder(t *testing.T) {
	repo, err := filepath.EvalSymlinks(gitRepo(t))
	assert.NoErr(t, err)
	app := filepath.Join(repo, "app")
	deeper := filepath.Join(app, "src")
	assert.NoErr(t, os.MkdirAll(deeper, 0o755))
	subfolderSkill(t, app, "web")
	home := t.TempDir()
	decide := func(start string, interactive bool, input string) projectTrust {
		t.Helper()
		found, _ := skills.Discover(skills.ProjectSources(repo, start), noDeny)
		in := bufio.NewReader(strings.NewReader(input))
		ask := func(p string) string { return askLine(context.Background(), in, &bytes.Buffer{}, p) }
		pt, err := decideProjectTrust(repo, start, home, found, interactive, false, ask)
		assert.NoErr(t, err)
		return pt
	}

	assert.Eq(t, decide(app, true, "always\n").trusted, true)
	assert.Eq(t, decide(deeper, false, "").trusted, true)
	// The root discovers a different bundle and keeps its own decision.
	assert.Eq(t, decide(repo, false, "").trusted, false)
	assert.Eq(t, decide(repo, true, "always\n").trusted, true)
	assert.Eq(t, decide(app, false, "").trusted, true)

	dir, _ := currentTrust(repo, deeper, noDeny)
	assert.Eq(t, dir, app)
}
