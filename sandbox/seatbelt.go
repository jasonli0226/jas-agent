package sandbox

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/bmatcuk/doublestar/v4"
)

const sandboxExec = "/usr/bin/sandbox-exec"

// seatbeltSurfaces are the device paths every sandboxed command may write.
var seatbeltSurfaces = []string{"/dev/null", "/dev/tty", "/dev/fd"}

// anySegChar is the regex for a character a path segment may hold. It also
// stands in for characters a #"..." literal cannot carry (a double quote,
// control characters): a deny rule then matches more, never less.
const anySegChar = "[^/]"

// globOneChar stands for one glob character (?, a widened or negated class).
// The SBPL engine matches bytes, so a single [^/] would miss a multi-byte
// character; one or more widens instead.
const globOneChar = anySegChar + "+"

// dataVolume matches the optional /System/Volumes/Data firmlink prefix: the
// data volume reaches every home and project under that spelling too, and
// firmlinks are not symlinks, so resolve never yields it.
var dataVolume = "(" + ciRegex("/System/Volumes/Data") + ")?"

// seatbeltProfile is the SBPL profile for spec. SBPL applies the last rule
// that matches, so the deny rules come after the write allow: a root or
// grant inside a deny folder never makes that folder readable or writable.
//
// Path rules cannot see a hard link's or clone's source, so a link made in
// the root to a denied file is reachable under its new name unless
// sandbox-exec refuses the link itself; TestSeatbelt_HardLinkIntoRootBlocked
// pins that behaviour. No link operation is named here: an operation
// sandbox-exec does not know makes it reject the whole profile.
func seatbeltProfile(spec Spec) string {
	var b strings.Builder
	b.WriteString("(version 1)\n(allow default)\n")
	b.WriteString(seatbeltIPCRules(spec))
	b.WriteString(seatbeltProcessRules)
	b.WriteString("(deny file-write*)\n(allow file-write*")
	for _, w := range spec.Writable {
		fmt.Fprintf(&b, "\n  (subpath %s)", sbplString(w))
	}
	fmt.Fprintf(&b, "\n  (literal %s)\n  (literal %s)\n  (subpath %s))\n",
		sbplString(seatbeltSurfaces[0]), sbplString(seatbeltSurfaces[1]), sbplString(seatbeltSurfaces[2]))
	// Regexes, not subpath: subpath compares literally, and on a
	// case-insensitive filesystem ~/.SSH/id_rsa opens the real ~/.ssh.
	for _, d := range spec.DenyDirs {
		fmt.Fprintf(&b, "(deny file-read* file-write* (regex #\"^%s%s(/|$)\"))\n", dataVolume, ciRegex(d))
	}
	for _, p := range spec.Patterns {
		fmt.Fprintf(&b, "(deny file-read* file-write* (regex #\"%s\"))\n", globToSBPL(spec.Root, p))
	}
	for _, re := range parentDenies(spec) {
		b.WriteString(dirWriteDeny(re) + "\n")
	}
	b.WriteString(seatbeltTTYRules)
	return b.String()
}

// seatbeltProcessRules keep a command from inspecting processes outside
// its own sandbox (KERN_PROCARGS2 shows jas's environment, API keys
// included) or signalling them (SIGSTOP freezes jas). The command's
// descendants inherit its sandbox, so job control still works. The allows
// name no files, and they precede the file rules, after which no allow
// may follow.
const seatbeltProcessRules = "(deny process-info* (target others))\n(allow process-info* (target same-sandbox))\n" +
	"(deny signal (target others))\n(allow signal (target same-sandbox))\n"

// seatbeltTTYRules make other terminals' followers unreadable and
// unwritable (reading one races its shell for a password) and refuse tty
// ioctls, so TIOCSTI cannot push keystrokes into jas's prompt. They come
// last: SBPL applies the last matching rule.
const seatbeltTTYRules = `(deny file-read* file-write* (regex #"^/dev/ttys[0-9]+$"))` + "\n" +
	`(deny file-ioctl (regex #"^/dev/(tty|ttys[0-9]+)$"))` + "\n"

// seatbeltLaunchers start or drive programs outside the sandbox through
// launchd or AppleEvents.
var seatbeltLaunchers = []string{"/bin/launchctl", "/usr/bin/osascript", "/usr/bin/open"}

const seatbeltLauncherLimit = "copies of launchctl, osascript or open are not blocked by the exec denies; AppleEvents and UNIX sockets outside the root and temp folder are"

// seatbeltSystemSockets stay reachable: name resolution goes through
// mDNSResponder, and logging through syslog.
var seatbeltSystemSockets = []string{"/private/var/run/mDNSResponder", "/private/var/run/syslog"}

// seatbeltIPCRules keep commands from asking a service outside the sandbox
// to act for them: UNIX socket connects only under the root and the temp
// folder (sockets the project creates still work; ssh-agent, tmux or a
// launchd agent's socket do not), no AppleEvents, and no launchd or
// AppleEvent launchers. The socket allow follows its deny because SBPL
// applies the last matching rule.
func seatbeltIPCRules(spec Spec) string {
	var b strings.Builder
	b.WriteString("(deny network-outbound (remote unix-socket))\n(allow network-outbound")
	for _, p := range []string{spec.Root, spec.TempDir} {
		if p != "" {
			fmt.Fprintf(&b, " (subpath %s)", sbplString(p))
		}
	}
	for _, p := range seatbeltSystemSockets {
		fmt.Fprintf(&b, " (literal %s)", sbplString(p))
	}
	b.WriteString(")\n(deny appleevent-send)\n(deny process-exec")
	for _, l := range seatbeltLaunchers {
		fmt.Fprintf(&b, " (literal %s)", sbplString(l))
	}
	b.WriteString(")\n")
	return b.String()
}

// seatbeltProbeProfile carries one rule of every filter form a profile
// uses: sandbox-exec rejects a whole profile over a form it does not know,
// and that should surface in Available, not as every command failing.
func seatbeltProbeProfile() string {
	const probe = "/jas-seatbelt-probe"
	return "(version 1)(allow default)" + seatbeltIPCRules(Spec{Root: probe}) + dirWriteDeny("^"+probe+"$") +
		seatbeltProcessRules + seatbeltTTYRules
}

// dirWriteDeny denies writing a directory entry whose path matches re.
// The directory filter matters: a parent regex such as apps/[^/]* also
// matches files, and file-write* covers writing a file's data.
func dirWriteDeny(re string) string {
	return fmt.Sprintf("(deny file-write* (require-all (regex #\"%s\") (vnode-type DIRECTORY)))", re)
}

// parentDenies are exact-path regexes for the root, every in-root folder
// above a hidden path, and every ancestor of the root or a deny folder that
// lies inside a writable grant. Path rules match the current path, so
// renaming such a folder (mv .jas .jas2, mv ~/projects ~/p2) would move
// what it hides out from under them; denying writes on the folder entry
// itself blocks the rename while files inside it can still be created. A
// parent ending in a ** segment is skipped: it would match every folder
// below it, and renaming one of those keeps what it hides matching the
// pattern.
func parentDenies(spec Spec) []string {
	var out []string
	root := spec.Root
	for _, d := range spec.DenyDirs {
		out = appendGrantedAncestors(out, spec.Writable, d)
		if !within(root, d) {
			continue
		}
		out = appendNew(out, exactRegex(root))
		for a := filepath.Dir(d); within(root, a) && !within(a, root); a = filepath.Dir(a) {
			out = appendNew(out, exactRegex(a))
		}
	}
	for _, p := range spec.Patterns {
		out = appendNew(out, exactRegex(root))
		expanded, ok := expandSlashBraces(p)
		if !ok {
			expanded = []string{p}
		}
		for _, e := range expanded {
			segs := splitSegments(e)
			for i := 1; i < len(segs); i++ {
				if segs[i-1] != globStar {
					out = appendNew(out, globToSBPL(root, strings.Join(segs[:i], "/")))
				}
			}
		}
	}
	if slices.Contains(out, exactRegex(root)) {
		out = appendGrantedAncestors(out, spec.Writable, root)
	}
	return out
}

// appendGrantedAncestors adds the ancestors of path that lie strictly
// inside a writable grant: renaming one needs only write access to its
// parent, which that grant gives. A grant itself is renamable only from
// its own parent, so it is left out unless another grant holds it.
func appendGrantedAncestors(out, writable []string, path string) []string {
	for a := filepath.Dir(path); a != filepath.Dir(a); a = filepath.Dir(a) {
		if slices.ContainsFunc(writable, func(w string) bool { return within(w, a) && !within(a, w) }) {
			out = appendNew(out, exactRegex(a))
		}
	}
	return out
}

func exactRegex(path string) string {
	return "^" + dataVolume + ciRegex(path) + "$"
}

// sbplString quotes s as an SBPL (Scheme) string literal.
func sbplString(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// checkSeatbeltSpec refuses writable paths with control characters, which
// would sit raw in a profile string literal, and invalid deny patterns,
// which doublestar never matches, so their regex would hide nothing the
// file tools refuse.
func checkSeatbeltSpec(spec Spec) error {
	for _, w := range spec.Writable {
		if strings.ContainsFunc(w, unicode.IsControl) {
			return fmt.Errorf("seatbelt: writable path %q has a control character", w)
		}
	}
	for _, p := range spec.Patterns {
		if !doublestar.ValidatePattern(strings.ToLower(p)) {
			return fmt.Errorf("seatbelt: deny pattern %q is not a valid pattern; it would hide nothing", p)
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
	if r == '"' || unicode.IsControl(r) {
		return anySegChar
	}
	folds := caseFolds(r)
	switch {
	case len(folds) == 1:
		return regexp.QuoteMeta(string(r))
	case !slices.ContainsFunc(folds, isMultiByte):
		return "[" + string(folds) + "]"
	}
	// The engine matches bytes, so a multi-byte rune cannot go in a bracket
	// class; an alternation keeps each spelling whole.
	alts := make([]string, len(folds))
	for i, f := range folds {
		alts[i] = regexp.QuoteMeta(string(f))
	}
	return "(" + strings.Join(alts, "|") + ")"
}

// caseFolds is every rune case-insensitive APFS treats as r: its lower and
// upper case first, then the rest of its Unicode fold orbit, such as
// U+017F (long s) for s and U+212A (Kelvin sign) for k.
func caseFolds(r rune) []rune {
	out := []rune{unicode.ToLower(r)}
	out = appendRune(out, unicode.ToUpper(r))
	for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
		out = appendRune(out, f)
	}
	return appendRune(out, r)
}

func appendRune(rs []rune, r rune) []rune {
	if slices.Contains(rs, r) {
		return rs
	}
	return append(rs, r)
}

func isMultiByte(r rune) bool { return r > unicode.MaxASCII }

// globToSBPL translates a project-relative doublestar deny pattern into an
// anchored, case-insensitive regex over absolute paths under root, matching
// what matchDeny's doublestar check matches on the lower-cased relative
// path. Glob ?, negated classes and classes it cannot translate exactly
// widen to one or more segment characters: the regex only denies, so the
// sandbox then hides more than the file tools, never less.
func globToSBPL(root, pattern string) string {
	var b strings.Builder
	b.WriteString("^" + dataVolume + ciRegex(strings.TrimSuffix(root, "/")))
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
			b.WriteString(globOneChar)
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
// and the runes consumed. Only ASCII letters, digits and their ranges
// translate exactly (with every case fold, multi-byte ones as alternatives);
// anything else widens to any segment characters.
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
		return globOneChar, end + 1
	}
	var set strings.Builder
	var wide []string
	for i := 0; i < len(body); i++ {
		lo := body[i]
		if !isClassRune(lo) {
			return globOneChar, end + 1
		}
		hi := lo
		if i+2 < len(body) && body[i+1] == '-' {
			hi = body[i+2]
			if !isClassRune(hi) || hi < lo || unicode.IsDigit(lo) != unicode.IsDigit(hi) {
				return globOneChar, end + 1
			}
			i += 2
		}
		set.WriteString(classRange(unicode.ToLower(lo), unicode.ToLower(hi)))
		set.WriteString(classRange(unicode.ToUpper(lo), unicode.ToUpper(hi)))
		wide = appendMultiByteFolds(wide, lo, hi)
	}
	if neg {
		return "[^/" + set.String() + "]+", end + 1
	}
	if len(wide) == 0 {
		return "[" + set.String() + "]", end + 1
	}
	return "([" + set.String() + "]|" + strings.Join(wide, "|") + ")", end + 1
}

// appendMultiByteFolds adds the multi-byte case folds of the runes lo..hi.
func appendMultiByteFolds(wide []string, lo, hi rune) []string {
	for r := lo; r <= hi; r++ {
		for _, f := range caseFolds(r) {
			if q := regexp.QuoteMeta(string(f)); isMultiByte(f) && !slices.Contains(wide, q) {
				wide = append(wide, q)
			}
		}
	}
	return wide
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
				alts = append(alts, braceAlt(rs[start:i]))
				start = i + 1
			}
		case '}':
			depth--
			if depth == 0 {
				alts = append(alts, braceAlt(rs[start:i]))
				return "(" + strings.Join(alts, "|") + ")", i + 1
			}
		}
	}
	return ciChar('{'), 1
}

// braceAlt translates one brace alternative, which may span folders. A **
// segment matches zero or more folders: (.*/)? before another segment, and
// (/.*)? at the end so it also matches the folder it follows.
func braceAlt(rs []rune) string {
	segs := splitSegments(string(rs))
	var b strings.Builder
	for i, seg := range segs {
		last := i == len(segs)-1
		switch {
		case seg == "**" && !last:
			b.WriteString("(.*/)?")
		case seg == "**" && i > 0:
			out := strings.TrimSuffix(b.String(), "/")
			b.Reset()
			b.WriteString(out + "(/.*)?")
		case seg == "**":
			b.WriteString(".*")
		default:
			b.WriteString(globSegment(seg))
			if !last {
				b.WriteString("/")
			}
		}
	}
	return b.String()
}
