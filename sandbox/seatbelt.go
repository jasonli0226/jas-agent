package sandbox

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

const sandboxExec = "/usr/bin/sandbox-exec"

// seatbeltSurfaces are the device paths every sandboxed command may write.
var seatbeltSurfaces = []string{"/dev/null", "/dev/tty", "/dev/fd"}

// anySegChar is the regex for a character a path segment may hold. It also
// stands in for characters a #"..." literal cannot carry (a double quote,
// control characters): a deny rule then matches more, never less.
const anySegChar = "[^/]"

// seatbeltProfile is the SBPL profile for spec. SBPL applies the last rule
// that matches, so the deny rules come after the write allow: a root or
// grant inside a deny folder never makes that folder readable or writable.
func seatbeltProfile(spec Spec) string {
	var b strings.Builder
	b.WriteString("(version 1)\n(allow default)\n(deny file-write*)\n(allow file-write*")
	for _, w := range spec.Writable {
		fmt.Fprintf(&b, "\n  (subpath %s)", sbplString(w))
	}
	fmt.Fprintf(&b, "\n  (literal %s)\n  (literal %s)\n  (subpath %s))\n",
		sbplString(seatbeltSurfaces[0]), sbplString(seatbeltSurfaces[1]), sbplString(seatbeltSurfaces[2]))
	// Regexes, not subpath: subpath compares literally, and on a
	// case-insensitive filesystem ~/.SSH/id_rsa opens the real ~/.ssh.
	for _, d := range spec.DenyDirs {
		fmt.Fprintf(&b, "(deny file-read* file-write* (regex #\"^%s(/|$)\"))\n", ciRegex(d))
	}
	for _, p := range spec.Patterns {
		fmt.Fprintf(&b, "(deny file-read* file-write* (regex #\"%s\"))\n", globToSBPL(spec.Root, p))
	}
	return b.String()
}

// sbplString quotes s as an SBPL (Scheme) string literal.
func sbplString(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// checkSBPLPaths refuses writable paths with control characters: they would
// sit raw in a profile string literal, and the grant is not worth the risk
// of the reader taking it differently than written.
func checkSBPLPaths(spec Spec) error {
	for _, w := range spec.Writable {
		if strings.ContainsFunc(w, unicode.IsControl) {
			return fmt.Errorf("seatbelt: writable path %q has a control character", w)
		}
	}
	return nil
}

// seatbeltArgs is the argv that runs the command path args[1:] under profile.
func seatbeltArgs(path string, args []string, profile string) []string {
	return slices.Concat([]string{sandboxExec, "-p", profile, path}, args[1:])
}

// ciRegex is path as a case-insensitive regex that never holds a double
// quote, so it fits in a #"..." literal. macOS filesystems are usually
// case-insensitive, so a case-sensitive deny would let .SSH through.
func ciRegex(path string) string {
	var b strings.Builder
	for _, r := range path {
		b.WriteString(ciChar(r))
	}
	return b.String()
}

func ciChar(r rune) string {
	switch {
	case r == '"' || unicode.IsControl(r):
		return anySegChar
	case r < unicode.MaxASCII && unicode.IsLetter(r):
		return "[" + string(unicode.ToLower(r)) + string(unicode.ToUpper(r)) + "]"
	case unicode.ToLower(r) != unicode.ToUpper(r):
		// The engine matches bytes, so a multi-byte letter cannot go in a
		// bracket class; an alternation keeps each spelling whole.
		return "(" + regexp.QuoteMeta(string(unicode.ToLower(r))) + "|" + regexp.QuoteMeta(string(unicode.ToUpper(r))) + ")"
	}
	return regexp.QuoteMeta(string(r))
}

// globToSBPL translates a project-relative doublestar deny pattern into an
// anchored, case-insensitive regex over absolute paths under root, matching
// what matchDeny's doublestar check matches on the lower-cased relative
// path. A construct it cannot translate exactly widens to any segment
// character, so the sandbox hides more than the file tools, never less.
func globToSBPL(root, pattern string) string {
	var b strings.Builder
	b.WriteString("^" + ciRegex(strings.TrimSuffix(root, "/")))
	for _, seg := range splitSegments(pattern) {
		if seg == "**" {
			b.WriteString("(/.*)?")
			continue
		}
		b.WriteString("/" + globSegment(seg))
	}
	b.WriteString("$")
	return b.String()
}

// splitSegments splits pattern at the slashes outside braces and classes.
func splitSegments(pattern string) []string {
	var segs []string
	depth, inClass, start := 0, false, 0
	for i := 0; i < len(pattern); i++ {
		switch c := pattern[i]; {
		case c == '\\':
			i++
		case inClass:
			inClass = c != ']'
		case c == '[':
			inClass = true
		case c == '{':
			depth++
		case c == '}' && depth > 0:
			depth--
		case c == '/' && depth == 0:
			segs = append(segs, pattern[start:i])
			start = i + 1
		}
	}
	return append(segs, pattern[start:])
}

func globSegment(s string) string {
	var b strings.Builder
	rs := []rune(s)
	for i := 0; i < len(rs); i++ {
		switch r := rs[i]; r {
		case '\\':
			if i+1 < len(rs) {
				i++
				b.WriteString(ciChar(rs[i]))
			}
		case '*':
			for i+1 < len(rs) && rs[i+1] == '*' {
				i++
			}
			b.WriteString(anySegChar + "*")
		case '?':
			b.WriteString(anySegChar)
		case '[':
			class, n := globClass(rs[i:])
			b.WriteString(class)
			i += n - 1
		case '{':
			alts, n := globBraces(rs[i:])
			b.WriteString(alts)
			i += n - 1
		default:
			b.WriteString(ciChar(r))
		}
	}
	return b.String()
}

// globClass translates the class at the start of rs, returning the regex
// and the runes consumed. Only letters, digits and their ranges translate
// exactly; anything else widens to any segment character.
func globClass(rs []rune) (string, int) {
	end := slices.Index(rs[1:], ']') + 1
	if end <= 0 {
		return ciChar('['), 1
	}
	body := rs[1:end]
	neg := len(body) > 0 && (body[0] == '!' || body[0] == '^')
	if neg {
		body = body[1:]
	}
	if end == 1 || len(body) == 0 {
		return anySegChar, end + 1
	}
	var set strings.Builder
	for i := 0; i < len(body); i++ {
		lo := body[i]
		if !isClassRune(lo) {
			return anySegChar, end + 1
		}
		hi := lo
		if i+2 < len(body) && body[i+1] == '-' {
			hi = body[i+2]
			if !isClassRune(hi) || hi < lo || unicode.IsDigit(lo) != unicode.IsDigit(hi) {
				return anySegChar, end + 1
			}
			i += 2
		}
		set.WriteString(classRange(unicode.ToLower(lo), unicode.ToLower(hi)))
		set.WriteString(classRange(unicode.ToUpper(lo), unicode.ToUpper(hi)))
	}
	if neg {
		return "[^/" + set.String() + "]", end + 1
	}
	return "[" + set.String() + "]", end + 1
}

func isClassRune(r rune) bool {
	return r < unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r))
}

func classRange(lo, hi rune) string {
	if lo == hi {
		return string(lo)
	}
	return string(lo) + "-" + string(hi)
}

// globBraces translates the {a,b} group at the start of rs, returning the
// regex and the runes consumed.
func globBraces(rs []rune) (string, int) {
	depth, start := 0, 1
	var alts []string
	for i := 0; i < len(rs); i++ {
		switch rs[i] {
		case '\\':
			i++
		case '{':
			depth++
		case ',':
			if depth == 1 {
				alts = append(alts, globSegment(string(rs[start:i])))
				start = i + 1
			}
		case '}':
			depth--
			if depth == 0 {
				alts = append(alts, globSegment(string(rs[start:i])))
				return "(" + strings.Join(alts, "|") + ")", i + 1
			}
		}
	}
	return ciChar('{'), 1
}
