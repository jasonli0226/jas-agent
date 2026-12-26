package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
	"github.com/jasonli0226/jas-agent/settings"
)

// doctorRepo is a project root holding .jas/config.json with body.
func doctorRepo(t *testing.T, body string) string {
	t.Helper()
	root := t.TempDir()
	assert.NoErr(t, os.Mkdir(filepath.Join(root, ".git"), 0o700))
	if body != "" {
		assert.NoErr(t, os.MkdirAll(filepath.Join(root, ".jas"), 0o700))
		assert.NoErr(t, os.WriteFile(filepath.Join(root, ".jas", "config.json"), []byte(body), 0o600))
	}
	return root
}

// writeGlobal writes home's config.json.
func writeGlobal(t *testing.T, home, body string) {
	t.Helper()
	assert.NoErr(t, os.WriteFile(filepath.Join(home, "config.json"), []byte(body), 0o600))
}

type doctorJSON struct {
	OK       bool               `json:"ok"`
	Findings []settings.Finding `json:"findings"`
}

func TestCLI_ConfigDoctorClean(t *testing.T) {
	home := t.TempDir()
	writeGlobal(t, home, `{"provider":"ollama","model":"`+settings.CatalogModels()[0]+`"}`)
	out, errOut, code := runJas(t, []string{"JAS_HOME=" + home}, "config", "doctor")
	assert.Eq(t, code, 0)
	assert.Eq(t, errOut, "")
	if !strings.HasSuffix(strings.TrimSpace(out), "no problems found") {
		t.Fatalf("stdout: %q", out)
	}
}

func TestCLI_ConfigDoctorFresh(t *testing.T) {
	out, errOut, code := runJas(t, nil, "config", "doctor")
	assert.Eq(t, code, 2)
	assert.Contains(t, out, "fail  model")
	assert.Contains(t, out, "jas config init")
	assert.NotContains(t, errOut, "panic")
}

func TestCLI_ConfigDoctorJSON(t *testing.T) {
	home := t.TempDir()
	writeGlobal(t, home, `{"provider":"ollama","model":"`+settings.CatalogModels()[0]+`","aprove":"shell"}`)
	out, _, code := runJas(t, []string{"JAS_HOME=" + home}, "config", "doctor", "--json")
	assert.Eq(t, code, 0)
	var rep doctorJSON
	assert.NoErr(t, json.Unmarshal([]byte(out), &rep))
	if !rep.OK || len(rep.Findings) != 1 || rep.Findings[0].Key != "aprove" || rep.Findings[0].Level != settings.LevelWarn {
		t.Fatalf("report: %+v", rep)
	}

	writeGlobal(t, home, `{"provider":"ollama","model":"`+settings.CatalogModels()[0]+`"}`)
	out, _, code = runJas(t, []string{"JAS_HOME=" + home}, "config", "doctor", "--json")
	assert.Eq(t, code, 0)
	assert.Contains(t, out, `"findings": []`)
}

func TestCLI_ConfigDoctorMalformedFile(t *testing.T) {
	home := t.TempDir()
	writeGlobal(t, home, `{"provider":"ollama","model":"m","aprove":"shell"}`)
	root := doctorRepo(t, "{")
	out, _, code := runJasIn(t, root, []string{"JAS_HOME=" + home}, "config", "doctor", "--json")
	assert.Eq(t, code, 2)
	var rep doctorJSON
	assert.NoErr(t, json.Unmarshal([]byte(out), &rep))
	var bad, typo bool
	for _, f := range rep.Findings {
		bad = bad || (f.Level == settings.LevelFail && f.File == filepath.Join(".jas", "config.json"))
		typo = typo || f.Key == "aprove"
	}
	if rep.OK || !bad || !typo {
		t.Fatalf("report: %+v", rep)
	}
}

func TestCLI_ConfigDoctorRedactsSecrets(t *testing.T) {
	const key = "sk-doctor-0123456789abcdef"
	home := t.TempDir()
	writeGlobal(t, home, `{"provider":"ollama","model":"`+key+`","approve":"`+key+`"}`)
	env := []string{"JAS_HOME=" + home, "JAS_API_KEY=" + key}
	for _, args := range [][]string{{"config", "doctor"}, {"config", "doctor", "--json"}} {
		out, errOut, _ := runJas(t, env, args...)
		assert.NotContains(t, out, key)
		assert.NotContains(t, errOut, key)
	}
}

func TestCLI_ConfigDoctorReadOnly(t *testing.T) {
	home := t.TempDir()
	writeGlobal(t, home, `{"provider":"ollama","model":"m"}`)
	root := doctorRepo(t, `{"approve":"shell"}`)
	before := snapshot(t, home, root)
	out, _, _ := runJasIn(t, root, []string{"JAS_HOME=" + home}, "config", "doctor")
	assert.Contains(t, out, "--trust-project")
	if after := snapshot(t, home, root); !bytes.Equal(before, after) {
		t.Fatalf("doctor changed files:\nbefore %s\nafter  %s", before, after)
	}
}

// snapshot lists every file under dirs with its bytes, so any write shows.
func snapshot(t *testing.T, dirs ...string) []byte {
	t.Helper()
	var b bytes.Buffer
	for _, d := range dirs {
		err := filepath.WalkDir(d, func(p string, e os.DirEntry, err error) error {
			if err != nil || e.IsDir() {
				return err
			}
			data, err := os.ReadFile(p)
			b.WriteString(p + "\n")
			b.Write(data)
			return err
		})
		assert.NoErr(t, err)
	}
	return b.Bytes()
}

func TestCLI_ConfigDoctorUsage(t *testing.T) {
	for _, args := range [][]string{{"config", "doctor", "--local"}, {"config", "doctor", "extra"}} {
		_, _, code := runJas(t, nil, args...)
		assert.Eq(t, code, 2)
	}
}

func TestCLI_ConfigDoctorHidesProfileName(t *testing.T) {
	const name = "secretprofile123"
	home := t.TempDir()
	writeGlobal(t, home, `{"provider":"ollama","model":"`+settings.CatalogModels()[0]+`","profile":"`+name+`"}`)
	out, errOut, code := runJas(t, []string{"JAS_HOME=" + home}, "config", "doctor")
	assert.Eq(t, code, 0)
	assert.Contains(t, out, "jas profile list")
	assert.NotContains(t, out+errOut, name)

	out, errOut, code = runJas(t, []string{"JAS_HOME=" + home, "JAS_PROFILE=" + name}, "config", "doctor")
	assert.Eq(t, code, 2)
	assert.Contains(t, out, "fail  profile")
	assert.NotContains(t, out+errOut, name)
	assert.NotContains(t, out, "(exit 2)")
}

// A profile chain that does not load drops its layers, so "no model is set"
// would be wrong when the profile sets the model; only the profile fails.
func TestCLI_ConfigDoctorBrokenProfileSkipsResolved(t *testing.T) {
	home := t.TempDir()
	writeGlobal(t, home, `{"provider":"ollama","profile":"p"}`)
	dir := filepath.Join(home, "profiles", "p")
	assert.NoErr(t, os.MkdirAll(dir, 0o700))
	assert.NoErr(t, os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"model":"m"}`), 0o600))
	assert.NoErr(t, os.WriteFile(filepath.Join(dir, "profile.yaml"), []byte("extends: missing\n"), 0o600))
	out, _, code := runJas(t, []string{"JAS_HOME=" + home}, "config", "doctor")
	assert.Eq(t, code, 2)
	assert.Contains(t, out, "fail  profile")
	assert.NotContains(t, out, "no model is set")
}
