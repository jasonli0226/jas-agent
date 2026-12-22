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

// emptyGitRepo is a temp git repo with no files.
func emptyGitRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	repo := t.TempDir()
	gitIn(t, repo, "init", "-q")
	return repo
}

// checkRepo is a temp git repo whose .jas/scenario.yaml holds body.
func checkRepo(t *testing.T, body string) string {
	t.Helper()
	repo := emptyGitRepo(t)
	assert.NoErr(t, os.MkdirAll(filepath.Join(repo, ".jas"), 0o755))
	assert.NoErr(t, os.WriteFile(filepath.Join(repo, ".jas", "scenario.yaml"), []byte(body), 0o644))
	return repo
}

// assertNothingWritten fails when --check wrote a draft or ran a command.
func assertNothingWritten(t *testing.T, repo string) {
	t.Helper()
	for _, p := range []string{filepath.Join(".jas", "scenario.draft.yaml"), "ran"} {
		if _, err := os.Stat(filepath.Join(repo, p)); !os.IsNotExist(err) {
			t.Errorf("--check created %s (err %v)", p, err)
		}
	}
}

func TestBootstrapCheck_Valid(t *testing.T) {
	body := "check: touch ran\nedit_check:\n  - glob: \"*.go\"\n    run: touch ran\n"
	repo := checkRepo(t, body)
	out, errOut, code := runJasIn(t, repo, nil, "bootstrap", "--check")
	assert.Eq(t, code, 0)
	assert.Eq(t, errOut, "")
	assert.Eq(t, out, "jas bootstrap: .jas/scenario.yaml is valid\n")
	assert.Eq(t, string(readScenario(t, repo, "scenario.yaml")), body)
	assertNothingWritten(t, repo)
}

func TestBootstrapCheck_Invalid(t *testing.T) {
	repo := checkRepo(t, "check: make\nnope: x\n")
	out, errOut, code := runJasIn(t, repo, nil, "bootstrap", "--check")
	assert.Eq(t, code, 2)
	assert.Eq(t, out, "")
	if !strings.Contains(errOut, ".jas/scenario.yaml") || !strings.Contains(errOut, "nope") {
		t.Errorf("stderr does not name the file and key: %q", errOut)
	}
	assertNothingWritten(t, repo)
}

func TestBootstrapCheck_Absent(t *testing.T) {
	repo := emptyGitRepo(t)
	out, errOut, code := runJasIn(t, repo, nil, "bootstrap", "--check")
	assert.Eq(t, code, 0)
	assert.Eq(t, errOut, "")
	assert.Eq(t, out, "jas bootstrap: no .jas/scenario.yaml\n")
	if _, err := os.Stat(filepath.Join(repo, ".jas")); !os.IsNotExist(err) {
		t.Errorf("--check created .jas (err %v)", err)
	}
}

func TestBootstrapCheck_Subdir(t *testing.T) {
	repo := checkRepo(t, "check: make\n")
	sub := filepath.Join(repo, "a", "b")
	assert.NoErr(t, os.MkdirAll(sub, 0o755))
	out, _, code := runJasIn(t, sub, nil, "bootstrap", "--check")
	assert.Eq(t, code, 0)
	assert.Eq(t, out, "jas bootstrap: .jas/scenario.yaml is valid\n")
}

func TestBootstrapCheck_JSON(t *testing.T) {
	cases := []struct {
		name, body    string
		absent        bool
		code          int
		exists, valid bool
		errHas        string
	}{
		{name: "valid", body: "check: make\n", exists: true, valid: true},
		{name: "invalid", body: "nope: x\n", code: 2, exists: true, errHas: "nope"},
		{name: "absent", absent: true, valid: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			repo := checkRepo(t, c.body)
			if c.absent {
				assert.NoErr(t, os.RemoveAll(filepath.Join(repo, ".jas")))
			}
			out, _, code := runJasIn(t, repo, nil, "bootstrap", "--check", "--json")
			assert.Eq(t, code, c.code)
			var rep struct {
				Path   string `json:"path"`
				Exists bool   `json:"exists"`
				Valid  bool   `json:"valid"`
				Error  string `json:"error"`
			}
			if err := json.Unmarshal([]byte(out), &rep); err != nil {
				t.Fatalf("not one JSON object: %v\n%s", err, out)
			}
			assert.Eq(t, rep.Path, ".jas/scenario.yaml")
			assert.Eq(t, rep.Exists, c.exists)
			assert.Eq(t, rep.Valid, c.valid)
			if c.errHas == "" {
				assert.Eq(t, rep.Error, "")
			} else if !strings.Contains(rep.Error, c.errHas) {
				t.Errorf("error = %q, want it to contain %q", rep.Error, c.errHas)
			}
		})
	}
}

func TestBootstrapCheck_RejectsOtherFlags(t *testing.T) {
	for _, flag := range []string{"--dry-run", "--no-llm", "--trust-project", "--max-tokens=5", "--timeout=1m"} {
		_, errOut, code := runJasIn(t, t.TempDir(), nil, "bootstrap", "--check", flag)
		assert.Eq(t, code, 2)
		if !strings.Contains(errOut, "--check") {
			t.Errorf("%s: stderr = %q", flag, errOut)
		}
	}
}

func TestBootstrapCheck_JSONErrorRedacted(t *testing.T) {
	const key = "sk-check-redact-0123456789abcdef"
	repo := checkRepo(t, key+": x\n")
	out, errOut, code := runJasIn(t, repo, []string{"JAS_API_KEY=" + key}, "bootstrap", "--check", "--json")
	assert.Eq(t, code, 2)
	var rep checkReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("not one JSON object: %v\n%s", err, out)
	}
	if rep.Error == "" || strings.Contains(rep.Error, key) {
		t.Errorf("JSON error not redacted: %q", rep.Error)
	}
	if strings.Contains(errOut, key) {
		t.Errorf("stderr not redacted: %q", errOut)
	}
}

func TestBootstrapCheck_UnreadableCountsAsPresent(t *testing.T) {
	repo := emptyGitRepo(t)
	assert.NoErr(t, os.MkdirAll(filepath.Join(repo, ".jas", "scenario.yaml"), 0o755))
	out, _, code := runJasIn(t, repo, nil, "bootstrap", "--check", "--json")
	assert.Eq(t, code, 2)
	var rep checkReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("not one JSON object: %v\n%s", err, out)
	}
	assert.Eq(t, rep.Exists, true)
	assert.Eq(t, rep.Valid, false)
}

func TestBootstrapCheck_JSONErrorRedactsStoredKey(t *testing.T) {
	const key = "zq9Xk2mV8pLw4Rt7Yb3Nc6Hd"
	repo := checkRepo(t, key+": x\n")
	home := testutil.TempHome(t)
	assert.NoErr(t, settings.SaveAuth(filepath.Join(home, authFile), map[string]settings.AuthEntry{"openrouter": {Key: key}}))
	out, errOut, code := runJasIn(t, repo, []string{"JAS_HOME=" + home}, "bootstrap", "--check", "--json")
	assert.Eq(t, code, 2)
	if strings.Contains(out, key) || strings.Contains(errOut, key) {
		t.Errorf("stored key not redacted: %q %q", out, errOut)
	}
}
