package settings

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
)

func authPath(t *testing.T) string { return filepath.Join(t.TempDir(), "auth.json") }

func TestAuth_FileMode0600(t *testing.T) {
	p := authPath(t)
	assert.NoErr(t, AuthAdd(p, "openrouter", AuthEntry{Key: "k1"}, envOf(nil)))
	info, err := os.Stat(p)
	assert.NoErr(t, err)
	assert.Perm(t, info.Mode(), 0o600)
	if runtime.GOOS == "windows" {
		return // no unix permission bits to check
	}
	assert.NoErr(t, os.Chmod(p, 0o644))
	_, err = LoadAuth(p)
	if err == nil {
		t.Fatal("want permission error")
	}
	assert.Contains(t, err.Error(), "chmod 600 "+p)
}

func TestAuth_ResolveOrder(t *testing.T) {
	auth := map[string]AuthEntry{
		"openrouter": {Key: "stored"},
		"custom":     {Env: "MY_KEY"},
	}
	k, src, err := ResolveKey("openrouter", envOf(map[string]string{"JAS_API_KEY": "envkey"}), auth)
	assert.NoErr(t, err)
	assert.Eq(t, k, "stored")
	assert.Eq(t, src, Source("auth.json"))

	k, _, err = ResolveKey("custom", envOf(map[string]string{"MY_KEY": "viaref"}), auth)
	assert.NoErr(t, err)
	assert.Eq(t, k, "viaref")

	k, _, err = ResolveKey("openrouter", envOf(nil), auth)
	assert.NoErr(t, err)
	assert.Eq(t, k, "stored")

	k, _, err = ResolveKey("ollama", envOf(nil), nil)
	assert.NoErr(t, err)
	assert.Eq(t, k, "")

	_, _, err = ResolveKey("openrouter", envOf(nil), nil)
	if err == nil {
		t.Fatal("want error")
	}
	assert.Contains(t, err.Error(), "jas auth add openrouter")
}

func TestAuth_ListNeverPrintsValues(t *testing.T) {
	p := authPath(t)
	assert.NoErr(t, AuthAdd(p, "openrouter", AuthEntry{Key: "sk-super-secret"}, envOf(nil)))
	assert.NoErr(t, AuthAdd(p, "custom", AuthEntry{Env: "FOO_KEY"}, envOf(nil)))
	m, err := LoadAuth(p)
	assert.NoErr(t, err)
	out := strings.Join(AuthList(m, envOf(nil)), "\n")
	assert.NotContains(t, out, "sk-super-secret")
	assert.Contains(t, out, "openrouter")
	assert.Contains(t, out, "FOO_KEY")
}

func TestAuth_NoPlaintextKeys(t *testing.T) {
	p := authPath(t)
	env := envOf(map[string]string{"JAS_NO_PLAINTEXT_KEYS": "1"})
	if err := AuthAdd(p, "openrouter", AuthEntry{Key: "k"}, env); err == nil {
		t.Fatal("literal key should be refused")
	}
	assert.NoErr(t, AuthAdd(p, "openrouter", AuthEntry{Env: "OR_KEY"}, env))
}

func TestAuth_RotateReplacesKey(t *testing.T) {
	p := authPath(t)
	assert.NoErr(t, AuthAdd(p, "openrouter", AuthEntry{Key: "old-key"}, envOf(nil)))
	assert.NoErr(t, AuthRotate(p, "openrouter", "new-key", envOf(nil)))
	m, err := LoadAuth(p)
	assert.NoErr(t, err)
	k, _, err := ResolveKey("openrouter", envOf(nil), m)
	assert.NoErr(t, err)
	assert.Eq(t, k, "new-key")
	b, _ := os.ReadFile(p)
	assert.NotContains(t, string(b), "old-key")
	info, _ := os.Stat(p)
	assert.Perm(t, info.Mode(), 0o600)
	if err := AuthRotate(p, "nobody", "x", envOf(nil)); err == nil {
		t.Fatal("rotate unknown provider should fail")
	}
}

func TestAuth_KeylessProviders(t *testing.T) {
	for _, p := range []string{"ollama", "custom", ""} {
		k, _, err := ResolveKey(p, envOf(nil), nil)
		assert.NoErr(t, err)
		assert.Eq(t, k, "")
	}
}

func TestAuth_EnvNameValidated(t *testing.T) {
	const secret = "sk-or-v1-abcdef"
	err := AuthAdd(authPath(t), "openrouter", AuthEntry{Env: secret}, envOf(nil))
	if err == nil {
		t.Fatal("secret-looking env name should be rejected")
	}
	assert.NotContains(t, err.Error(), secret)
	assert.NoErr(t, ValidEnvName("OPENROUTER_API_KEY"))
	assert.NoErr(t, ValidEnvName("$OPENROUTER_API_KEY"))
}

func TestResolveKey_Precedence(t *testing.T) {
	cases := []struct {
		name, provider string
		auth           map[string]AuthEntry
		env            map[string]string
		key            string
		src            Source
		errHas         []string
	}{
		{name: "auth literal beats JAS_API_KEY", provider: "openai",
			auth: map[string]AuthEntry{"openai": {Key: "lit"}}, env: map[string]string{"JAS_API_KEY": "jas"},
			key: "lit", src: "auth.json"},
		{name: "auth env ref beats preset var and JAS_API_KEY", provider: "openai",
			auth: map[string]AuthEntry{"openai": {Env: "MY_KEY"}}, env: map[string]string{"MY_KEY": "ref", "OPENAI_API_KEY": "pre", "JAS_API_KEY": "jas"},
			key: "ref", src: "auth.json $MY_KEY"},
		{name: "unset auth env ref fails, no fall-through", provider: "openai",
			auth: map[string]AuthEntry{"openai": {Env: "MY_KEY"}}, env: map[string]string{"OPENAI_API_KEY": "pre", "JAS_API_KEY": "jas"},
			errHas: []string{"refers to $MY_KEY, which is not set"}},
		{name: "preset var beats JAS_API_KEY", provider: "openai",
			env: map[string]string{"OPENAI_API_KEY": "pre", "JAS_API_KEY": "jas"},
			key: "pre", src: "env OPENAI_API_KEY"},
		{name: "JAS_API_KEY for a named endpoint", provider: "my-vllm",
			env: map[string]string{"JAS_API_KEY": "jas"}, key: "jas", src: "env JAS_API_KEY"},
		{name: "required key missing names every source", provider: "anthropic",
			errHas: []string{"jas auth add anthropic", "ANTHROPIC_API_KEY", "JAS_API_KEY"}},
		{name: "keyless preset", provider: "ollama", key: "", src: "none"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			k, src, err := ResolveKey(c.provider, envOf(c.env), c.auth)
			if c.errHas != nil {
				if err == nil {
					t.Fatalf("want error, got key %q", k)
				}
				for _, s := range c.errHas {
					assert.Contains(t, err.Error(), s)
				}
				return
			}
			assert.NoErr(t, err)
			assert.Eq(t, k, c.key)
			assert.Eq(t, src, c.src)
		})
	}
}

func TestAuthList_ShowsPresetEnv(t *testing.T) {
	got := AuthList(nil, envOf(map[string]string{"OPENROUTER_API_KEY": "sk-or-secret"}))
	if len(got) != 1 || got[0] != "openrouter  env $OPENROUTER_API_KEY (preset)" {
		t.Fatalf("AuthList = %q", got)
	}
	got = AuthList(map[string]AuthEntry{"openrouter": {Key: "k"}}, envOf(map[string]string{"OPENROUTER_API_KEY": "x"}))
	if len(got) != 1 || got[0] != "openrouter  auth.json (stored key)" {
		t.Fatalf("a stored entry hides the preset line: %q", got)
	}
}

// JAS_API_KEY may belong to another vendor, so a provider's own key never
// falls back to it.
func TestOwnKey_IgnoresJASAPIKey(t *testing.T) {
	env := envOf(map[string]string{EnvAPIKey: "x"})
	k, src, err := OwnKey("groq", env, nil)
	assert.NoErr(t, err)
	assert.Eq(t, k, "")
	assert.Eq(t, string(src), "none")
	k, _, err = ResolveKey("groq", env, nil)
	assert.NoErr(t, err)
	assert.Eq(t, k, "x")
}
