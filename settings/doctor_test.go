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
