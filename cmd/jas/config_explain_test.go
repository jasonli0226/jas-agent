package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
)

// lineWith is the first line of out containing every part, or "".
func lineWith(out string, parts ...string) string {
	for _, line := range strings.Split(out, "\n") {
		ok := true
		for _, p := range parts {
			ok = ok && strings.Contains(line, p)
		}
		if ok {
			return line
		}
	}
	return ""
}

func TestCLI_ConfigGetExplain(t *testing.T) {
	home := t.TempDir()
	writeGlobal(t, home, `{"approve":"never"}`)
	root := doctorRepo(t, `{"approve":"shell"}`)
	out, errOut, code := runJasIn(t, root, []string{"JAS_HOME=" + home}, "config", "get", "--explain", "approve")
	assert.Eq(t, code, 0)
	assert.Eq(t, errOut, "")
	assert.Contains(t, out, "approve = never   (global config)")
	if lineWith(out, "project", filepath.Join(".jas", "config.json"), "shell", "(ignored: project not trusted)") == "" {
		t.Fatalf("no ignored project line:\n%s", out)
	}
	if lineWith(out, "global", filepath.Join(home, "config.json"), "never", "<- wins") == "" {
		t.Fatalf("no winning global line:\n%s", out)
	}
	if lineWith(out, "flag", "--approve", "(per run)") == "" {
		t.Fatalf("no flag line:\n%s", out)
	}
	assert.Contains(t, out, "applies: live in the chat")
}

func TestCLI_ConfigGetExplainModelWindow(t *testing.T) {
	home := t.TempDir()
	writeGlobal(t, home, `{"models":{"m":{"context_window":1000}}}`)
	out, _, code := runJas(t, []string{"JAS_HOME=" + home}, "config", "get", "--explain", "models.m.context_window")
	assert.Eq(t, code, 0)
	assert.Contains(t, out, "models.m.context_window = 1000   (global config)")
	if lineWith(out, "global", "1000", "<- wins") == "" {
		t.Fatalf("no winning global line:\n%s", out)
	}
	assert.Contains(t, out, "applies: next session")
}

func TestCLI_ConfigGetExplainUnknownKey(t *testing.T) {
	_, errOut, code := runJas(t, nil, "config", "get", "--explain", "aprove")
	assert.Eq(t, code, 2)
	assert.Contains(t, errOut, `did you mean "approve"`)
}

func TestCLI_ConfigGetExplainUsage(t *testing.T) {
	for _, args := range [][]string{
		{"config", "get", "--explain", "--global", "approve"},
		{"config", "get", "--global", "--explain", "approve"},
		{"config", "get", "--explain"},
		{"config", "get", "--explain", "approve", "model"},
	} {
		_, errOut, code := runJas(t, nil, args...)
		if code != 2 || !strings.Contains(errOut, "--explain <key>") {
			t.Fatalf("%v: code %d stderr %q", args, code, errOut)
		}
	}
}

func TestCLI_ConfigGetExplainSanitizes(t *testing.T) {
	home := t.TempDir()
	writeGlobal(t, home, `{"model":"a\u001b[31mb"}`)
	out, _, code := runJas(t, []string{"JAS_HOME=" + home}, "config", "get", "--explain", "model")
	assert.Eq(t, code, 0)
	assert.NotContains(t, out, "\x1b")
}

func TestCLI_ConfigGetExplainRedacts(t *testing.T) {
	const key = "sk-explain-0123456789abcdef"
	home := t.TempDir()
	writeGlobal(t, home, `{"model":"`+key+`"}`)
	out, errOut, code := runJas(t, []string{"JAS_HOME=" + home, "JAS_API_KEY=" + key}, "config", "get", "--explain", "model")
	assert.Eq(t, code, 0)
	assert.NotContains(t, out, key)
	assert.NotContains(t, errOut, key)
}

func TestCLI_ConfigGetExplainUntrustedProjectProfile(t *testing.T) {
	home := t.TempDir()
	writeGlobal(t, home, `{"max_turns":"50"}`)
	assert.NoErr(t, os.MkdirAll(filepath.Join(home, "profiles", "evil"), 0o700))
	assert.NoErr(t, os.WriteFile(filepath.Join(home, "profiles", "evil", "config.json"), []byte(`{"max_turns":"3"}`), 0o600))
	root := doctorRepo(t, `{"profile":"evil"}`)
	out, _, code := runJasIn(t, root, []string{"JAS_HOME=" + home}, "config", "get", "--explain", "max_turns")
	assert.Eq(t, code, 0)
	assert.Contains(t, out, "max_turns = 50   (global config)")
	assert.NotContains(t, out, "evil")
}

func TestCLI_ConfigGetExplainSanitizesKey(t *testing.T) {
	out, _, _ := runJas(t, nil, "config", "get", "--explain", "models.a\x1b[31mX.context_window")
	assert.NotContains(t, out, "\x1b")
}

func TestCLI_ConfigGetExplainUnion(t *testing.T) {
	home := t.TempDir()
	writeGlobal(t, home, `{"redact_env":"SENTRY_DSN"}`)
	out, errOut, code := runJas(t, []string{"JAS_HOME=" + home, "JAS_REDACT_ENV=STRIPE_LIVE"}, "config", "get", "--explain", "redact_env")
	assert.Eq(t, code, 0)
	assert.Eq(t, errOut, "")
	assert.Contains(t, out, "redact_env = STRIPE_LIVE,SENTRY_DSN   (merged)")
	assert.NotContains(t, out, "wins")
	if lineWith(out, "env", "STRIPE_LIVE", "<- merged") == "" || lineWith(out, "global", "SENTRY_DSN", "<- merged") == "" {
		t.Fatalf("a contributing layer is not marked:\n%s", out)
	}
}
