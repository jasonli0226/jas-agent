package core

import (
	"math"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/bmatcuk/doublestar/v4"
)

// RedactedMarker prefixes every replacement; write and edit refuse content
// containing it (a model that saw a redacted value must not write it back).
const RedactedMarker = "[REDACTED:"

const (
	assignMinEntropy = 3.5
	// identMaxLen bounds the code-identifier exemption: a long letters-only
	// value is more likely a secret than a symbol name.
	identMaxLen = 40
)

// codeValueRes match values that look high-entropy but are source code, as in
// `tok := ctx.NextToken`: identifiers (letters and underscores only), dotted
// paths, and CamelCase names (digits allowed inside acronyms).
var codeValueRes = []*regexp.Regexp{
	regexp.MustCompile(`^[A-Za-z_][A-Za-z_]*$`),
	regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(?:\.[A-Za-z_][A-Za-z0-9_]*)+$`),
	regexp.MustCompile(`^(?:[A-Z][a-z]{2,}|[A-Z]{2,}[0-9]*)+$`),
}

// looksLikeCode reports whether an assignment value is source code, not a secret.
func looksLikeCode(v string) bool {
	if strings.Contains(strings.TrimRight(v, "="), "=") {
		return true // base64 only has = as trailing padding
	}
	for i, re := range codeValueRes {
		if i == 0 && len(v) >= identMaxLen {
			continue
		}
		if re.MatchString(v) {
			return true
		}
	}
	return false
}

// Redactor scrubs secrets from text headed for the model, the event log or
// the terminal. Exact values are replaced wherever they occur; the rest is
// pattern based. Path exemptions from the write/edit redacted-marker refusal
// live on ExecPolicy.RedactSkip; nothing exempts output redaction.
type Redactor struct {
	mu sync.RWMutex // guards Exact once the redactor is in use
	// Exact is replaced, never changed in place: Redact reads it unlocked.
	Exact []string
	// URLMasks gives the replacement for an Exact value that is a URL with a
	// password: the same URL with only the password masked. The URL must stay
	// in Exact, since the pattern rule misses passwords with quotes, commas or
	// braces.
	URLMasks map[string]string
}

type redactRule struct {
	kind string
	re   *regexp.Regexp
}

// Order matters: whole-token rules run before the generic assignment rule.
var redactRules = []redactRule{
	{"private_key", regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----(?:.*?-----END [A-Z ]*PRIVATE KEY-----|.*)`)},
	{"jwt", regexp.MustCompile(`eyJ[\w-]+\.[\w-]+\.[\w-]+`)},
	{"openai_key", regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{20,}`)},
	{"github_token", regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{36,}`)},
	{"aws_key_id", regexp.MustCompile(`\bAKIA[0-9A-Z]{16}`)},
	{"bearer", regexp.MustCompile(`Bearer [A-Za-z0-9._~+/-]{20,}=*`)},
}

// urlPasswordRe captures a URL's user (group 1) and password (group 2). Only
// the password is replaced so scheme, user and host stay readable. No /?# in
// the userinfo keeps host:port/path@x untouched; no [ ] keeps a redaction
// marker from being read as userinfo; no quotes, commas or braces keeps a
// match inside one JSON string or template. The password may hold an
// unescaped @ so its tail does not leak.
var urlPasswordRe = regexp.MustCompile(`\b[A-Za-z][A-Za-z0-9+.-]*://([^\s/?#@:\[\]"'<>\x60\\,{}]*):([^\s/?#\[\]"'<>\x60\\,{}]+)@`)

// urlPlaceholderRe matches passwords that are format verbs, variables or
// masks in source and examples, not secrets.
var urlPlaceholderRe = regexp.MustCompile(`^(?:%[a-z]|\$[A-Za-z_][A-Za-z0-9_]*|\*+|[xX]+)$`)

// assignRe captures: 1 key, 2 separator, 3 quote/space, 4 value (replaced).
// The value stops at &, whitespace and quotes. After the trigger word the key
// may continue with a snake/kebab suffix or one of a few camelCase tails
// (Key, AccessKey, Value, Hash: secretKey, jwtSecretKey, tokenValue,
// passwordHash). Arbitrary camelCase tails (tokenState, maxTokenSize) are not
// matched, which keeps source-code identifiers out; the gap is camelCase
// keys with other tails such as apiKeyProd.
var assignRe = regexp.MustCompile(`(?i)([A-Za-z0-9_.-]*(?:secret|token|passw(?:or)?d|api[_-]?key|private[_-]?key|credential)(?:[_-][A-Za-z0-9_-]*|(?i:key)|(?-i:AccessKey|Key|Value|Hash))?["']?[ \t]*)(:=|[:=])([ \t]*["']?)([A-Za-z0-9_\-+/=.~!@#$%^*]{16,})`)

func mark(kind string) string { return RedactedMarker + kind + "]" }

// RedactPrivateKeys replaces PEM private-key blocks only. It is stateless, so
// callers can apply it to a whole file before slicing out a line range.
func RedactPrivateKeys(s string) string {
	return redactRules[0].re.ReplaceAllLiteralString(s, mark(redactRules[0].kind))
}

// Add masks secrets from now on. There is no remove: a replaced key may still
// be held by a running session.
func (r *Redactor) Add(secrets ...string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	next := slices.Clone(r.Exact)
	for _, s := range secrets {
		if s != "" && !slices.Contains(next, s) {
			next = append(next, s)
		}
	}
	// Longest first, so a value containing another is replaced whole.
	slices.SortStableFunc(next, func(a, b string) int { return len(b) - len(a) })
	r.Exact = next
}

// Secrets returns a copy of the exact values, to carry into another redactor.
func (r *Redactor) Secrets() []string { return slices.Clone(r.exact()) }

func (r *Redactor) exact() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.Exact
}

// Redact replaces every secret found in s with [REDACTED:<kind>].
func (r *Redactor) Redact(s string) string {
	if s == "" {
		return s
	}
	for _, v := range r.exact() {
		if v == "" {
			continue
		}
		repl, ok := r.URLMasks[v]
		if !ok {
			repl = mark("exact")
		}
		s = strings.ReplaceAll(s, v, repl)
	}
	for _, rule := range redactRules {
		s = rule.re.ReplaceAllLiteralString(s, mark(rule.kind))
	}
	return redactAssignments(redactURLPasswords(s))
}

func redactURLPasswords(s string) string {
	idx := urlPasswordRe.FindAllStringSubmatchIndex(s, -1)
	if idx == nil {
		return s
	}
	var b strings.Builder
	last := 0
	for _, m := range idx {
		user, pw := s[m[2]:m[3]], s[m[4]:m[5]]
		if pw == user || urlPlaceholderRe.MatchString(pw) {
			continue
		}
		b.WriteString(s[last:m[4]])
		b.WriteString(mark("url_password"))
		last = m[5]
	}
	b.WriteString(s[last:])
	return b.String()
}

// redactAssignments replaces high-entropy values of secret-named keys.
func redactAssignments(s string) string {
	idx := assignRe.FindAllStringSubmatchIndex(s, -1)
	if idx == nil {
		return s
	}
	var b strings.Builder
	last := 0
	for _, m := range idx {
		vs, ve := m[8], m[9]
		v := s[vs:ve]
		if strings.Contains(v, RedactedMarker) || shannon(v) < assignMinEntropy {
			continue
		}
		// Code-shape exemptions only where source code assigns: `:=` or a call.
		if (s[m[4]:m[5]] == ":=" || (ve < len(s) && s[ve] == '(')) && looksLikeCode(v) {
			continue
		}
		b.WriteString(s[last:vs])
		b.WriteString(mark("assignment"))
		last = ve
	}
	b.WriteString(s[last:])
	return b.String()
}

// Filter redacts a tool result's output; it is the Executor.Filter hook.
func (r *Redactor) Filter(res Result) Result {
	res.Output = r.Redact(res.Output)
	return res
}

// shannon is the Shannon entropy, in bits per byte, of v's byte histogram.
func shannon(v string) float64 {
	if v == "" {
		return 0
	}
	var hist [256]int
	for i := 0; i < len(v); i++ {
		hist[v[i]]++
	}
	n := float64(len(v))
	h := 0.0
	for _, c := range hist {
		if c > 0 {
			p := float64(c) / n
			h -= p * math.Log2(p)
		}
	}
	return h
}

func matchAny(patterns []string, rel string) bool {
	for _, pat := range patterns {
		if ok, _ := doublestar.Match(pat, rel); ok {
			return true
		}
	}
	return false
}
