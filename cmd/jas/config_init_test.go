package main

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
)

func TestSafetyChoice(t *testing.T) {
	guarded := map[string]string{"approve": "shell", "sandbox": "auto"}
	careful := map[string]string{"approve": "mutating", "sandbox": "auto"}
	for _, tc := range []struct {
		in   string
		want map[string]string
		ok   bool
	}{
		{"", map[string]string{}, true},
		{"1", map[string]string{}, true},
		{"fast", map[string]string{}, true},
		{"2", guarded, true},
		{"guarded", guarded, true},
		{"3", careful, true},
		{" Careful ", careful, true},
		{"4", nil, false},
		{"x", nil, false},
	} {
		got, ok := safetyChoice(tc.in)
		if ok != tc.ok || (ok && !maps.Equal(got, tc.want)) {
			t.Errorf("safetyChoice(%q) = %v, %v; want %v, %v", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

// initConfig runs jas config init with stdin and returns the saved global
// config, stderr and the exit code.
func initConfig(t *testing.T, home, stdin string) (map[string]any, string, int) {
	t.Helper()
	errOut, code := jasWithStdin(t, home, stdin, "config", "init")
	var cfg map[string]any
	b, err := os.ReadFile(filepath.Join(home, "config.json"))
	assert.NoErr(t, err)
	assert.NoErr(t, json.Unmarshal(b, &cfg))
	return cfg, errOut, code
}

func TestCLI_ConfigInitCareful(t *testing.T) {
	cfg, errOut, code := initConfig(t, t.TempDir(), "ollama\nm\n3\ny\n")
	assert.Eq(t, code, 0)
	assert.Eq(t, cfg["approve"], any("mutating"))
	assert.Eq(t, cfg["sandbox"], any("auto"))
	assert.Eq(t, cfg["web_tools"], any("true"))
	assert.Contains(t, errOut, "How careful should jas be?")
	assert.NotContains(t, errOut, "web tools on:")
	assert.Contains(t, errOut, "Change any of this with /settings")
}

func TestCLI_ConfigInitFastWebNotice(t *testing.T) {
	cfg, errOut, code := initConfig(t, t.TempDir(), "ollama\nm\n\ny\n")
	assert.Eq(t, code, 0)
	_, hasApprove := cfg["approve"]
	_, hasSandbox := cfg["sandbox"]
	if hasApprove || hasSandbox {
		t.Fatalf("fast wrote safety keys: %v", cfg)
	}
	assert.Eq(t, cfg["web_tools"], any("true"))
	assert.Contains(t, errOut, webToolsNotice)
}

func TestCLI_ConfigInitDefaults(t *testing.T) {
	cfg, _, code := initConfig(t, t.TempDir(), "ollama\nm\n")
	assert.Eq(t, code, 0)
	for _, k := range []string{"approve", "sandbox", "web_tools"} {
		if _, ok := cfg[k]; ok {
			t.Fatalf("default init wrote %s: %v", k, cfg)
		}
	}
}

func TestCLI_ConfigInitReasksInvalid(t *testing.T) {
	cfg, errOut, code := initConfig(t, t.TempDir(), "ollama\nm\n9\n2\n\n")
	assert.Eq(t, code, 0)
	assert.Eq(t, cfg["approve"], any("shell"))
	if n := strings.Count(errOut, "How careful should jas be?"); n != 2 {
		t.Fatalf("menu shown %d times:\n%s", n, errOut)
	}
}

func TestCLI_ConfigInitKeepsExistingApprove(t *testing.T) {
	home := t.TempDir()
	writeGlobal(t, home, `{"approve":"mutating"}`)
	cfg, errOut, code := initConfig(t, home, "ollama\nm\n\ny\n")
	assert.Eq(t, code, 0)
	assert.Eq(t, cfg["approve"], any("mutating"))
	assert.NotContains(t, errOut, "web tools on:")
}

func TestCLI_ConfigInitDoctorFailStillSaves(t *testing.T) {
	cfg, errOut, code := initConfig(t, t.TempDir(), "openrouter\n\nz-ai/glm-5.3\n")
	assert.Eq(t, code, 0)
	assert.Eq(t, cfg["model"], any("z-ai/glm-5.3"))
	assert.Contains(t, errOut, "fail")
	assert.Contains(t, errOut, "jas auth add")
}

func TestCLI_ConfigInitKeepsStricterSandbox(t *testing.T) {
	home := t.TempDir()
	writeGlobal(t, home, `{"sandbox":"strict"}`)
	cfg, errOut, code := initConfig(t, home, "ollama\nm\n3\n\n")
	assert.Eq(t, code, 0)
	assert.Eq(t, cfg["sandbox"], any("strict"))
	assert.Eq(t, cfg["approve"], any("mutating"))
	assert.Contains(t, errOut, "keeping sandbox=strict")
}

func TestCLI_ConfigInitWebNoTurnsOff(t *testing.T) {
	home := t.TempDir()
	writeGlobal(t, home, `{"web_tools":"true"}`)
	cfg, errOut, code := initConfig(t, home, "ollama\nm\n\nn\n")
	assert.Eq(t, code, 0)
	if _, ok := cfg["web_tools"]; ok {
		t.Fatalf("web_tools kept after n: %v", cfg)
	}
	assert.Contains(t, errOut, "[Y/n]")
}

func TestCLI_ConfigInitWebOnKeptByEnter(t *testing.T) {
	home := t.TempDir()
	writeGlobal(t, home, `{"web_tools":"true"}`)
	cfg, _, code := initConfig(t, home, "ollama\nm\n\n\n")
	assert.Eq(t, code, 0)
	assert.Eq(t, cfg["web_tools"], any("true"))
}

func TestCLI_ConfigInitNoticeFollowsProfile(t *testing.T) {
	home := t.TempDir()
	writeGlobal(t, home, `{"profile":"p"}`)
	assert.NoErr(t, os.MkdirAll(filepath.Join(home, "profiles", "p"), 0o700))
	assert.NoErr(t, os.WriteFile(filepath.Join(home, "profiles", "p", "config.json"), []byte(`{"approve":"never"}`), 0o600))
	_, errOut, code := initConfig(t, home, "ollama\nm\n\ny\n")
	assert.Eq(t, code, 0)
	assert.NotContains(t, errOut, "web tools on:")
}

func TestCLI_ConfigInitGuardedKeepsCareful(t *testing.T) {
	home := t.TempDir()
	writeGlobal(t, home, `{"approve":"mutating"}`)
	cfg, errOut, code := initConfig(t, home, "ollama\nm\n2\n\n")
	assert.Eq(t, code, 0)
	assert.Eq(t, cfg["approve"], any("mutating"))
	assert.Eq(t, cfg["sandbox"], any("auto"))
	assert.Contains(t, errOut, "keeping approve=mutating")
}

// The web question's default is the value a session here would run with,
// not only the global file's: a profile that turns web tools on shows
// [Y/n], and "no" says the profile still turns them on.
func TestCLI_ConfigInitWebDefaultFollowsProfile(t *testing.T) {
	home := t.TempDir()
	writeGlobal(t, home, `{"profile":"p"}`)
	assert.NoErr(t, os.MkdirAll(filepath.Join(home, "profiles", "p"), 0o700))
	assert.NoErr(t, os.WriteFile(filepath.Join(home, "profiles", "p", "config.json"), []byte(`{"web_tools":"true"}`), 0o600))
	cfg, errOut, code := initConfig(t, home, "ollama\nm\n\nn\n")
	assert.Eq(t, code, 0)
	if _, ok := cfg["web_tools"]; ok {
		t.Fatalf("web_tools written after n: %v", cfg)
	}
	assert.Contains(t, errOut, "[Y/n]")
	assert.Contains(t, errOut, "web_tools stays on: profile config (p) sets it")
}
