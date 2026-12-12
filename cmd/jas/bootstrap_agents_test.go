package main

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/internal/assert"
	"github.com/jasonli0226/jas-agent/providers/fake"
	"github.com/jasonli0226/jas-agent/scenario"
)

const agentsDraftText = "# Agents\nRun make e2e before a PR."

// agentsTurn is a submit_draft turn carrying an AGENTS.md draft.
func agentsTurn(mode, text string) fake.Turn {
	b, _ := json.Marshal(text)
	return submit(`,"agents_md":{"mode":"` + mode + `","text":` + string(b) + `}`)
}

// newAgentsFixture is a study fixture whose answer drafts AGENTS.md.
func newAgentsFixture(t *testing.T, mode, text string) (home, repo string) {
	t.Helper()
	home, repo, _ = newStudyFixture(t, []fake.Turn{agentsTurn(mode, text)})
	return home, repo
}

func readAgents(t *testing.T, repo string) (string, bool) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(repo, "AGENTS.md"))
	if os.IsNotExist(err) {
		return "", false
	}
	assert.NoErr(t, err)
	return string(b), true
}

func todayDate() string { return time.Now().Format("2006-01-02") }

func lastBootstrapResult(t *testing.T, home string) map[string]any {
	t.Helper()
	_, events := bootstrapEvents(t, home)
	last := events[len(events)-1]
	assert.Eq(t, last["type"], any(core.EvBootstrapResult))
	return last
}

func TestAgents_MissingYesWrites(t *testing.T) {
	home, repo := newAgentsFixture(t, "new", agentsDraftText)
	in := "y\n"
	onTerminal(t, &in)
	out, errOut, code := runBootstrap(t, "--trust-project")
	if code != 0 {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	got, ok := readAgents(t, repo)
	assert.Eq(t, ok, true)
	assert.Eq(t, got, agentsDraftText+"\n")
	assert.Contains(t, errOut, "write AGENTS.md? [y/N]")
	assert.Contains(t, errOut, "Run make e2e before a PR.")
	assert.Contains(t, out, "Run make e2e before a PR.")
	assert.Contains(t, out, "AGENTS.md: written")
	assert.Eq(t, lastBootstrapResult(t, home)["agents_md"], any("written"))
}

func TestAgents_MissingNoSkips(t *testing.T) {
	home, repo := newAgentsFixture(t, "new", agentsDraftText)
	in := "n\n"
	onTerminal(t, &in)
	out, errOut, code := runBootstrap(t, "--trust-project")
	if code != 0 {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	_, ok := readAgents(t, repo)
	assert.Eq(t, ok, false)
	assert.Contains(t, out, "AGENTS.md: not written")
	assert.Eq(t, lastBootstrapResult(t, home)["agents_md"], any("declined"))
}

func TestAgents_MissingHeadless(t *testing.T) {
	home, repo := newAgentsFixture(t, "new", agentsDraftText)
	out, errOut, code := runBootstrap(t)
	if code != 0 {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	_, ok := readAgents(t, repo)
	assert.Eq(t, ok, false)
	assert.NotContains(t, errOut, "[y/N]")
	assert.Contains(t, out, "Run make e2e before a PR.")
	assert.Contains(t, out, "AGENTS.md: not written")
	assert.Eq(t, lastBootstrapResult(t, home)["agents_md"], any("not_written_headless"))
}

func TestAgents_JSONNeverPrompts(t *testing.T) {
	home, repo := newAgentsFixture(t, "new", agentsDraftText)
	isTerminal = func(int) bool { return true }
	r, w, err := os.Pipe()
	assert.NoErr(t, err)
	_, _ = w.WriteString("y\n")
	assert.NoErr(t, w.Close())
	oldIn := os.Stdin
	os.Stdin = r
	t.Cleanup(func() { os.Stdin = oldIn; _ = r.Close() })

	m, errOut := runBootstrapJSON(t, "--trust-project")
	assert.NotContains(t, errOut, "[y/N]")
	_, ok := readAgents(t, repo)
	assert.Eq(t, ok, false)
	a := m["agents_md"].(map[string]any)
	assert.Eq(t, a["mode"], any("new"))
	assert.Eq(t, a["text"], any(agentsDraftText))
	assert.Eq(t, a["written"], any(false))
	assert.Eq(t, a["diff"], any(nil))
	left, err := io.ReadAll(r)
	assert.NoErr(t, err)
	assert.Eq(t, string(left), "y\n")
	assert.Eq(t, lastBootstrapResult(t, home)["agents_md"], any("not_written_headless"))
}

func TestAgents_NoDraftIsNone(t *testing.T) {
	home, _, _ := newStudyFixture(t, []fake.Turn{submit("")})
	m, _ := runBootstrapJSON(t)
	assert.Eq(t, m["agents_md"], any(nil))
	assert.Eq(t, lastBootstrapResult(t, home)["agents_md"], any("none"))
}

func TestAgents_PresentAppends(t *testing.T) {
	_, repo := newAgentsFixture(t, "additions", "- Run make e2e.")
	existing := "# Notes\nkeep this" // no trailing newline
	writeFile(t, filepath.Join(repo, "AGENTS.md"), existing)
	in := "yes\n"
	onTerminal(t, &in)
	out, errOut, code := runBootstrap(t, "--trust-project")
	if code != 0 {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	got, _ := readAgents(t, repo)
	if !strings.HasPrefix(got, existing) {
		t.Fatalf("existing text not kept as a prefix:\n%s", got)
	}
	assert.Eq(t, got, existing+"\n\n## Added by jas bootstrap "+todayDate()+"\n\n- Run make e2e.\n")
	assert.Contains(t, errOut, "apply these additions to AGENTS.md? [y/N]")
	assert.Contains(t, out, "+ - Run make e2e.")
	assert.Contains(t, out, "AGENTS.md: written")
}

func TestAgents_PresentJSONDiff(t *testing.T) {
	_, repo := newAgentsFixture(t, "additions", "- Run make e2e.")
	writeFile(t, filepath.Join(repo, "AGENTS.md"), "# Notes\n")
	m, _ := runBootstrapJSON(t, "--trust-project")
	a := m["agents_md"].(map[string]any)
	diff, _ := a["diff"].([]any)
	if len(diff) == 0 {
		t.Fatalf("diff empty: %v", a["diff"])
	}
	got, _ := readAgents(t, repo)
	assert.Eq(t, got, "# Notes\n")
}

func TestAgents_ModeMismatch(t *testing.T) {
	_, repo := newAgentsFixture(t, "new", "- extra")
	writeFile(t, filepath.Join(repo, "AGENTS.md"), "# Notes\n")
	m, _ := runBootstrapJSON(t, "--trust-project")
	assert.Eq(t, m["agents_md"].(map[string]any)["mode"], any("additions"))
	got, _ := readAgents(t, repo)
	assert.Eq(t, got, "# Notes\n")
}

func TestAgents_ModeMismatchMissing(t *testing.T) {
	_, repo := newAgentsFixture(t, "additions", "- extra")
	in := "y\n"
	onTerminal(t, &in)
	_, errOut, code := runBootstrap(t, "--trust-project")
	assert.Eq(t, code, 0)
	assert.Contains(t, errOut, "write AGENTS.md? [y/N]")
	got, _ := readAgents(t, repo)
	assert.Eq(t, got, "- extra\n")
}

func TestAgents_Symlink(t *testing.T) {
	home, repo := newAgentsFixture(t, "additions", "- extra")
	target := filepath.Join(t.TempDir(), "outside.md")
	writeFile(t, target, "outside\n")
	assert.NoErr(t, os.Symlink(target, filepath.Join(repo, "AGENTS.md")))
	in := "y\n"
	onTerminal(t, &in)
	out, errOut, code := runBootstrap(t, "--trust-project")
	if code != 0 {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	b, err := os.ReadFile(target)
	assert.NoErr(t, err)
	assert.Eq(t, string(b), "outside\n")
	fi, err := os.Lstat(filepath.Join(repo, "AGENTS.md"))
	assert.NoErr(t, err)
	assert.Eq(t, fi.Mode()&os.ModeSymlink != 0, true)
	assert.NotContains(t, errOut, "[y/N]")
	assert.Contains(t, out, "AGENTS.md is a symlink")
	assert.Eq(t, lastBootstrapResult(t, home)["agents_md"], any("refused_symlink"))
}

func TestAgents_ClaudeMDPrecedence(t *testing.T) {
	_, repo := newAgentsFixture(t, "new", agentsDraftText)
	writeFile(t, filepath.Join(repo, "CLAUDE.md"), "# claude\n")
	in := "n\n"
	onTerminal(t, &in)
	out, errOut, code := runBootstrap(t, "--trust-project")
	assert.Eq(t, code, 0)
	assert.Contains(t, errOut, "jas will load AGENTS.md instead of CLAUDE.md")
	assert.Contains(t, out, "jas will load AGENTS.md instead of CLAUDE.md")
}

func TestAgents_Redacted(t *testing.T) {
	text := "# Agents\nkey " + studyTestKey + "\n"
	_, repo := newAgentsFixture(t, "new", text)
	in := "y\n"
	onTerminal(t, &in)
	out, errOut, code := runBootstrap(t, "--trust-project")
	assert.Eq(t, code, 0)
	got, _ := readAgents(t, repo)
	assert.Contains(t, got, "# Agents")
	for name, s := range map[string]string{"AGENTS.md": got, "prompt": errOut, "report": out} {
		if strings.Contains(s, studyTestKey) {
			t.Errorf("key in %s:\n%s", name, s)
		}
	}
}

func TestAgents_RedactedJSON(t *testing.T) {
	newAgentsFixture(t, "new", "# Agents\nkey "+studyTestKey+"\n")
	jsonOut, _, code := runBootstrap(t, "--json")
	assert.Eq(t, code, 0)
	assert.NotContains(t, jsonOut, studyTestKey)
}

func TestAgents_EscapesSanitized(t *testing.T) {
	_, _ = newAgentsFixture(t, "new", "# Agents\n\u202eevil")
	out, _, code := runBootstrap(t)
	assert.Eq(t, code, 0)
	assert.NotContains(t, out, "\u202e")
	assert.Contains(t, out, `\u202e`)
}

// Ctrl-C at the prompt leaves AGENTS.md untouched.
func TestApplyAgents_InterruptedAtPrompt(t *testing.T) {
	root := t.TempDir()
	onTerminal(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	e := &env{stdin: bufio.NewReader(os.Stdin), interactive: true, red: &core.Redactor{}}
	ar := applyAgentsDraft(ctx, e, root, scenario.AgentsDraft{Mode: "new", Text: "x"}, false, false, "2026-01-02")
	assert.Eq(t, ar.Written, false)
	_, ok := readAgents(t, root)
	assert.Eq(t, ok, false)
}

func TestApplyAgents_DryRunNeverWrites(t *testing.T) {
	root := t.TempDir()
	in := "y\n"
	onTerminal(t, &in)
	e := &env{stdin: bufio.NewReader(os.Stdin), interactive: true, red: &core.Redactor{}}
	ar := applyAgentsDraft(context.Background(), e, root, scenario.AgentsDraft{Mode: "new", Text: "x"}, false, true, "2026-01-02")
	assert.Eq(t, ar.Written, false)
	_, ok := readAgents(t, root)
	assert.Eq(t, ok, false)
}
