package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/internal/assert"
	"github.com/jasonli0226/jas-agent/settings"
)

func newRedactor(keys ...string) *core.Redactor {
	return redactorFor(os.Environ(), nil, keys...)
}

func TestRedactorFor_LongestFirst(t *testing.T) {
	short, long := "xK9#mQ2$vL7p", "xK9#mQ2$vL7pR4zW!!"
	r := redactorFor([]string{"A_TOKEN=" + short, "B_TOKEN=" + long}, nil)
	got := r.Redact("x " + long + " y")
	assert.Eq(t, got, "x [REDACTED:exact] y")
	assert.NotContains(t, got, "R4zW")
}

func TestRedactorFor_RedactEnv(t *testing.T) {
	env := []string{"SENTRY_DSN=abcd1234"}
	assert.Eq(t, redactorFor(env, []string{"SENTRY_DSN"}).Redact("dsn abcd1234"), "dsn [REDACTED:exact]")
	assert.Eq(t, redactorFor(env, nil).Redact("dsn abcd1234"), "dsn abcd1234")
}

func TestRedactorFor_KeysKept(t *testing.T) {
	r := redactorFor(nil, nil, "sk-key-value", "")
	assert.Eq(t, strings.Count(r.Redact("a sk-key-value b"), "[REDACTED:exact]"), 1)
}

func TestErrorRedactor_EnvSecret(t *testing.T) {
	const v = "Zq8#Lp3$Wn5vXk2!Rt"
	t.Setenv("GITHUB_TOKEN", v)
	t.Setenv("JAS_HOME", t.TempDir())
	saved := reportRedactor
	reportRedactor = nil
	t.Cleanup(func() { reportRedactor = saved })
	assert.Eq(t, errorRedactor().Redact("tok "+v), "tok [REDACTED:exact]")
}

// Outside a session redact_env comes from the env, the global file and the
// profile chain. Project files are never read: no trust decision covers them.
func TestErrorRedactor_RedactEnvLayers(t *testing.T) {
	home, root := t.TempDir(), t.TempDir()
	write := func(path, body string) {
		t.Helper()
		assert.NoErr(t, os.MkdirAll(filepath.Dir(path), 0o700))
		assert.NoErr(t, os.WriteFile(path, []byte(body), 0o600))
	}
	write(settings.GlobalConfigPath(home), `{"redact_env":"V_GLOBAL","profile":"c"}`)
	write(filepath.Join(home, "profiles", "c", settings.ProfileMetaFile), "extends: p\n")
	write(settings.ProfileConfigPath(home, "c"), `{"redact_env":"V_CHILD"}`)
	write(settings.ProfileConfigPath(home, "p"), `{"redact_env":"V_PARENT"}`)
	write(settings.ProjectConfigPath(root), `{"redact_env":"V_PROJECT"}`)
	write(settings.LocalConfigPath(root), `{"redact_env":"V_LOCAL"}`)
	t.Chdir(root)
	t.Setenv("JAS_HOME", home)
	t.Setenv("JAS_REDACT_ENV", "V_ENV")
	for _, n := range []string{"ENV", "GLOBAL", "CHILD", "PARENT", "PROJECT", "LOCAL"} {
		t.Setenv("V_"+n, "value-"+n)
	}
	saved := reportRedactor
	reportRedactor = nil
	t.Cleanup(func() { reportRedactor = saved })

	const all = "value-ENV value-GLOBAL value-CHILD value-PARENT value-PROJECT value-LOCAL"
	const x = "[REDACTED:exact]"
	assert.Eq(t, errorRedactor().Redact(all), strings.Join([]string{x, x, x, x, "value-PROJECT value-LOCAL"}, " "))

	// A profile that does not load must not lose the other layers' names.
	write(settings.ProfileConfigPath(home, "c"), `{broken`)
	assert.Eq(t, errorRedactor().Redact("value-ENV value-GLOBAL"), x+" "+x)
}

func TestRedactorFor_EnvURLKeepsHost(t *testing.T) {
	const x = "[REDACTED:url_password]"
	for _, c := range []struct{ url, want string }{
		{"postgres://app:hunter2pass@db.prod:5432/orders", "postgres://app:" + x + "@db.prod:5432/orders"},
		{"postgres://app:p,w@db.prod/orders", "postgres://app:" + x + "@db.prod/orders"},
		{"postgres://app:p'w@db.prod/orders", "postgres://app:" + x + "@db.prod/orders"},
		{"postgres://u@h:pw@db.prod/orders", "postgres://u@h:" + x + "@db.prod/orders"},
	} {
		r := redactorFor([]string{"DATABASE_URL=" + c.url}, nil)
		got := r.Redact("DATABASE_URL=" + c.url + " ok")
		assert.Eq(t, got, "DATABASE_URL="+c.want+" ok")
		assert.Eq(t, r.Redact(got), got)
	}
}

func TestRedactorFor_ListedURLRedactedWhole(t *testing.T) {
	const db = "postgres://app:hunter2pass@db.prod:5432/orders"
	r := redactorFor([]string{"DATABASE_URL=" + db}, []string{"DATABASE_URL"})
	assert.Eq(t, r.Redact("at "+db), "at [REDACTED:exact]")
}
