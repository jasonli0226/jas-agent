package main

import (
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
)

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
