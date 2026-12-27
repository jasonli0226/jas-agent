package core

import (
	"slices"
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
)

const hiEntropy = "xK9#mQ2$vL7pR4zW"

func TestEnvSecrets_Names(t *testing.T) {
	kept := []string{"GITHUB_TOKEN", "AWS_SECRET_ACCESS_KEY", "NPM_TOKEN", "DB_PASSWORD", "MY_PASSWD",
		"OPENAI_APIKEY", "X_API_KEY", "SSH_PRIVATE_KEY_B64", "GCP_CREDENTIAL", "MAPBOX_KEY", "github_token"}
	for _, n := range kept {
		eqStrings(t, EnvSecrets([]string{n + "=" + hiEntropy}, nil), []string{hiEntropy})
	}
	dropped := []string{"TOKENS_PER_MINUTE", "SECRETS_DIR", "CREDENTIALS_FILE", "TOKENIZER_PATH", "SSH_AUTH_SOCK", "MONKEY"}
	for _, n := range dropped {
		if got := EnvSecrets([]string{n + "=" + hiEntropy}, nil); len(got) != 0 {
			t.Errorf("%s: got %q, want none", n, got)
		}
	}
}

func TestEnvSecrets_Gates(t *testing.T) {
	for _, kv := range []string{"PASSWORD=changeme", "TOKEN=abc123", "CACHE_KEY=/var/cache"} {
		if got := EnvSecrets([]string{kv}, nil); len(got) != 0 {
			t.Errorf("%s: got %q, want none", kv, got)
		}
	}
	home := "/home/u/" + hiEntropy
	got := EnvSecrets([]string{"HOME=" + home, "SOME_SECRET=" + home}, nil)
	assert.Eq(t, len(got), 0)
}

func TestEnvSecrets_Extra(t *testing.T) {
	got := EnvSecrets([]string{"SENTRY_DSN=abcd1234", "STRIPE_LIVE=abc", "CI=true"}, []string{"sentry_dsn", "STRIPE_LIVE", "CI"})
	eqStrings(t, got, []string{"abcd1234"})
}

func TestEnvSecrets_URL(t *testing.T) {
	db := "postgres://app:hunter2pw@db/x"
	got := EnvSecrets([]string{"DATABASE_URL=" + db}, nil)
	slices.Sort(got)
	eqStrings(t, got, []string{"hunter2pw", db})

	redis := "redis://:p%40ss12345@c"
	got = EnvSecrets([]string{"REDIS_URL=" + redis}, nil)
	slices.Sort(got)
	eqStrings(t, got, []string{"p%40ss12345", "p@ss12345", redis})

	proxy := "http://u:short@h"
	eqStrings(t, EnvSecrets([]string{"PROXY=" + proxy}, nil), []string{proxy})
	assert.Eq(t, len(EnvSecrets([]string{"HOMEPAGE=https://example.com"}, nil)), 0)
}

func TestEnvSecrets_CIEnv(t *testing.T) {
	token := "ghs_Zq8Lp3Wn5vXk2bRt9mYc4HjD7sFa1GuE6oNi"
	env := []string{
		"CI=true", "GITHUB_ACTIONS=true", "GITHUB_SHA=8f3b2c1d9e0a7b6c5d4e3f2a1b0c9d8e7f6a5b4c",
		"GITHUB_REF=refs/heads/main", "GITHUB_REPOSITORY=org/repo", "GITHUB_RUN_ID=123456789",
		"GITHUB_WORKSPACE=/home/runner/work/repo/repo", "GITHUB_EVENT_PATH=/home/runner/work/_temp/event.json",
		"GITHUB_SERVER_URL=https://github.com", "GITHUB_API_URL=https://api.github.com",
		"RUNNER_OS=Linux", "RUNNER_ARCH=X64", "RUNNER_TEMP=/home/runner/work/_temp",
		"RUNNER_TOOL_CACHE=/opt/hostedtoolcache", "RUNNER_NAME=GitHub Actions 12",
		"HOME=/home/runner", "PATH=/usr/local/bin:/usr/bin:/bin", "USER=runner", "LANG=C.UTF-8",
		"SHELL=/bin/bash", "PWD=/home/runner/work/repo/repo", "GOPATH=/home/runner/go",
		"GOROOT=/opt/hostedtoolcache/go/1.24/x64", "ImageOS=ubuntu24", "ImageVersion=20261215.1",
		"JAVA_HOME=/usr/lib/jvm/temurin-17", "ANDROID_HOME=/usr/local/lib/android/sdk",
		"DEBIAN_FRONTEND=noninteractive", "XDG_CONFIG_HOME=/home/runner/.config",
		"GITHUB_TOKEN=" + token,
	}
	eqStrings(t, EnvSecrets(env, nil), []string{token})
}

func eqStrings(t *testing.T, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestEnvSecrets_SkipsPathsAndEndpoints(t *testing.T) {
	for _, kv := range []string{
		"SSH_KEY_PATH=/home/jason/.ssh/id_ed25519",
		"TLS_KEY_FILE=/etc/ssl/private/server.key",
		"PASSWORD_STORE_DIR=/home/jason/.password-store",
		"ACTIONS_ID_TOKEN_REQUEST_URL=https://pipelines.actions.githubusercontent.com/abc123XYZ/idtoken",
		"API_KEY=~/keys/" + hiEntropy,
		"MY_SECRET=./" + hiEntropy,
	} {
		if got := EnvSecrets([]string{kv}, nil); len(got) != 0 {
			t.Errorf("%s: got %q, want none", kv, got)
		}
	}
}

func TestEnvSecrets_URLSkipsDevAndPlaceholderPasswords(t *testing.T) {
	for _, kv := range []string{
		"DATABASE_URL=postgres://postgres:postgres@db:5432/app",
		"DATABASE_URL=postgres://user:password@host/db",
		"DATABASE_URL=postgres://app:********@db/x",
		"DATABASE_URL=postgres://app:$DB_PASSWORD@db/x",
	} {
		if got := EnvSecrets([]string{kv}, nil); len(got) != 0 {
			t.Errorf("%s: got %q, want none", kv, got)
		}
	}
}

// GPG_KEY is a public fingerprint in the official Python images; anything
// else, there or under another GPG name, is still a secret.
func TestEnvSecrets_GPGFingerprint(t *testing.T) {
	const fingerprint = "7169605F62C751356D054A26A821E680E5FA6305"
	for _, v := range []string{fingerprint, "7169605f62c751356d054a26a821e680e5fa6305"} {
		assert.Eq(t, len(EnvSecrets([]string{"GPG_KEY=" + v}, nil)), 0)
	}
	eqStrings(t, EnvSecrets([]string{"GPG_KEY=" + fingerprint}, []string{"GPG_KEY"}), []string{fingerprint})
	for _, kv := range []string{
		"GPG_KEY=" + hiEntropy, "GPG_KEY=" + fingerprint + "00", "GPG_PRIVATE_KEY=" + fingerprint,
		"GPG_PASSWORD=" + hiEntropy, "SIGNING_KEY=" + fingerprint,
	} {
		_, v, _ := strings.Cut(kv, "=")
		eqStrings(t, EnvSecrets([]string{kv}, nil), []string{v})
	}
}

func TestEnvURLMasks(t *testing.T) {
	const masked = "[REDACTED:url_password]"
	cases := []struct{ name, url, want string }{
		{"DATABASE_URL", "postgres://app:hunter2pass@db.prod:5432/orders", "postgres://app:" + masked + "@db.prod:5432/orders"},
		{"DATABASE_URL", "postgres://app:p,w@db/x", "postgres://app:" + masked + "@db/x"},
		{"REDIS_URL", "redis://:p%40ss12345@c", "redis://:" + masked + "@c"},
		{"DATABASE_URL", "postgres://pw12:pw12x@db/pw12x", "postgres://pw12:" + masked + "@db/pw12x"},
		{"PROXY", "http://u:a@b:c@h", "http://u:" + masked + "@h"},
		{"PROXY", "postgres://u@h:pw@x", "postgres://u@h:" + masked + "@x"},
	}
	for _, c := range cases {
		got := EnvURLMasks([]string{c.name + "=" + c.url}, nil)
		assert.Eq(t, len(got), 1)
		assert.Eq(t, got[c.url], c.want)
	}
	assert.Eq(t, len(EnvURLMasks([]string{"HOMEPAGE=https://example.com"}, nil)), 0)
}

func TestEnvURLMasks_WholeValueSecretsAreNotMasked(t *testing.T) {
	const db = "postgres://app:hunter2pass@db.prod:5432/orders"
	assert.Eq(t, len(EnvURLMasks([]string{"DB_SECRET=" + db}, nil)), 0)
	assert.Eq(t, len(EnvURLMasks([]string{"DATABASE_URL=" + db}, []string{"database_url"})), 0)
	assert.Eq(t, len(EnvURLMasks([]string{"DB_SECRET=" + db, "DATABASE_URL=" + db}, nil)), 0)
	assert.Eq(t, len(EnvURLMasks([]string{"DATABASE_URL=" + db, "DB_SECRET=" + db}, nil)), 0)
}

// url.Parse rejects these passwords, but database clients accept them.
func TestEnvSecrets_URLPasswordURLParseRejects(t *testing.T) {
	for _, pw := range []string{"p{wlongpass", `p"wlongpass`, "p wlongpass", "p%zzlongpass", "p^wlongpass", "p@w{longpass"} {
		db := "postgres://app:" + pw + "@db/x"
		env := []string{"DATABASE_URL=" + db}
		got := EnvSecrets(env, nil)
		slices.Sort(got)
		want := []string{pw, db}
		slices.Sort(want)
		eqStrings(t, got, want)
		assert.Eq(t, EnvURLMasks(env, nil)[db], "postgres://app:[REDACTED:url_password]@db/x")
	}
	short := `postgres://app:p"{@db/x`
	eqStrings(t, EnvSecrets([]string{"DATABASE_URL=" + short}, nil), []string{short})

	got := EnvSecrets([]string{"DATABASE_URL=postgres://app:p%40{longpass@db/x"}, nil)
	assert.Eq(t, slices.Contains(got, "p@{longpass"), true)
}

func TestEnvSecrets_URLParseRejectsWithoutPassword(t *testing.T) {
	for _, v := range []string{
		"postgres://app:${DB_PASSWORD}@db/x", "postgres://app:{{.Password}}@db/x",
		"postgres://app:{password}@db/x", "postgres://app:<password>@db/x",
		"http://host:port/a@b", "http://h{o:8080/x", "see postgres://app:p{wlongpass@db/x",
		"mysql://root:pa/ss99{@h", "://app:p{wlongpass@db", "http://a:1\nb{c@d",
	} {
		if got := EnvSecrets([]string{"DATABASE_URL=" + v}, nil); len(got) != 0 {
			t.Errorf("%s: got %q, want none", v, got)
		}
	}
}

// The decoded placeholder is template text that may appear anywhere; the URL
// keeps its entry, since someone encoded the password on purpose.
func TestEnvSecrets_URLEncodedPlaceholderIsNotAnEntry(t *testing.T) {
	for raw, decoded := range map[string]string{
		"%7Bpassword%7D": "{password}", "%24%7BDB_PASSWORD%7D": "${DB_PASSWORD}",
		"%24DB_PASSWORD": "$DB_PASSWORD", "%7B%7B.Password%7D%7D": "{{.Password}}",
	} {
		db := "postgres://app:" + raw + "@db/x"
		env := []string{"DATABASE_URL=" + db}
		got := EnvSecrets(env, nil)
		assert.Eq(t, slices.Contains(got, decoded), false)
		assert.Eq(t, slices.Contains(got, db), true)
		assert.Eq(t, EnvURLMasks(env, nil)[db], "postgres://app:[REDACTED:url_password]@db/x")
	}
}
