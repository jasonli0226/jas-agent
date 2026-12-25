package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
	"github.com/jasonli0226/jas-agent/internal/testutil"
	"github.com/jasonli0226/jas-agent/providers/fake"
	"github.com/jasonli0226/jas-agent/settings"
)

func TestCLI_MaxTurnsFromStoredConfig(t *testing.T) {
	call := fake.Turn{Calls: []fake.Call{{Name: "ls", Args: `{}`}}}
	url, _ := testutil.FakeOpenAI(t, []fake.Turn{call, call})
	home := t.TempDir()
	env := []string{"JAS_HOME=" + home, "JAS_MODEL=m", "JAS_BASE_URL=" + url, "JAS_API_KEY=k"}
	_, errOut, code := runJas(t, env, "config", "set", "max_turns", "1")
	assert.Eq(t, code, 0)
	_, _, code = runJas(t, env, "run", "task")
	assert.Eq(t, code, 4)
	_ = errOut
}

func TestCLI_ConfigListShowsSources(t *testing.T) {
	home := t.TempDir()
	env := []string{"JAS_HOME=" + home, "JAS_APPROVE=shell"}
	_, _, code := runJas(t, env, "config", "set", "model", "x")
	assert.Eq(t, code, 0)
	out, _, code := runJas(t, env, "config", "list", "--all")
	assert.Eq(t, code, 0)
	assert.Contains(t, out, "approve  shell  (env JAS_APPROVE)")
	assert.Contains(t, out, "model  x  (global config)")
	assert.Contains(t, out, "max_turns  50  (default)")
}

func TestCLI_ConfigGetUnsetAndErrors(t *testing.T) {
	env := []string{"JAS_HOME=" + t.TempDir()}
	runJas(t, env, "config", "set", "models.my-local.context_window", "32768")
	out, _, code := runJas(t, env, "config", "get", "models.my-local.context_window")
	assert.Eq(t, code, 0)
	assert.Eq(t, strings.TrimSpace(out), "32768")
	_, _, code = runJas(t, env, "config", "unset", "models.my-local.context_window")
	assert.Eq(t, code, 0)
	_, _, code = runJas(t, env, "config", "get", "models.my-local.context_window")
	assert.Eq(t, code, 1)
	_, errOut, code := runJas(t, env, "config", "set", "approve", "sometimes")
	assert.Eq(t, code, 2)
	assert.Contains(t, errOut, "never|shell|mutating")
	_, _, code = runJas(t, env, "config", "bogus")
	assert.Eq(t, code, 2)
}

func TestCLI_RunUsesStoredConfig(t *testing.T) {
	url, _ := testutil.FakeOpenAI(t, []fake.Turn{{Text: "stored ok"}})
	home := t.TempDir()
	env := []string{"JAS_HOME=" + home, "MY_PROVIDER_KEY=secret-from-env"}
	for _, args := range [][]string{
		{"config", "set", "model", "z-ai/glm-5.3"},
		{"config", "set", "base_url", url},
		{"auth", "add", "custom", "--env", "MY_PROVIDER_KEY"},
	} {
		_, errOut, code := runJas(t, env, args...)
		if code != 0 {
			t.Fatalf("%v: exit %d: %s", args, code, errOut)
		}
	}
	out, errOut, code := runJas(t, env, "run", "task")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	assert.Contains(t, out, "stored ok")
}

func TestCLI_RunMissingSettingsAreUsageErrors(t *testing.T) {
	env := []string{"JAS_HOME=" + t.TempDir()}
	_, errOut, code := runJas(t, env, "run", "task")
	assert.Eq(t, code, 2)
	assert.Contains(t, errOut, "jas config set model")
	_, errOut, code = runJas(t, append(env, "JAS_MODEL=m", "JAS_PROVIDER=openrouter"), "run", "task")
	assert.Eq(t, code, 2)
	assert.Contains(t, errOut, "jas auth add openrouter")
}

func TestCLI_AuthOnlyKeyIsRedacted(t *testing.T) {
	const key = "zq9plainstoredvalue77"
	repo := t.TempDir()
	assert.NoErr(t, os.WriteFile(filepath.Join(repo, "note.txt"), []byte("the key is "+key+"\n"), 0o644))
	url, _ := testutil.FakeOpenAI(t, []fake.Turn{
		{Calls: []fake.Call{{Name: "shell", Args: `{"command":"cat note.txt"}`}}},
		{Text: "done"},
	})
	home := t.TempDir()
	assert.NoErr(t, os.WriteFile(filepath.Join(home, "auth.json"), []byte(`{"custom":{"key":"`+key+`"}}`), 0o600))
	cmdEnv := []string{"JAS_HOME=" + home, "JAS_MODEL=m", "JAS_BASE_URL=" + url}
	out, errOut, code := runJasIn(t, repo, cmdEnv, "run", "--json", "show note")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	assert.NotContains(t, out, key)
	assert.NotContains(t, errOut, key)
	assert.Contains(t, out, "[REDACTED")
	logs, _ := filepath.Glob(filepath.Join(home, "sessions", "*", "events.jsonl"))
	assert.Eq(t, len(logs), 1)
	b, _ := os.ReadFile(logs[0])
	assert.NotContains(t, string(b), key)
}

func TestCLI_AuthCommands(t *testing.T) {
	home := t.TempDir()
	env := []string{"JAS_HOME=" + home, "OR_KEY=x"}
	_, _, code := runJas(t, env, "auth", "add", "openrouter", "--env", "OR_KEY")
	assert.Eq(t, code, 0)
	out, _, code := runJas(t, env, "auth", "list")
	assert.Eq(t, code, 0)
	assert.Contains(t, out, "openrouter  env $OR_KEY")
	_, _, code = runJas(t, append(env, "JAS_NO_PLAINTEXT_KEYS=1"), "auth", "add", "ollama")
	assert.Eq(t, code, 2)
	_, _, code = runJas(t, env, "auth", "rotate", "custom")
	assert.Eq(t, code, 1)
	_, _, code = runJas(t, env, "auth", "rm", "openrouter")
	assert.Eq(t, code, 0)
	_, _, code = runJas(t, env, "auth", "add", "a/b", "--env", "X")
	assert.Eq(t, code, 2)
}

func TestCLI_AuthAnyProvider(t *testing.T) {
	home := t.TempDir()
	env := []string{"JAS_HOME=" + home}
	for _, name := range []string{"my-vllm", "deepseek"} {
		_, errOut, code := runJas(t, env, "auth", "add", name, "--env", "SOME_KEY")
		if code != 0 {
			t.Fatalf("auth add %s: exit %d: %s", name, code, errOut)
		}
	}
	b, err := os.ReadFile(filepath.Join(home, "auth.json"))
	assert.NoErr(t, err)
	assert.Contains(t, string(b), `"my-vllm"`)
	assert.Contains(t, string(b), `"deepseek"`)
	_, errOut, code := runJas(t, env, "auth", "add", "a/b", "--env", "SOME_KEY")
	assert.Eq(t, code, 2)
	assert.Contains(t, errOut, "must not contain")
	_, errOut, _ = runJas(t, env, "auth")
	assert.NotContains(t, errOut, "providers: openrouter, ollama, custom")
}

func TestCLI_AuthAddWarnsOnUnknownProvider(t *testing.T) {
	home := t.TempDir()
	env := []string{"JAS_HOME=" + home}
	_, errOut, code := runJas(t, env, "auth", "add", "openruter", "--env", "SOME_KEY")
	assert.Eq(t, code, 0)
	assert.Contains(t, errOut, `"openruter" is not a preset or a providers.openruter entry`)
	for _, name := range []string{"deepseek", "my-vllm"} {
		if name == "my-vllm" {
			writeJSON(t, filepath.Join(home, "config.json"), `{"providers":{"my-vllm":{"base_url":"http://x/v1"}}}`)
		}
		_, errOut, code = runJas(t, env, "auth", "add", name, "--env", "SOME_KEY")
		assert.Eq(t, code, 0)
		assert.NotContains(t, errOut, "warning")
	}
}

// listFixture is a jas home whose global config sets a basic key, an advanced
// key, and an advanced key to its own default value.
func listFixture(t *testing.T) (proj string, env []string) {
	proj, home := t.TempDir(), t.TempDir()
	writeJSON(t, filepath.Join(home, "config.json"), `{"provider":"openrouter","max_turns":"80","elide_at":"0.6"}`)
	return proj, []string{"JAS_HOME=" + home}
}

func TestConfig_ListShowsBasicAndChangedKeys(t *testing.T) {
	proj, env := listFixture(t)
	out, _, code := runJasIn(t, proj, env, "config", "list")
	assert.Eq(t, code, 0)
	assert.Contains(t, out, "provider  openrouter  (global config)")
	assert.Contains(t, out, "max_turns  80  (global config)")
	assert.Contains(t, out, "elide_at  0.6  (global config)") // set in a file, so changed
	assert.Contains(t, out, "sandbox  off  (default)")        // basic
	assert.NotContains(t, out, "keep_tool_results")
	assert.NotContains(t, out, "base_url")
	advanced := 0
	for _, k := range settings.Keys {
		if !k.Basic {
			advanced++
		}
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	assert.Eq(t, lines[len(lines)-1], fmt.Sprintf("… %d more at their defaults: jas config list --all", advanced-2))
}

// Changed advanced keys follow every basic key, grouped like the manual.
func TestConfig_ListPutsBasicKeysFirst(t *testing.T) {
	proj, env := listFixture(t)
	out, _, code := runJasIn(t, proj, env, "config", "list")
	assert.Eq(t, code, 0)
	at := func(key string) int { return strings.Index(out, "\n"+key+"  ") }
	assert.Eq(t, at("web_tools") < at("max_turns"), true) // basic before advanced
	assert.Eq(t, at("max_turns") < at("elide_at"), true)  // limits group before context
	assert.Eq(t, at("reasoning_effort") < at("max_turns"), true)
}

func TestConfig_ListAllShowsEveryKey(t *testing.T) {
	proj, env := listFixture(t)
	out, _, code := runJasIn(t, proj, env, "config", "list", "--all")
	assert.Eq(t, code, 0)
	for _, k := range settings.Keys {
		assert.Contains(t, out, k.Name+"  ")
	}
	assert.NotContains(t, out, "more at their defaults")
}

func TestConfig_ListRejectsUnknownArg(t *testing.T) {
	proj, env := listFixture(t)
	_, errOut, code := runJasIn(t, proj, env, "config", "list", "--bogus")
	assert.Eq(t, code, 2)
	assert.Contains(t, errOut, "usage: jas config list [--all]")
}

func TestConfig_ListShowsProviderAPI(t *testing.T) {
	proj, home := t.TempDir(), t.TempDir()
	writeJSON(t, filepath.Join(home, "config.json"), `{"providers":{"deepseek":{"api":"anthropic-messages"},"vllm":{"base_url":"http://x/v1"}}}`)
	out, _, code := runJasIn(t, proj, []string{"JAS_HOME=" + home}, "config", "list")
	assert.Eq(t, code, 0)
	assert.Contains(t, out, "providers.deepseek.api  anthropic-messages  (global config)")
	assert.NotContains(t, out, "providers.deepseek.base_url")
	assert.Contains(t, out, "providers.vllm.base_url  http://x/v1  (global config)")
}

func TestCLI_KeylessCustomRunSendsNoAuthorization(t *testing.T) {
	backend, _ := testutil.FakeOpenAI(t, []fake.Turn{{Text: "keyless ok"}})
	target, _ := url.Parse(backend)
	var sawAuth bool
	proxy := httputil.NewSingleHostReverseProxy(target)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := r.Header["Authorization"]; ok {
			sawAuth = true
		}
		proxy.ServeHTTP(w, r)
	}))
	defer srv.Close()
	out, errOut, code := runJas(t, []string{"JAS_MODEL=m", "JAS_BASE_URL=" + srv.URL}, "run", "task")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	assert.Contains(t, out, "keyless ok")
	if sawAuth {
		t.Fatal("Authorization header sent without a key")
	}
}

func TestCLI_OpenRouterWithoutKeyExits2(t *testing.T) {
	_, errOut, code := runJas(t, []string{"JAS_MODEL=m", "JAS_PROVIDER=openrouter"}, "run", "task")
	assert.Eq(t, code, 2)
	assert.Contains(t, errOut, "jas auth add openrouter")
}

func TestCLI_BadAuthFileDoesNotBlockEnvKey(t *testing.T) {
	url, _ := testutil.FakeOpenAI(t, []fake.Turn{{Text: "fine"}})
	home := t.TempDir()
	assert.NoErr(t, os.WriteFile(filepath.Join(home, "auth.json"), []byte(`{}`), 0o644))
	out, errOut, code := runJas(t, []string{"JAS_HOME=" + home, "JAS_MODEL=m", "JAS_BASE_URL=" + url, "JAS_API_KEY=k"}, "run", "task")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	assert.Contains(t, out, "fine")
}

func TestCLI_AuthEnvRejectsSecretAndDoesNotEcho(t *testing.T) {
	const secret = "sk-or-v1-abcdef123456"
	home := t.TempDir()
	_, errOut, code := runJas(t, []string{"JAS_HOME=" + home}, "auth", "add", "openrouter", "--env", secret)
	assert.Eq(t, code, 2)
	assert.NotContains(t, errOut, secret)
	out, _, _ := runJas(t, []string{"JAS_HOME=" + home}, "auth", "list")
	assert.NotContains(t, out, secret)
}

func TestCLI_RotateChecksPlaintextPolicyFirst(t *testing.T) {
	_, errOut, code := runJas(t, []string{"JAS_HOME=" + t.TempDir(), "JAS_NO_PLAINTEXT_KEYS=1"}, "auth", "rotate", "openrouter")
	assert.Eq(t, code, 2)
	assert.Contains(t, errOut, "JAS_NO_PLAINTEXT_KEYS")
}

func TestCLI_ConfigSetRejectsAPIKey(t *testing.T) {
	home := t.TempDir()
	_, _, code := runJas(t, []string{"JAS_HOME=" + home}, "config", "set", "api_key", "sk-secret")
	assert.Eq(t, code, 2)
	if _, err := os.Stat(filepath.Join(home, "config.json")); err == nil {
		t.Fatal("config.json must not be written")
	}
}

func TestCLI_ConfigSetRejectsCredentialURL(t *testing.T) {
	_, errOut, code := runJas(t, []string{"JAS_HOME=" + t.TempDir()}, "config", "set", "base_url", "https://u:pw123@h/v1")
	assert.Eq(t, code, 2)
	assert.NotContains(t, errOut, "pw123")
}

func TestCLI_JasHomeInsideRootIsDenied(t *testing.T) {
	const key = "zq9homeinrootvalue55"
	repo := t.TempDir()
	home := filepath.Join(repo, "state")
	assert.NoErr(t, os.MkdirAll(home, 0o700))
	assert.NoErr(t, os.WriteFile(filepath.Join(home, "auth.json"), []byte(`{"other":{"key":"`+key+`"}}`), 0o600))
	url, bodies := testutil.FakeOpenAI(t, []fake.Turn{
		{Calls: []fake.Call{{Name: "read", Args: `{"path":"state/auth.json"}`}}},
		{Text: "done"},
	})
	out, errOut, code := runJasIn(t, repo, []string{"JAS_HOME=" + home, "JAS_MODEL=m", "JAS_BASE_URL=" + url}, "run", "--json", "read auth")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	assert.Contains(t, out, "path denied by policy")
	for _, b := range bodies() {
		assert.NotContains(t, string(b), key)
	}
}

func TestCLI_ConfigScopes(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	env := []string{"JAS_HOME=" + home}
	_, _, code := runJasIn(t, repo, env, "config", "set", "--global", "model", "g")
	assert.Eq(t, code, 0)
	_, _, code = runJasIn(t, repo, env, "config", "set", "--project", "approve", "shell")
	assert.Eq(t, code, 0)
	_, _, code = runJasIn(t, repo, env, "config", "set", "--local", "max_turns", "7")
	assert.Eq(t, code, 0)
	// Default write is global.
	_, _, code = runJasIn(t, repo, env, "config", "set", "provider", "custom")
	assert.Eq(t, code, 0)

	b, err := os.ReadFile(filepath.Join(home, "config.json"))
	assert.NoErr(t, err)
	assert.Contains(t, string(b), `"model": "g"`)
	assert.Contains(t, string(b), `"provider": "custom"`)
	b, err = os.ReadFile(filepath.Join(repo, ".jas", "config.json"))
	assert.NoErr(t, err)
	assert.Contains(t, string(b), `"approve": "shell"`)
	b, err = os.ReadFile(filepath.Join(repo, ".jas", "config.local.json"))
	assert.NoErr(t, err)
	assert.Contains(t, string(b), `"max_turns": "7"`)

	out, _, code := runJasIn(t, repo, env, "config", "list")
	assert.Eq(t, code, 0)
	assert.Contains(t, out, "model  g  (global config)")
	assert.Contains(t, out, "approve  shell  (project config)")
	assert.Contains(t, out, "max_turns  7  (local config)")

	out, _, code = runJasIn(t, repo, env, "config", "get", "--project", "approve")
	assert.Eq(t, code, 0)
	assert.Eq(t, strings.TrimSpace(out), "shell")
	_, _, code = runJasIn(t, repo, env, "config", "unset", "--local", "max_turns")
	assert.Eq(t, code, 0)
	out, _, code = runJasIn(t, repo, env, "config", "list", "--all")
	assert.Eq(t, code, 0)
	assert.Contains(t, out, "max_turns  50  (default)")
	// Local overrides project.
	_, _, code = runJasIn(t, repo, env, "config", "set", "--local", "approve", "mutating")
	assert.Eq(t, code, 0)
	out, _, code = runJasIn(t, repo, env, "config", "get", "approve")
	assert.Eq(t, code, 0)
	assert.Eq(t, strings.TrimSpace(out), "mutating")
}
