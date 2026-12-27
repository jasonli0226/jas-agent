package core

import (
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// envSecretMinLen applies to redact_env names too: exact values are replaced
// everywhere, so a short value such as CI=true would mask every "true".
const envSecretMinLen = 8

var envSecretComponents = []string{"TOKEN", "SECRET", "PASSWORD", "PASSWD", "CREDENTIAL", "APIKEY", "KEY"}

// envLocatorSuffixes end names that hold where a secret lives, not the secret
// (SSH_KEY_PATH, ACTIONS_ID_TOKEN_REQUEST_URL); a URL password is still
// caught by urlSecrets.
var envLocatorSuffixes = []string{"PATH", "FILE", "DIR", "SOCK", "URL", "HOST"}

// envBaseNames are variables whose values (paths, locale, user name) appear
// in ordinary output; a secret-named variable holding the same value is skipped.
var envBaseNames = []string{"PATH", "HOME", "USER", "LANG", "TERM", "TMPDIR", "PWD", "SHELL"}

// gpgFingerprintRe matches a v4 key fingerprint. The official Python images
// publish the release signer's in GPG_KEY; it is public, not a secret.
var gpgFingerprintRe = regexp.MustCompile(`^[0-9A-Fa-f]{40}$`)

// EnvSecrets returns the values in environ to redact exactly: values of
// secret-named variables that are long and random enough, values of the
// variables named in extraNames (case-insensitive), and the full URL and
// password of any value that is a URL with a password.
func EnvSecrets(environ, extraNames []string) []string {
	extra := upperSet(extraNames)
	base := map[string]bool{}
	for _, kv := range environ {
		if name, v, ok := strings.Cut(kv, "="); ok && slices.Contains(envBaseNames, name) && v != "" {
			base[v] = true
		}
	}
	var out []string
	add := func(v string) {
		if !base[v] {
			out = append(out, v)
		}
	}
	for _, kv := range environ {
		name, v, ok := strings.Cut(kv, "=")
		if !ok || v == "" {
			continue
		}
		if secretEnvValue(name, v, extra) {
			add(v)
		}
		for _, s := range urlSecrets(v) {
			add(s)
		}
	}
	return out
}

// EnvURLMasks maps each URL with a password in environ to the same URL with
// only the password masked. A URL that is also the value of a secret-named
// variable, or of one in extraNames, is left out: it is redacted whole.
func EnvURLMasks(environ, extraNames []string) map[string]string {
	extra := upperSet(extraNames)
	masks := map[string]string{}
	whole := map[string]bool{}
	for _, kv := range environ {
		name, v, ok := strings.Cut(kv, "=")
		if !ok || v == "" {
			continue
		}
		if secretEnvValue(name, v, extra) {
			whole[v] = true
		}
		if len(urlSecrets(v)) > 0 {
			masks[v] = maskURLPassword(v)
		}
	}
	for v := range whole {
		delete(masks, v)
	}
	return masks
}

// maskURLPassword expects a URL urlSecrets accepts. The user name cannot hold
// a colon, so the first match is the userinfo's password.
func maskURLPassword(v string) string {
	return strings.Replace(v, ":"+rawPassword(v)+"@", ":"+mark("url_password")+"@", 1)
}

func upperSet(names []string) map[string]bool {
	set := map[string]bool{}
	for _, n := range names {
		set[strings.ToUpper(strings.TrimSpace(n))] = true
	}
	return set
}

// secretEnvValue reports whether v is redacted whole because of its
// variable's name.
func secretEnvValue(name, v string, extra map[string]bool) bool {
	if len(v) < envSecretMinLen {
		return false
	}
	upper := strings.ToUpper(name)
	switch {
	case extra[upper]:
		return true
	case upper == "GPG_KEY" && gpgFingerprintRe.MatchString(v):
		return false
	}
	return secretEnvName(upper) && !looksLikePath(v) && shannon(v) >= assignMinEntropy
}

// secretEnvName matches whole underscore-separated components, so
// TOKENS_PER_MINUTE and SECRETS_DIR do not match.
func secretEnvName(upper string) bool {
	parts := strings.Split(upper, "_")
	if slices.Contains(envLocatorSuffixes, parts[len(parts)-1]) {
		return false
	}
	if strings.Contains(upper, "API_KEY") || strings.Contains(upper, "PRIVATE_KEY") {
		return true
	}
	for _, c := range parts {
		if slices.Contains(envSecretComponents, c) {
			return true
		}
	}
	return false
}

func looksLikePath(v string) bool {
	return strings.HasPrefix(v, "/") || strings.HasPrefix(v, "~/") || strings.HasPrefix(v, "./")
}

// urlSecrets returns v and its password, as written and percent-decoded,
// when v is a URL with a non-empty password; short passwords are left to
// the URL pattern rule, which needs no exact entry.
func urlSecrets(v string) []string {
	u, err := url.Parse(v)
	if err != nil || u.User == nil || u.Scheme == "" {
		return nil
	}
	pw, ok := u.User.Password()
	raw := rawPassword(v)
	if !ok || pw == "" || !urlPasswordIsSecret(u.User.Username(), pw, raw) {
		return nil
	}
	out := []string{v}
	for _, p := range []string{raw, pw} {
		if len(p) >= envSecretMinLen && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

// urlExamplePasswords are dev and docs defaults; as exact entries they would
// mask the word everywhere.
var urlExamplePasswords = []string{"password", "secret", "changeme", "example"}

// urlPasswordIsSecret applies the pattern rule's skips (user name repeated,
// placeholders) plus example words. No entropy gate: a short real password
// cannot reach it.
func urlPasswordIsSecret(user, pw, raw string) bool {
	return pw != user && !urlPlaceholderRe.MatchString(raw) && !slices.Contains(urlExamplePasswords, strings.ToLower(pw))
}

// rawPassword is the password as written in v, before percent-decoding.
func rawPassword(v string) string {
	_, rest, _ := strings.Cut(v, "://")
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		rest = rest[:i]
	}
	at := strings.LastIndex(rest, "@")
	if at < 0 {
		return ""
	}
	_, pw, _ := strings.Cut(rest[:at], ":")
	return pw
}
