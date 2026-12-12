package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/jasonli0226/jas-agent/internal/assert"
	"github.com/jasonli0226/jas-agent/internal/testutil"
	"github.com/jasonli0226/jas-agent/scenario"
	"github.com/jasonli0226/jas-agent/settings"
)

// newBootstrapHome isolates the jas home and the model settings, copies the
// fixture repo and makes it the working directory. No terminal unless the
// test says so.
func newBootstrapHome(t *testing.T, fixture string) (home, repo string) {
	t.Helper()
	old := isTerminal
	isTerminal = func(int) bool { return false }
	oldRed := reportRedactor
	t.Cleanup(func() { isTerminal, reportRedactor = old, oldRed })
	home = testutil.TempHome(t)
	for _, k := range []string{"JAS_MODEL", "JAS_BASE_URL", "JAS_API_KEY", "JAS_PROVIDER", "JAS_PROFILE"} {
		t.Setenv(k, "")
	}
	repo = fixtureRepo(t, fixture)
	t.Chdir(repo)
	return home, repo
}

func runBootstrap(t *testing.T, args ...string) (out, errOut string, code int) {
	t.Helper()
	var buf bytes.Buffer
	errOut = captureStderr(t, func() {
		code = report(bootstrapRun(context.Background(), args, &buf))
	})
	return buf.String(), errOut, code
}

func runBootstrapJSON(t *testing.T, args ...string) (map[string]any, string) {
	t.Helper()
	out, errOut, code := runBootstrap(t, append([]string{"--json"}, args...)...)
	assert.Eq(t, code, 0)
	var m map[string]any
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("not one JSON object: %v\n%s", err, out)
	}
	return m, errOut
}

// bootstrapEvents reads the one session log under home.
func bootstrapEvents(t *testing.T, home string) (id string, events []map[string]any) {
	t.Helper()
	dirs, err := os.ReadDir(filepath.Join(home, sessionsDir))
	assert.NoErr(t, err)
	assert.Eq(t, len(dirs), 1)
	id = dirs[0].Name()
	f, err := os.Open(filepath.Join(home, sessionsDir, id, eventsFile))
	assert.NoErr(t, err)
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var ev map[string]any
		assert.NoErr(t, json.Unmarshal(sc.Bytes(), &ev))
		events = append(events, ev)
	}
	assert.NoErr(t, sc.Err())
	return id, events
}

func TestBootstrap_NoLLMLogsResult(t *testing.T) {
	home, repo := newBootstrapHome(t, "go-cli")
	_, errOut, code := runBootstrap(t, "--no-llm")
	if code != 0 {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}

	_, events := bootstrapEvents(t, home)
	var types []string
	for _, ev := range events {
		types = append(types, ev["type"].(string))
	}
	assert.Eq(t, strings.Join(types, ","), "session_started,session_ended,bootstrap_result")
	boot, ok := events[0]["bootstrap"].(map[string]any)
	if !ok {
		t.Fatalf("session_started has no bootstrap meta: %v", events[0])
	}
	assert.Eq(t, boot["root"], any(repo))
	assert.Eq(t, events[1]["status"], any("ok"))
	res := events[2]
	assert.Eq(t, res["llm_used"], any(false))
	assert.Eq(t, res["fallback_reason"], any("no_llm"))
	assert.Eq(t, res["path"], any(".jas/scenario.yaml"))
	assert.Eq(t, res["wrote_draft_file"], any(false))
	assert.Eq(t, res["dry_run"], any(false))
	assert.Eq(t, res["model_added"], any(0.0))
	assert.Eq(t, res["agents_md"], any("none"))
	assert.Eq(t, len(res["types"].([]any)), 1)
	assert.Eq(t, res["types"].([]any)[0], any("cli"))
	if fields, ok := res["fields"].([]any); !ok || len(fields) == 0 || fields[0] != "check" {
		t.Errorf("fields = %#v", res["fields"])
	}

	_, self, _, _ := runtime.Caller(0) // the working directory is the repo copy
	want, err := os.ReadFile(filepath.Join(filepath.Dir(self), "..", "..", "scenario", "testdata", "bootstrap", "go-cli", "want.yaml"))
	assert.NoErr(t, err)
	wantText := strings.Replace(string(want), "2026-01-02", time.Now().Format("2006-01-02"), 1)
	assert.Eq(t, string(readScenario(t, repo, "scenario.yaml")), wantText)
}

func TestBootstrap_DryRunImpliesNoLLM(t *testing.T) {
	_, repo := newBootstrapHome(t, "go-cli")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected model request %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("JAS_MODEL", "m")
	t.Setenv("JAS_BASE_URL", srv.URL)
	t.Setenv("JAS_API_KEY", "bootstrap-dry-run-key")
	m, _ := runBootstrapJSON(t, "--dry-run")
	assert.Eq(t, m["fallback_reason"], any("dry_run"))
	assert.Eq(t, m["llm_used"], any(false))
	if _, err := os.Stat(filepath.Join(repo, ".jas")); !os.IsNotExist(err) {
		t.Errorf("--dry-run created .jas (err %v)", err)
	}
}

func TestBootstrap_DryRunWritesNoSessionLog(t *testing.T) {
	home, _ := newBootstrapHome(t, "go-cli")
	m, errOut := runBootstrapJSON(t, "--dry-run")
	assert.Eq(t, m["session_id"], any(nil))
	assert.Eq(t, errOut, "")
	if _, err := os.Stat(filepath.Join(home, sessionsDir)); !os.IsNotExist(err) {
		t.Errorf("--dry-run wrote under %s (err %v)", sessionsDir, err)
	}
}

func TestBootstrap_NoModel(t *testing.T) {
	_, repo := newBootstrapHome(t, "go-cli")
	assert.NoErr(t, os.WriteFile(filepath.Join(repo, "AGENTS.md"), []byte("# notes\n"), 0o644))
	isTerminal = func(int) bool { return true }
	r, w, err := os.Pipe()
	assert.NoErr(t, err)
	_, _ = w.WriteString("y\n")
	assert.NoErr(t, w.Close())
	oldIn := os.Stdin
	os.Stdin = r
	t.Cleanup(func() { os.Stdin = oldIn; _ = r.Close() })

	m, errOut := runBootstrapJSON(t)
	assert.Eq(t, m["fallback_reason"], any("no_model"))
	if strings.Contains(strings.ToLower(errOut), "trust") {
		t.Errorf("trust prompt shown: %q", errOut)
	}
	left, err := io.ReadAll(r)
	assert.NoErr(t, err)
	assert.Eq(t, string(left), "y\n")
}

func TestBootstrap_TrustProjectNoLLMAccepted(t *testing.T) {
	newBootstrapHome(t, "go-cli")
	m, _ := runBootstrapJSON(t, "--trust-project", "--no-llm")
	assert.Eq(t, m["fallback_reason"], any("no_llm"))
}

func TestBootstrap_LogUnwritable(t *testing.T) {
	home, repo := newBootstrapHome(t, "go-cli")
	assert.NoErr(t, os.WriteFile(filepath.Join(home, sessionsDir), []byte("not a dir"), 0o644))
	m, errOut := runBootstrapJSON(t, "--no-llm")
	assert.Contains(t, errOut, "jas: bootstrap: session log not written: ")
	v, ok := m["session_id"]
	if !ok || v != nil {
		t.Errorf("session_id = %#v (present %v), want null", v, ok)
	}
	readScenario(t, repo, "scenario.yaml")
}

func TestBootstrap_FlagErrors(t *testing.T) {
	newBootstrapHome(t, "go-cli")
	for _, args := range [][]string{
		{"--max-tokens", "0"}, {"--max-tokens", "x"}, {"--timeout", "-1s"}, {"--timeout", "soon"},
	} {
		_, errOut, code := runBootstrap(t, args...)
		if code != 2 {
			t.Errorf("%v: exit %d, want 2 (stderr %q)", args, code, errOut)
		}
	}
	_, errOut, code := runBootstrap(t, "extra")
	assert.Eq(t, code, 2)
	assert.Contains(t, errOut, "usage: jas bootstrap [--json] [--dry-run] [--no-llm] [--trust-project] [--max-tokens N] [--timeout D]")
}

func TestBootstrap_JSONShape(t *testing.T) {
	home, _ := newBootstrapHome(t, "go-cli")
	m, _ := runBootstrapJSON(t, "--no-llm", "--max-tokens", "1000", "--timeout", "1m")
	for _, k := range []string{"path", "wrote_draft_file", "dry_run", "types", "stacks", "fields", "warnings", "scenario_yaml", "diff"} {
		if _, ok := m[k]; !ok {
			t.Errorf("stage-1 key %q missing", k)
		}
	}
	assert.Eq(t, m["path"], any(".jas/scenario.yaml"))
	assert.Eq(t, m["llm_used"], any(false))
	assert.Eq(t, m["fallback_reason"], any("no_llm"))
	assert.Eq(t, m["tokens"], any(0.0))
	id, _ := bootstrapEvents(t, home)
	assert.Eq(t, m["session_id"], any(id))
	if r, ok := m["removed"].([]any); !ok || len(r) != 0 {
		t.Errorf("removed = %#v, want []", m["removed"])
	}
	if v, ok := m["agents_md"]; !ok || v != nil {
		t.Errorf("agents_md = %#v (present %v), want null", v, ok)
	}
	check := m["fields"].(map[string]any)["check"].(map[string]any)
	assert.Eq(t, check["value"], any("go build ./... && go test ./..."))
	assert.Eq(t, check["model_added"], any(false))
}

func TestModelUsable(t *testing.T) {
	for _, tc := range []struct {
		model, provider, key string
		want                 bool
	}{
		{"", "", "k", false},
		{"m", "", "", true},
		{"m", settings.ProviderOpenRouter, "", false},
		{"m", settings.ProviderOpenRouter, "k", true},
	} {
		e := &env{cfg: settings.Run{Model: tc.model, Provider: tc.provider, BaseURL: "http://x"}, key: tc.key}
		if got := modelUsable(e); got != tc.want {
			t.Errorf("modelUsable(%+v) = %v, want %v", tc, got, tc.want)
		}
	}
}

// TestBootstrapResult_MatchesEventLogFixture keeps the v1 contract fixture's
// bootstrap_result line the shape jas writes: the same keys, each with the
// same JSON kind.
func TestBootstrapResult_MatchesEventLogFixture(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "core", "testdata", "eventlog", "v1.jsonl"))
	assert.NoErr(t, err)
	var fixture map[string]any
	for _, line := range bytes.Split(b, []byte("\n")) {
		var ev map[string]any
		if json.Unmarshal(line, &ev) == nil && ev["type"] == "bootstrap_result" {
			fixture = ev
		}
	}
	if fixture == nil {
		t.Fatal("no bootstrap_result line in the fixture")
	}
	rep := newBootstrapReport(scenario.Result{}, false)
	raw, err := json.Marshal(bootstrapResultEvent(rep, scenario.Draft{}, agentsNone))
	assert.NoErr(t, err)
	var real map[string]any
	assert.NoErr(t, json.Unmarshal(raw, &real))
	for _, k := range []string{"v", "id", "parent_id", "seq", "ts", "type"} {
		delete(fixture, k)
	}
	kind := func(v any) string { return fmt.Sprintf("%T", v) }
	for k, v := range real {
		if f, ok := fixture[k]; !ok || kind(f) != kind(v) {
			t.Errorf("fixture %s = %#v, want a %s", k, f, kind(v))
		}
	}
	for k := range fixture {
		if _, ok := real[k]; !ok {
			t.Errorf("fixture has %s, which jas does not write", k)
		}
	}
	if p, _ := fixture["path"].(string); filepath.IsAbs(p) || strings.HasPrefix(p, "/") {
		t.Errorf("fixture path %q: jas writes a repo-relative path", p)
	}
}
