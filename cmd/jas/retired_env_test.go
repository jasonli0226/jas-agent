package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
	"github.com/jasonli0226/jas-agent/internal/testutil"
	"github.com/jasonli0226/jas-agent/providers/fake"
)

func TestWarnRetiredEnv(t *testing.T) {
	env := func(m map[string]string) func(string) string {
		return func(k string) string { return m[k] }
	}
	var b bytes.Buffer
	warnRetiredEnv(env(map[string]string{"JAS_CACHED_TOKEN_WEIGHT": "0.5", "JAS_CACHE_WRITE_WEIGHT": "2"}), &b)
	assert.Eq(t, b.String(), "jas: JAS_CACHED_TOKEN_WEIGHT is retired and ignored\njas: JAS_CACHE_WRITE_WEIGHT is retired and ignored\n")

	b.Reset()
	warnRetiredEnv(env(map[string]string{"JAS_CACHE_WRITE_WEIGHT": ""}), &b)
	assert.Eq(t, b.String(), "")
}

func TestCLI_RetiredWeightEnvWarnsOnStderr(t *testing.T) {
	url, _ := testutil.FakeOpenAI(t, []fake.Turn{{Text: "hi"}})
	home := testutil.TempHome(t)
	out, errOut, code := runJas(t, []string{"JAS_MODEL=m", "JAS_BASE_URL=" + url, "JAS_API_KEY=test", "JAS_HOME=" + home,
		"JAS_CACHE_WRITE_WEIGHT=2"}, "run", "--json", "say hi")
	assert.Eq(t, code, 0)
	assert.Eq(t, strings.Count(errOut, "jas: JAS_CACHE_WRITE_WEIGHT is retired and ignored"), 1)
	assert.NotContains(t, out, "retired")
}
