//go:build !windows

// No sandbox backend runs on Windows and the spec is never built there.

package sandbox

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/bmatcuk/doublestar/v4"
	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/internal/assert"
)

// sbplToken is a string literal read back out of a generated profile.
type sbplToken struct {
	raw   bool // #"..." regex literal
	value string
}

// readSBPL tokenizes the string literals of a profile the way the SBPL
// (TinyScheme) reader does, failing on an unterminated literal or
// unbalanced parentheses outside literals.
func readSBPL(t *testing.T, profile string) []sbplToken {
	t.Helper()
	var toks []sbplToken
	depth := 0
	for i := 0; i < len(profile); i++ {
		switch c := profile[i]; {
		case c == '(':
			depth++
		case c == ')':
			depth--
			if depth < 0 {
				t.Fatalf("unbalanced ')' at %d in %q", i, profile)
			}
		case c == '#' && i+1 < len(profile) && profile[i+1] == '"':
			end := strings.IndexByte(profile[i+2:], '"')
			if end < 0 {
				t.Fatalf("unterminated regex literal at %d", i)
			}
			toks = append(toks, sbplToken{raw: true, value: profile[i+2 : i+2+end]})
			i += 2 + end
		case c == '"':
			var b strings.Builder
			j := i + 1
			for ; j < len(profile) && profile[j] != '"'; j++ {
				if profile[j] == '\\' {
					j++
					if j == len(profile) {
						break
					}
				}
				b.WriteByte(profile[j])
			}
			if j >= len(profile) {
				t.Fatalf("unterminated string literal at %d", i)
			}
			toks = append(toks, sbplToken{value: b.String()})
			i = j
		}
	}
	if depth != 0 {
		t.Fatalf("unbalanced parentheses (depth %d) in %q", depth, profile)
	}
	return toks
}

func sbplRegexes(t *testing.T, profile string) []*regexp.Regexp {
	t.Helper()
	var out []*regexp.Regexp
	for _, tok := range readSBPL(t, profile) {
		if tok.raw {
			out = append(out, regexp.MustCompile(tok.value))
		}
	}
	return out
}

func anyMatch(res []*regexp.Regexp, path string) bool {
	return slices.ContainsFunc(res, func(re *regexp.Regexp) bool { return re.MatchString(path) })
}

func TestSeatbeltProfile_DenyAfterWriteAllow(t *testing.T) {
	spec := Spec{
		Root:     "/proj",
		Writable: []string{"/proj", "/tmp"},
		DenyDirs: []string{"/h/.ssh"},
		Patterns: []string{".env*"},
	}
	p := seatbeltProfile(spec)
	for _, want := range []string{"(version 1)", "(allow default)", "(deny file-write*)", "(allow file-write*"} {
		assert.Contains(t, p, want)
	}
	if !(strings.Index(p, "(allow default)") < strings.Index(p, "(deny file-write*)") &&
		strings.Index(p, "(deny file-write*)") < strings.Index(p, "(allow file-write*")) {
		t.Fatalf("base rules out of order:\n%s", p)
	}
	allow := strings.Index(p, "(allow file-write*")
	deny := strings.Index(p, "(deny file-read* file-write*")
	if deny < 0 || deny < allow {
		t.Fatalf("deny rules must follow the write allow:\n%s", p)
	}
	if strings.LastIndex(p, "(allow") != allow {
		t.Fatalf("an allow follows the deny rules:\n%s", p)
	}
	for _, s := range []string{`(subpath "/proj")`, `(subpath "/tmp")`, `(literal "/dev/null")`, `(literal "/dev/tty")`, `(subpath "/dev/fd")`} {
		assert.Contains(t, p[allow:deny], s)
	}
	assert.Eq(t, strings.Count(strings.TrimSuffix(p, seatbeltTTYRules), "(deny file-read* file-write*"), 2)
}

// A root inside a deny folder stays first in Writable; the folder's deny
// rule follows the root's write allow, so it still wins (last match).
func TestSeatbeltProfile_RootInsideDenyDirStaysHidden(t *testing.T) {
	spec := Spec{
		Root:       "/h/.jas/proj",
		Writable:   []string{"/h/.jas/proj", "/tmp"},
		DenyDirs:   []string{"/h/.jas"},
		DenyInRoot: true,
	}
	p := seatbeltProfile(spec)
	allow := strings.Index(p, `(subpath "/h/.jas/proj")`)
	deny := strings.Index(p, `(deny file-read* file-write* (regex #"^`+dataVolume+ciRegex("/h/.jas"))
	if allow < 0 || deny < 0 || deny < allow {
		t.Fatalf("deny folder rule must follow the root grant:\n%s", p)
	}
	res := sbplRegexes(t, p[deny:])
	for _, path := range []string{"/h/.jas/proj", "/h/.jas/proj/x", "/H/.JAS/proj/x", "/h/.jas"} {
		if !anyMatch(res, path) {
			t.Errorf("%s not denied", path)
		}
	}
}

func TestCIRegex_CaseInsensitive(t *testing.T) {
	re := regexp.MustCompile("^" + ciRegex("/h/.ssh") + "$")
	for _, s := range []string{"/h/.ssh", "/h/.SSH", "/H/.sSh"} {
		if !re.MatchString(s) {
			t.Errorf("%s does not match", s)
		}
	}
	for _, s := range []string{"/h/xssh", "/h/.ssh2", "/h/.sh"} {
		if re.MatchString(s) {
			t.Errorf("%s matches", s)
		}
	}
	assert.Eq(t, ciRegex("a.1"), `[aA]\.1`)
}

func TestCIRegex_DenyDirRule(t *testing.T) {
	p := seatbeltProfile(Spec{Root: "/proj", Writable: []string{"/proj"}, DenyDirs: []string{"/Users/a/.ssh"}})
	res := sbplRegexes(t, p)
	for _, s := range []string{"/Users/a/.ssh", "/Users/a/.SSH/id_rsa", "/users/A/.Ssh/x/y"} {
		if !anyMatch(res, s) {
			t.Errorf("%s not denied", s)
		}
	}
	for _, s := range []string{"/Users/a/.sshx", "/Users/a/.ss", "/proj/Users/a/.ssh"} {
		if anyMatch(res, s) {
			t.Errorf("%s denied", s)
		}
	}
}

func TestGlobToSBPL_Patterns(t *testing.T) {
	const root = "/Users/me/proj"
	cases := []struct {
		pat  string
		hit  []string
		miss []string
	}{
		{".env*", []string{".ENV.local", ".env", ".Env"}, []string{"a/.envx", ".envdir/x", "x.env"}},
		{"**/*.pem", []string{"a/b/K.PEM", "k.pem", "a/k.Pem"}, []string{"a/k.pemx", "a/k.pem/x"}},
		{"secrets/**", []string{"secrets/x", "SECRETS/a/b", "secrets"}, []string{"a/secrets/x", "secretsx/y"}},
		{"**/secrets/**", []string{"a/secrets/x", "secrets/x", "a/b/Secrets"}, []string{"a/secretsx/y"}},
		{"**/.env.*", []string{"a/.env.prod", ".ENV.x"}, []string{"a/.env", "a/.envx"}},
		{"**/id_rsa*", []string{"a/ID_RSA", "id_rsa.pub"}, []string{"a/xid_rsa"}},
		{".jas/sessions/**", []string{".jas/sessions/s1/log.jsonl", ".JAS/Sessions/x"}, []string{".jas/sessionsx", "a/.jas/sessions/x"}},
		{"a?c/{x,y}.txt", []string{"abc/x.txt", "AbC/Y.TXT"}, []string{"a/c/x.txt", "abc/z.txt"}},
		{"[a-c]*.key", []string{"b1.key", "B1.KEY"}, []string{"d1.key"}},
		{"[!a]*.key", []string{"b.key"}, []string{"a.key", "A.key"}},
	}
	for _, c := range cases {
		re := regexp.MustCompile(globToSBPL(root, c.pat))
		for _, rel := range c.hit {
			if !re.MatchString(root + "/" + rel) {
				t.Errorf("%q: %s not matched (%s)", c.pat, rel, re)
			}
		}
		for _, rel := range c.miss {
			if re.MatchString(root + "/" + rel) {
				t.Errorf("%q: %s matched (%s)", c.pat, rel, re)
			}
		}
		if re.MatchString("/elsewhere/" + c.hit[0]) {
			t.Errorf("%q: matches outside the root", c.pat)
		}
	}
}

// The regexes agree with matchDeny's doublestar check on lower-cased
// relative paths, for every relative pattern of the deny floor.
func TestGlobToSBPL_AgreesWithDoublestar(t *testing.T) {
	const root = "/r"
	paths := []string{
		".env", ".ENV.local", "a/.env", "a/.env.x", "a/.envx", "secrets", "secrets/k",
		"a/secrets/k", "a/SECRETS", "k.pem", "a/b/k.PEM", "a/k.pemx", "id_rsa", "a/id_rsa.pub",
		"a/x.p12", "a/.git-credentials", "src/main.go", "a/b/c", ".git-credentials",
	}
	for _, pat := range core.DenyFloor {
		if strings.HasPrefix(pat, "~") || strings.HasPrefix(pat, "/") {
			continue
		}
		re := regexp.MustCompile(globToSBPL(root, pat))
		for _, rel := range paths {
			want, err := doublestar.Match(pat, strings.ToLower(rel))
			assert.NoErr(t, err)
			if got := re.MatchString(root + "/" + rel); got != want {
				t.Errorf("%q on %q: regex %v, doublestar %v", pat, rel, got, want)
			}
		}
	}
}

func TestSeatbeltProfile_QuotesOddPaths(t *testing.T) {
	root := `/Users/a b/p (copy)"x\y`
	spec := Spec{
		Root:     root,
		Writable: []string{root, "/tmp"},
		DenyDirs: []string{`/Users/a b/.ssh"q`},
		Patterns: []string{".env*"},
	}
	p := seatbeltProfile(spec)
	toks := readSBPL(t, p)
	var strs []string
	for _, tok := range toks {
		if tok.raw {
			regexp.MustCompile(tok.value)
			continue
		}
		strs = append(strs, tok.value)
	}
	if !slices.Contains(strs, root) {
		t.Fatalf("root literal %q not read back from %q", root, strs)
	}
	res := sbplRegexes(t, p)
	for _, s := range []string{root + "/.env", `/Users/a b/.SSH"q/id`} {
		if !anyMatch(res, s) {
			t.Errorf("%s not denied", s)
		}
	}
	assert.NotContains(t, ciRegex(`a"b`), `"`)
	regexp.MustCompile(ciRegex(root))
}

func TestCIRegex_NonASCIIAndControl(t *testing.T) {
	re := regexp.MustCompile("^" + ciRegex("/é/x\ny") + "$")
	for _, s := range []string{"/é/x\ny", "/É/X\ny"} {
		if !re.MatchString(s) {
			t.Errorf("%q does not match", s)
		}
	}
	assert.NotContains(t, ciRegex("a\nb"), "\n")
}

func TestSeatbeltArgs(t *testing.T) {
	args := seatbeltArgs("/bin/sh", []string{"sh", "-c", "echo hi"}, "(version 1)")
	if !slices.Equal(args, []string{sandboxExec, "-p", "(version 1)", "/bin/sh", "-c", "echo hi"}) {
		t.Fatalf("args %q", args)
	}
}

// /System/Volumes/Data is a firmlink to the data volume: the same files
// under a spelling EvalSymlinks never produces.
func TestSeatbeltProfile_DenyCoversFirmlinkSpelling(t *testing.T) {
	spec := Spec{
		Root:     "/Users/me/proj",
		Writable: []string{"/Users/me/proj"},
		DenyDirs: []string{"/Users/me/.ssh"},
		Patterns: []string{".env*"},
	}
	res := sbplRegexes(t, seatbeltProfile(spec))
	for _, s := range []string{
		"/System/Volumes/Data/Users/me/.ssh/id_rsa",
		"/system/volumes/data/Users/me/.SSH",
		"/System/Volumes/Data/Users/me/proj/.env",
		"/Users/me/.ssh/id_rsa",
	} {
		if !anyMatch(res, s) {
			t.Errorf("%s not denied", s)
		}
	}
	if anyMatch(res, "/System/Volumes/Data/Users/me/proj/main.go") {
		t.Error("ordinary project file denied")
	}
}

// Case-insensitive APFS folds ſ (U+017F) to s and K (U+212A) to k.
func TestCIRegex_UnicodeFoldsToASCII(t *testing.T) {
	re := regexp.MustCompile("^" + ciRegex("/h/.ssh/k") + "$")
	for _, s := range []string{"/h/.ſſh/k", "/h/.sſH/K", "/h/.SSH/K"} {
		if !re.MatchString(s) {
			t.Errorf("%q does not match", s)
		}
	}
	res := sbplRegexes(t, seatbeltProfile(Spec{Root: "/r", DenyDirs: []string{"/h/.ssh"}, Patterns: []string{"**/*.pem", "[j-l]ey"}}))
	for _, s := range []string{"/h/.ſſh/id", "/r/a/x.pem", "/r/Key", "/r/Key"} {
		if !anyMatch(res, s) {
			t.Errorf("%q not denied", s)
		}
	}
	// The SBPL engine matches bytes: a multi-byte rune must never sit in a
	// bracket class.
	multiInClass := regexp.MustCompile(`\[[^\]]*[^\x00-\x7f]`)
	for _, s := range []string{ciRegex("Kſsé"), globToSBPL("/r", "[j-l]ey"), globToSBPL("/r", "[s]")} {
		if multiInClass.MatchString(s) {
			t.Errorf("multi-byte rune in a bracket class: %s", s)
		}
	}
}

func TestGlobToSBPL_DoubleStarInBraces(t *testing.T) {
	cases := []struct {
		pat       string
		hit, miss []string
	}{
		{"{**/x,y}", []string{"a/b/x", "x", "y"}, []string{"main.go", "a/y", "a/xx"}},
		{"{**/*.pem,**/*.key}", []string{"k.pem", "a/b/k.KEY"}, []string{"a/b.txt", "main.go"}},
		{"a/{b/**,c}", []string{"a/b", "a/b/x/y", "a/c"}, []string{"a/d", "a/bx", "a/c/x"}},
		{"{x/**/y,z}", []string{"x/y", "x/a/b/y", "z"}, []string{"x/a", "xy"}},
	}
	for _, c := range cases {
		re := regexp.MustCompile(globToSBPL("/r", c.pat))
		for _, rel := range slices.Concat(c.hit, c.miss) {
			want, err := doublestar.Match(c.pat, strings.ToLower(rel))
			assert.NoErr(t, err)
			if want != slices.Contains(c.hit, rel) {
				t.Fatalf("table disagrees with doublestar: %q on %q", c.pat, rel)
			}
			if got := re.MatchString("/r/" + rel); got != want {
				t.Errorf("%q on %q: regex %v, doublestar %v (%s)", c.pat, rel, got, want, re)
			}
		}
	}
}

// dirWriteDenies are the regexes of the write-only deny rules. It fails the
// test unless every one is scoped to directories: a parent deny that also
// matched files would block ordinary writes (apps/README.md under apps/*/.env).
func dirWriteDenies(t *testing.T, profile string) []*regexp.Regexp {
	t.Helper()
	var out []*regexp.Regexp
	for _, line := range strings.Split(profile, "\n") {
		if !strings.HasPrefix(line, "(deny file-write* (") {
			continue
		}
		if !strings.HasPrefix(line, "(deny file-write* (require-all (regex #\"") ||
			!strings.HasSuffix(line, "\") (vnode-type DIRECTORY)))") {
			t.Errorf("write-only deny not scoped to directories: %s", line)
			continue
		}
		out = append(out, sbplRegexes(t, line)...)
	}
	return out
}

// Renaming a parent of a hidden path would move it out from under the
// path rules, so those parent directories (and the root) cannot be written
// as entries while files inside them still can.
func TestSeatbeltProfile_ParentsOfHiddenPathsUnrenamable(t *testing.T) {
	spec := Spec{
		Root:     "/r",
		Writable: []string{"/r", "/tmp"},
		DenyDirs: []string{"/r/x/.jas", "/h/.ssh"},
		Patterns: []string{".jas/sessions/**", "a/*/b/**", "**/*.pem", "{.env,config/secret.json}"},
	}
	p := seatbeltProfile(spec)
	assert.Contains(t, p, `(deny file-write* (require-all (regex #"^`+dataVolume+ciRegex("/r/.jas")+`$") (vnode-type DIRECTORY)))`)
	if strings.Index(p, "(deny file-write* (require-all") < strings.Index(p, "(allow file-write*") {
		t.Fatalf("parent denies must follow the write allow:\n%s", p)
	}
	res := dirWriteDenies(t, p)
	for _, s := range []string{
		"/r", "/r/.jas", "/R/.JAS/Sessions", "/r/x", "/r/a", "/r/a/q", "/r/a/q/b", "/r/config",
		"/System/Volumes/Data/r/.jas",
	} {
		if !anyMatch(res, s) {
			t.Errorf("directory %s can be renamed", s)
		}
	}
	for _, s := range []string{
		"/r/.jas/new-file", "/r/.jas2", "/r/x/y", "/r/a/q/c", "/r/a/q/b2", "/r/src", "/r/k.pem",
		"/h", "/r/config/other", "/tmp",
	} {
		if anyMatch(res, s) {
			t.Errorf("%s write-denied", s)
		}
	}
}

// A parent deny regex can match a file path too (apps/* matches
// apps/README.md), so only the directory filter keeps ordinary file writes
// allowed; dirWriteDenies fails on any parent deny without it.
func TestSeatbeltProfile_ParentDeniesSpareFiles(t *testing.T) {
	spec := Spec{
		Root:     "/r",
		Writable: []string{"/r"},
		Patterns: []string{"apps/*/.env", "*/secret.txt", "**/config/secret.json"},
	}
	res := dirWriteDenies(t, seatbeltProfile(spec))
	for _, s := range []string{"/r/apps", "/r/apps/web", "/r/src", "/r/.git/config", "/r/a/b/config"} {
		if !anyMatch(res, s) {
			t.Errorf("directory %s can be renamed", s)
		}
	}
}

// A writable grant holding the root (a sandbox_writable parent, or the temp
// dir) would let mv rename an ancestor of the root and move every regex
// anchored at it; ancestors of deny folders inside a grant likewise.
func TestSeatbeltProfile_GrantedAncestorsUnrenamable(t *testing.T) {
	spec := Spec{
		Root:     "/w/p/r",
		Writable: []string{"/w/p/r", "/w", "/t"},
		DenyDirs: []string{"/t/a/b"},
		Patterns: []string{".env"},
	}
	res := dirWriteDenies(t, seatbeltProfile(spec))
	for _, s := range []string{"/w/p/r", "/w/p", "/W/P", "/System/Volumes/Data/w/p", "/t/a"} {
		if !anyMatch(res, s) {
			t.Errorf("directory %s can be renamed", s)
		}
	}
	for _, s := range []string{"/w", "/w/p2", "/w/p/x", "/t", "/t/a2", "/"} {
		if anyMatch(res, s) {
			t.Errorf("%s write-denied", s)
		}
	}
	alone := dirWriteDenies(t, seatbeltProfile(Spec{Root: "/w/p/r", Writable: []string{"/w/p/r"}, Patterns: []string{".env"}}))
	if anyMatch(alone, "/w/p") {
		t.Error("/w/p denied without a grant holding it")
	}
}

func TestGlobToSBPL_SlashInBraces(t *testing.T) {
	const pat = "{.env,config/secret.json}"
	re := regexp.MustCompile(globToSBPL("/r", pat))
	for _, rel := range []string{".env", "config/secret.json", "CONFIG/Secret.JSON", "config", "config/x", "a/.env", ".env/x"} {
		want, err := doublestar.Match(pat, strings.ToLower(rel))
		assert.NoErr(t, err)
		if got := re.MatchString("/r/" + rel); got != want {
			t.Errorf("%q: regex %v, doublestar %v (%s)", rel, got, want, re)
		}
	}
}

func TestCheckSeatbeltSpec_InvalidPattern(t *testing.T) {
	err := checkSeatbeltSpec(Spec{Root: "/r", Writable: []string{"/r"}, Patterns: []string{".env*", "[a"}})
	if err == nil {
		t.Fatal("invalid pattern accepted")
	}
	assert.Contains(t, err.Error(), `"[a"`)
	assert.NoErr(t, checkSeatbeltSpec(Spec{Root: "/r", Writable: []string{"/r"}, Patterns: []string{".env*", "{a,b/c}"}}))
}

// UNIX socket connects are denied except under the root and the private
// temp folder, so a command cannot ask launchd's agents, ssh-agent or a
// tmux server to act for it; AppleEvents and the service launchers are
// denied outright. The socket allow comes after its deny (last match wins)
// and before the file rules, so it never follows a file deny.
func TestSeatbeltProfile_ContainsIPC(t *testing.T) {
	spec := Spec{Root: "/proj", TempDir: "/cache/jas/sandbox-tmp/x", Writable: []string{"/proj", "/cache/jas/sandbox-tmp/x"}}
	p := seatbeltProfile(spec)
	readSBPL(t, p)
	deny := strings.Index(p, "(deny network-outbound (remote unix-socket))")
	allow := strings.Index(p, `(allow network-outbound (subpath "/proj") (subpath "/cache/jas/sandbox-tmp/x") (literal "/private/var/run/mDNSResponder") (literal "/private/var/run/syslog"))`)
	files := strings.Index(p, "(deny file-write*)")
	if deny < 0 || allow < deny || files < allow {
		t.Fatalf("socket rules missing or out of order:\n%s", p)
	}
	assert.Contains(t, p, "(deny appleevent-send)")
	assert.Contains(t, p, `(deny process-exec (literal "/bin/launchctl") (literal "/usr/bin/osascript") (literal "/usr/bin/open"))`)

	p = seatbeltProfile(Spec{Root: "/proj", Writable: []string{"/proj"}})
	assert.Contains(t, p, `(allow network-outbound (subpath "/proj") (literal "/private/var/run/mDNSResponder")`)
}

// The probe carries every filter form the IPC rules use: sandbox-exec
// rejects a whole profile over one form it does not know.
func TestSeatbeltProbe_CarriesIPCForms(t *testing.T) {
	p := seatbeltProbeProfile()
	readSBPL(t, p)
	for _, want := range []string{"(remote unix-socket)", "(allow network-outbound (subpath ", `(literal "/private/var/run/mDNSResponder")`, "(deny appleevent-send)", "(deny process-exec (literal ", "(vnode-type DIRECTORY)"} {
		assert.Contains(t, p, want)
	}
}

// A command may neither inspect nor signal processes outside its own
// sandbox (jas's environment holds API keys; SIGSTOP would freeze it), nor
// touch another terminal or push keystrokes with a tty ioctl. The process
// rules precede the file rules, so no allow follows a file deny; the tty
// rules come last so no allow reopens what they deny.
func TestSeatbeltProfile_ContainsHost(t *testing.T) {
	p := seatbeltProfile(Spec{Root: "/proj", Writable: []string{"/proj"}, DenyDirs: []string{"/Users/a/.ssh"}})
	readSBPL(t, p)
	proc := strings.Index(p, seatbeltProcessRules)
	if proc < 0 || proc > strings.Index(p, "(deny file-write*)") {
		t.Fatalf("process rules missing or after the file rules:\n%s", p)
	}
	if !strings.HasSuffix(p, seatbeltTTYRules) {
		t.Fatalf("tty rules missing or not last:\n%s", p)
	}
	for _, want := range []string{
		"(deny process-info* (target others))\n(allow process-info* (target same-sandbox))",
		"(deny signal (target others))\n(allow signal (target same-sandbox))",
		`(deny file-read* file-write* (regex #"^/dev/ttys[0-9]+$"))`,
		`(deny file-ioctl (regex #"^/dev/(tty|ttys[0-9]+)$"))`,
	} {
		assert.Contains(t, p, want)
	}
}

// The probe carries the process and tty rules' forms too: a macOS that
// rejects one must make the backend unavailable, never run commands
// without them.
func TestSeatbeltProbe_CarriesHostForms(t *testing.T) {
	p := seatbeltProbeProfile()
	readSBPL(t, p)
	assert.Contains(t, p, seatbeltProcessRules)
	assert.Contains(t, p, seatbeltTTYRules)
}
