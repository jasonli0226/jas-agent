package settings

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
)

const (
	globalPath  = "~/.jas/config.json"
	projectPath = ".jas/config.json"
	localPath   = ".jas/config.local.json"
)

func globalFile(kv ...string) DoctorFile {
	return DoctorFile{Scope: ScopeGlobal, Path: globalPath, File: vals(kv...)}
}

func projectFile(kv ...string) DoctorFile {
	return DoctorFile{Scope: ScopeProject, Path: projectPath, File: vals(kv...)}
}

func localFile(kv ...string) DoctorFile {
	return DoctorFile{Scope: ScopeLocal, Path: localPath, File: vals(kv...)}
}

// doctorOf runs Doctor over trusted files and no env.
func doctorOf(files ...DoctorFile) []Finding {
	return Doctor(DoctorInput{Files: files, Trusted: true, Env: envOf(nil)})
}

// about keeps the findings for key, so effective checks on other keys
// (a missing model) do not disturb a file-level test.
func about(fs []Finding, key string) []Finding {
	var out []Finding
	for _, f := range fs {
		if f.Key == key {
			out = append(out, f)
		}
	}
	return out
}

func one(t *testing.T, fs []Finding, key string) Finding {
	t.Helper()
	got := about(fs, key)
	if len(got) != 1 {
		t.Fatalf("want one finding for %q, got %+v", key, fs)
	}
	return got[0]
}

func TestDoctor_UnknownKeySuggests(t *testing.T) {
	f := one(t, doctorOf(globalFile("aprove", "shell")), "aprove")
	assert.Eq(t, f.Level, LevelWarn)
	assert.Eq(t, f.File, globalPath)
	assert.Contains(t, f.Message, `did you mean "approve"`)
	assert.Eq(t, f.Fix, "jas config unset aprove")
}

func TestDoctor_UnknownFarKeyNoSuggestion(t *testing.T) {
	f := one(t, doctorOf(globalFile("zzzzzz", "1")), "zzzzzz")
	assert.Eq(t, f.Level, LevelWarn)
	assert.NotContains(t, f.Message, "did you mean")
}

func TestDoctor_SchemaIgnored(t *testing.T) {
	fs := doctorOf(globalFile("$schema", "x"), projectFile("$schema", "x"), localFile("$schema", "x"))
	if got := about(fs, "$schema"); len(got) != 0 {
		t.Fatalf("$schema reported: %+v", got)
	}
}

func TestDoctor_RetiredKey(t *testing.T) {
	f := one(t, doctorOf(localFile("farm_bell", "false")), "farm_bell")
	assert.Eq(t, f.Level, LevelInfo)
	assert.Eq(t, f.Fix, "jas config unset --local farm_bell")
}

func TestDoctor_RetiredWeights(t *testing.T) {
	fs := doctorOf(globalFile("cached_token_weight", "0.5", "cache_write_weight", "2"))
	for _, k := range []string{"cached_token_weight", "cache_write_weight"} {
		f := one(t, fs, k)
		assert.Eq(t, f.Level, LevelInfo)
		assert.Eq(t, f.Message, "retired setting, ignored")
		assert.Eq(t, f.Fix, "jas config unset "+k)
	}
}

func TestDoctor_GuardAPIAutoAlone(t *testing.T) {
	if got := about(resolved(nil, nil, "provider", "ollama", "model", CatalogModels()[0], "guard_api", "auto"), "guard_api"); len(got) != 0 {
		t.Fatalf("guard_api=auto reported: %+v", got)
	}
}

func TestDoctor_UserOnlyInProject(t *testing.T) {
	p := projectFile("base_url", "https://h/v1")
	p.File.Providers = map[string]ProviderEntry{"x": {BaseURL: "https://x/v1"}}
	fs := doctorOf(p)
	for _, key := range []string{"base_url", "providers.x.base_url"} {
		f := one(t, fs, key)
		assert.Eq(t, f.Level, LevelWarn)
		assert.Eq(t, f.File, projectPath)
	}
}

func TestDoctor_PresetProviderInLocal(t *testing.T) {
	f := one(t, doctorOf(localFile("provider", "anthropic")), "provider")
	assert.Eq(t, f.Level, LevelWarn)
	assert.Eq(t, f.File, localPath)
	// A legacy preset stays addressable from a repository.
	for _, f := range about(doctorOf(localFile("provider", "openrouter")), "provider") {
		if f.File == localPath {
			t.Fatalf("legacy preset reported: %+v", f)
		}
	}
}

func TestDoctor_ProfileForbidden(t *testing.T) {
	const path = "~/.jas/profiles/ds/config.json"
	prof := DoctorFile{Scope: ScopeProfile, Profile: "ds", Path: path, File: vals("provider", "ollama")}
	parent := DoctorFile{Scope: ScopeProfile, Profile: "base", Parent: true, Path: "~/.jas/profiles/base/config.json", File: vals("base_url", "https://h/v1")}
	fs := doctorOf(parent, prof)
	f := one(t, fs, "provider")
	assert.Eq(t, f.Level, LevelWarn)
	assert.Eq(t, f.File, path)
	assert.Eq(t, f.Fix, "jas config unset --in-profile provider")
	assert.Eq(t, one(t, fs, "base_url").Fix, "JAS_PROFILE=base jas config unset --in-profile base_url")
}

func TestDoctor_InvalidValueHidesValue(t *testing.T) {
	f := one(t, doctorOf(globalFile("approve", "sk-secret-123")), "approve")
	assert.Eq(t, f.Level, LevelFail)
	assert.Eq(t, f.Message, "invalid value for approve (want never|shell|mutating)")
	assert.NotContains(t, fmt.Sprintf("%+v", f), "sk-secret")
}

func TestDoctor_InvalidURLHidesCredentials(t *testing.T) {
	f := one(t, doctorOf(globalFile("base_url", "https://u:p@h/v1")), "base_url")
	assert.Eq(t, f.Level, LevelFail)
	assert.NotContains(t, fmt.Sprintf("%+v", f), "u:p")
}

func TestDoctor_ShadowedInvalidStillFails(t *testing.T) {
	fs := about(doctorOf(globalFile("approve", "nope"), localFile("approve", "shell")), "approve")
	if len(fs) != 1 || fs[0].Level != LevelFail || fs[0].File != globalPath {
		t.Fatalf("want one global fail, got %+v", fs)
	}
}

func TestDoctor_InvalidEnv(t *testing.T) {
	fs := Doctor(DoctorInput{Trusted: true, Env: envOf(map[string]string{"JAS_SANDBOX": "maybe"})})
	f := one(t, fs, "sandbox")
	assert.Eq(t, f.Level, LevelFail)
	assert.Eq(t, f.File, "env JAS_SANDBOX")
	assert.Eq(t, f.Fix, "unset JAS_SANDBOX")
	assert.NotContains(t, f.Message, "maybe")
}

func TestDoctor_BadModelWindow(t *testing.T) {
	g := globalFile()
	g.File.Models = map[string]ModelOverride{"m": {ContextWindow: 0}}
	f := one(t, doctorOf(g), "models.m.context_window")
	assert.Eq(t, f.Level, LevelFail)
}

func TestDoctor_UntrustedProjectInfo(t *testing.T) {
	fs := Doctor(DoctorInput{Files: []DoctorFile{projectFile("approve", "nope")}, HasProject: true, Env: envOf(nil)})
	var infos []Finding
	for _, f := range fs {
		if f.Level == LevelInfo && f.Key == "" {
			infos = append(infos, f)
		}
	}
	if len(infos) != 1 || !strings.Contains(infos[0].Message, "--trust-project") {
		t.Fatalf("want one trust info naming --trust-project, got %+v", fs)
	}
	f := one(t, fs, "approve")
	assert.Eq(t, f.Level, LevelFail)
	assert.Eq(t, f.File, projectPath)
}

func TestRetired_FarmBellListed(t *testing.T) {
	if !slices.Contains(RetiredKeys, "farm_bell") {
		t.Fatal("farm_bell missing from RetiredKeys")
	}
	if _, ok := LookupKey("farm_bell"); ok {
		t.Fatal("a retired key must not be a setting")
	}
}

// resolved runs Doctor with Layers built from the global file, as the CLI does.
func resolved(env map[string]string, auth map[string]AuthEntry, kv ...string) []Finding {
	g := globalFile(kv...)
	return Doctor(DoctorInput{Files: []DoctorFile{g}, Trusted: true, Env: envOf(env), Auth: auth, Layers: Layers{Global: g.File}})
}

func TestDoctor_GuardRulesNoValues(t *testing.T) {
	fs := resolved(nil, nil, "provider", "ollama", "model", CatalogModels()[0], "guard_model", "openrouter/g",
		"guard_deny_at", "0.5", "guard_allow_below", "0.7")
	f := one(t, fs, "guard_deny_at")
	assert.Eq(t, f.Level, LevelFail)
	assert.NotContains(t, f.Message, "0.5")
	assert.NotContains(t, f.Message, "0.7")
}

func TestDoctor_GuardAPIWithoutModel(t *testing.T) {
	f := one(t, resolved(nil, nil, "provider", "ollama", "model", CatalogModels()[0], "guard_api", "chat"), "guard_api")
	assert.Eq(t, f.Level, LevelFail)
	assert.Eq(t, f.File, "global config")
}

func TestDoctor_NoModel(t *testing.T) {
	f := one(t, resolved(nil, nil), "model")
	assert.Eq(t, f.Level, LevelFail)
	assert.Contains(t, f.Fix, "jas config init")
}

func TestDoctor_MissingKey(t *testing.T) {
	f := one(t, resolved(nil, nil, "provider", "openrouter", "model", CatalogModels()[0]), "provider")
	assert.Eq(t, f.Level, LevelFail)
	assert.Eq(t, f.File, "auth.json")
	assert.Eq(t, f.Fix, "jas auth add openrouter")
}

// A threshold pair that breaks the rule blames the key that was set: with
// guard_deny_at at its default, guard_allow_below moved past it.
func TestDoctor_GuardThresholdBlamesSetKey(t *testing.T) {
	fs := resolved(nil, nil, "provider", "ollama", "model", CatalogModels()[0], "guard_model", "g", "guard_allow_below", "0.95")
	f := one(t, fs, "guard_allow_below")
	assert.Eq(t, f.File, "global config")
	assert.Eq(t, len(about(fs, "guard_deny_at")), 0)
}

// A guard problem does not hide the endpoint checks: both show in one run.
func TestDoctor_GuardProblemStillChecksModel(t *testing.T) {
	fs := resolved(nil, nil, "guard_api", "chat")
	assert.Eq(t, one(t, fs, "guard_api").Level, LevelFail)
	assert.Eq(t, one(t, fs, "model").Message, "no model is set")
}

// An invalid value, which the file check reports, does not hide the
// endpoint checks on the other keys.
func TestDoctor_InvalidValueStillChecksKey(t *testing.T) {
	fs := resolved(nil, nil, "provider", "openrouter", "model", CatalogModels()[0], "max_turns", "lots")
	assert.Eq(t, one(t, fs, "max_turns").Level, LevelFail)
	assert.Eq(t, one(t, fs, "provider").File, "auth.json")
}

// With a layer missing (the active profile did not load), the resolved
// checks would judge the wrong values, so Doctor skips them.
func TestDoctor_IncompleteLayersSkipResolved(t *testing.T) {
	g := globalFile()
	fs := Doctor(DoctorInput{Files: []DoctorFile{g}, Trusted: true, Env: envOf(nil), Layers: Layers{Global: g.File}, Incomplete: true})
	assert.Eq(t, len(about(fs, "model")), 0)
}

func TestDoctor_DanglingAuthEnv(t *testing.T) {
	auth := map[string]AuthEntry{"openrouter": {Env: "MY_KEY"}}
	f := one(t, resolved(nil, auth, "provider", "openrouter", "model", CatalogModels()[0]), "provider")
	assert.Eq(t, f.Message, "auth.json refers to an environment variable that is not set")
}

func TestDoctor_OllamaNoKeyOK(t *testing.T) {
	if fs := resolved(nil, nil, "provider", "ollama", "model", CatalogModels()[0]); len(fs) != 0 {
		t.Fatalf("want no findings, got %+v", fs)
	}
}

func TestDoctor_UnknownWindow(t *testing.T) {
	f := one(t, resolved(nil, nil, "provider", "ollama", "model", "no-such-model"), "model")
	assert.Eq(t, f.Level, LevelWarn)
	assert.Eq(t, f.Fix, "jas config set models.<id>.context_window <tokens> (id: jas config get model)")
	g := globalFile("provider", "ollama", "model", "no-such-model")
	g.File.Models = map[string]ModelOverride{"no-such-model": {ContextWindow: 8000}}
	fs := Doctor(DoctorInput{Files: []DoctorFile{g}, Trusted: true, Env: envOf(nil), Layers: Layers{Global: g.File}})
	if len(fs) != 0 {
		t.Fatalf("override set, want no findings, got %+v", fs)
	}
}

func TestDoctor_NoDuplicateForInvalid(t *testing.T) {
	if fs := about(resolved(nil, nil, "provider", "ollama", "model", "m", "approve", "nope"), "approve"); len(fs) != 1 {
		t.Fatalf("want one approve finding, got %+v", fs)
	}
}

func TestValidate_GuardMessagesUnchanged(t *testing.T) {
	for _, c := range []struct {
		kv   []string
		want string
	}{
		{[]string{"guard_api", "chat"}, "guard_api (global config) is set but guard_model is not: set guard_model to enable the guard"},
		{[]string{"guard_fallback_model", "f"}, "guard_fallback_model (global config) is set but guard_model is not: set guard_model to enable the guard"},
		{[]string{"guard_actions", "true"}, "guard_actions (global config) is set but guard_model is not: set guard_model to enable the guard"},
		{[]string{"guard_model", "g", "guard_actions", "true"}, "guard_actions (global config) needs web_tools=true: the guard only runs in sessions with web tools"},
		{[]string{"guard_model", "g", "guard_deny_at", "0.5"}, "guard_deny_at (0.5) must be greater than guard_allow_below (0.6)"},
	} {
		err := Resolve(nil, envOf(nil), Layers{Global: vals(c.kv...)}).Validate()
		if err == nil || err.Error() != c.want {
			t.Errorf("%v: got %v, want %q", c.kv, err, c.want)
		}
	}
}

// A bad value a higher layer overrides does not stop the checks on what a
// session resolves.
func TestDoctor_ShadowedInvalidDoesNotHideKeyCheck(t *testing.T) {
	g := globalFile("provider", "openrouter", "model", CatalogModels()[0], "approve", "nope")
	l := localFile("approve", "shell")
	fs := Doctor(DoctorInput{Files: []DoctorFile{g, l}, Trusted: true, Env: envOf(nil), Layers: Layers{Global: g.File, Local: l.File}})
	assert.Eq(t, one(t, fs, "provider").File, "auth.json")
}

// A key pasted as model, in a shape the redactor does not know, must not
// come back in the window warning.
func TestDoctor_UnknownWindowHidesModel(t *testing.T) {
	const pasted = "a1b2c3d4e5f6a7b8c9d0.ZzYyXxWwVvUu"
	f := one(t, resolved(nil, nil, "provider", "ollama", "model", pasted), "model")
	assert.NotContains(t, fmt.Sprintf("%+v", f), "ZzYyXx")
}

// webSetup is a setup with nothing to report, plus kv.
func webSetup(env map[string]string, kv ...string) []Finding {
	return resolved(env, nil, append([]string{"provider", "ollama", "model", CatalogModels()[0]}, kv...)...)
}

func TestDoctor_WebToolsUnaskedUnconfinedShell(t *testing.T) {
	f := one(t, webSetup(nil, "web_tools", "true", "approve", "never"), "sandbox")
	assert.Eq(t, f.Level, LevelInfo)
	assert.Contains(t, f.Fix, "jas config set sandbox auto")

	fromEnv := webSetup(map[string]string{"JAS_WEB_TOOLS": "true", "JAS_APPROVE": "never"})
	assert.Eq(t, one(t, fromEnv, "sandbox").Level, LevelInfo)
}

// approve=never with sandbox=off is the default setup, and web_tools raises
// a default approve to shell, so neither is reported.
func TestDoctor_NoShellFindingWhenAskedConfinedOrOffline(t *testing.T) {
	for name, kv := range map[string][]string{
		"web tools off":    {"approve", "never"},
		"approve raised":   {"web_tools", "true"},
		"approve shell":    {"web_tools", "true", "approve", "shell"},
		"approve mutating": {"web_tools", "true", "approve", "mutating"},
		"sandbox auto":     {"web_tools", "true", "approve", "never", "sandbox", "auto"},
		"approve invalid":  {"web_tools", "true", "approve", "nope"},
	} {
		if fs := about(webSetup(nil, kv...), "sandbox"); len(fs) != 0 {
			t.Errorf("%s: want no sandbox finding, got %+v", name, fs)
		}
	}
	// The file check already reports an invalid level.
	f := one(t, webSetup(nil, "web_tools", "true", "approve", "never", "sandbox", "nope"), "sandbox")
	assert.Eq(t, f.Level, LevelFail)
}

func TestDoctor_WebToolsWithoutGuard(t *testing.T) {
	f := one(t, webSetup(nil, "web_tools", "true"), "guard_model")
	assert.Eq(t, f.Level, LevelInfo)
	assert.Contains(t, f.Fix, "guard_model")
}

func TestDoctor_NoGuardFindingWhenSetOrOffline(t *testing.T) {
	for name, kv := range map[string][]string{
		"web tools off": nil,
		"guard set":     {"web_tools", "true", "guard_model", "g"},
		"guard set, bad thresholds": {"web_tools", "true", "guard_model", "g",
			"guard_deny_at", "0.5", "guard_allow_below", "0.7"},
	} {
		if fs := about(webSetup(nil, kv...), "guard_model"); len(fs) != 0 {
			t.Errorf("%s: want no guard_model finding, got %+v", name, fs)
		}
	}
}

// The web findings do not depend on a working endpoint.
func TestDoctor_WebFindingsWithoutModel(t *testing.T) {
	fs := resolved(nil, nil, "web_tools", "true", "approve", "never")
	one(t, fs, "model")
	one(t, fs, "sandbox")
	one(t, fs, "guard_model")
}
