package sandbox

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/bmatcuk/doublestar/v4"
)

// The walk runs before every sandboxed command, so it is capped rather
// than allowed to slow each one down on a huge tree.
const (
	walkMaxEntries = 50_000
	walkMaxTime    = time.Second
	globStar       = "**"
)

// denyMatch is a path under the root a deny pattern hides. Dir decides how
// it is hidden: a directory cannot take a /dev/null bind.
type denyMatch struct {
	Path string
	Dir  bool
}

var errWalkCap = errors.New("walk cap reached")

// walkDeny finds the entries under root the patterns match, matching as
// core does: lower-cased slash paths relative to root. A matched directory
// is not descended. A matched symlink yields its resolved target, because a
// mount on the link lands on the target anyway; a dangling one hides
// nothing and is skipped.
//
// Security invariant: a pattern whose segments hold no ** except a trailing
// one (.env*, secrets/**, .jas/sessions/**) is resolved segment by segment,
// outside the walk's budget, so a command cannot unhide it by creating
// entries that sort first. Only the other patterns (**/.env, **/*.pem) rely
// on the capped walk; partial is true when the cap stopped it. Brace groups
// holding a / are expanded first, so a / never splits a segment.
// An invalid pattern matches nothing here; Wrap refuses it beforehand
// (checkBwrapSpec), so it never silently hides less.
func walkDeny(root string, patterns []string, maxEntries int, maxTime time.Duration) (matches []denyMatch, partial bool) {
	var walked []string
	for _, p := range patterns {
		p = strings.ToLower(p)
		alts, ok := expandSlashBraces(p)
		if !ok {
			walked = append(walked, p)
			continue
		}
		for _, a := range alts {
			segs := strings.Split(a, "/")
			if !direct(segs) {
				walked = append(walked, a)
				continue
			}
			for _, m := range resolveSegments(root, segs) {
				matches = appendMatch(matches, m)
			}
		}
	}
	if len(walked) == 0 {
		return matches, false
	}
	hidden := make(map[string]bool, len(matches))
	for _, m := range matches {
		hidden[m.Path] = true
	}
	deadline := time.Now().Add(maxTime)
	seen := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if path == root {
			return nil
		}
		seen++
		if seen > maxEntries || time.Now().After(deadline) {
			return errWalkCap
		}
		if err != nil {
			// An entry the walk cannot read is unreadable to the command too.
			return nil
		}
		// .git is skipped for cost: it is large and read on every command.
		if d.Name() == ".git" || hidden[path] {
			return skipEntry(d)
		}
		rel, err := filepath.Rel(root, path)
		if err != nil || !matchAny(walked, strings.ToLower(filepath.ToSlash(rel))) {
			return nil
		}
		if m, ok := matchOf(path, d); ok {
			matches = appendMatch(matches, m)
		}
		return skipEntry(d)
	})
	return matches, errors.Is(err, errWalkCap)
}

// direct reports whether a pattern can be resolved without a walk: every
// segment valid on its own and no ** except a bare last segment.
func direct(segs []string) bool {
	for i, s := range segs {
		if !doublestar.ValidatePattern(s) {
			return false
		}
		if strings.Contains(s, globStar) && (i < len(segs)-1 || s != globStar) {
			return false
		}
	}
	return segs[0] != globStar
}

const maxBraceExpansions = 64

// expandSlashBraces expands every brace group holding a / into one pattern
// per alternative, so each result splits on / into whole segments. ok is
// false when the pattern cannot be expanded safely (unbalanced braces, an
// escape, too many alternatives); it then goes to the walk whole.
func expandSlashBraces(p string) ([]string, bool) {
	if strings.Contains(p, `\`) {
		return nil, false
	}
	open, end, ok := slashGroup(p)
	if !ok {
		return nil, false
	}
	if open < 0 {
		return []string{p}, true
	}
	var out []string
	for _, alt := range splitAlts(p[open+1 : end]) {
		more, ok := expandSlashBraces(p[:open] + alt + p[end+1:])
		if !ok || len(out)+len(more) > maxBraceExpansions {
			return nil, false
		}
		out = append(out, more...)
	}
	return out, true
}

// slashGroup finds the first outermost brace group holding a /; open is -1
// when there is none, and ok false when the braces do not balance.
func slashGroup(p string) (open, end int, ok bool) {
	depth, start, slash := 0, -1, false
	for i := 0; i < len(p); i++ {
		switch p[i] {
		case '{':
			if depth == 0 {
				start, slash = i, false
			}
			depth++
		case '}':
			depth--
			if depth < 0 {
				return 0, 0, false
			}
			if depth == 0 && slash {
				return start, i, true
			}
		case '/':
			slash = slash || depth > 0
		}
	}
	if depth != 0 {
		return 0, 0, false
	}
	return -1, -1, true
}

// splitAlts splits a brace group's body on its top-level commas.
func splitAlts(body string) []string {
	var alts []string
	depth, from := 0, 0
	for i := 0; i < len(body); i++ {
		switch body[i] {
		case '{':
			depth++
		case '}':
			depth--
		case ',':
			if depth == 0 {
				alts = append(alts, body[from:i])
				from = i + 1
			}
		}
	}
	return append(alts, body[from:])
}

// resolveSegments lists the entries under dir that match segs, comparing
// lower-cased names as core does. A trailing ** matches the folder itself,
// as doublestar does, so the folder is the match. Symlinked folders are not
// descended, as the walk does not descend them.
func resolveSegments(dir string, segs []string) []denyMatch {
	if len(segs) == 0 || segs[0] == "" {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []denyMatch
	for _, e := range entries {
		if ok, _ := doublestar.Match(segs[0], strings.ToLower(e.Name())); !ok {
			continue
		}
		path := filepath.Join(dir, e.Name())
		if rest := segs[1:]; len(rest) > 0 && rest[0] != globStar {
			if e.IsDir() {
				out = append(out, resolveSegments(path, rest)...)
			}
			continue
		}
		if m, ok := matchOf(path, e); ok {
			out = append(out, m)
		}
	}
	return out
}

func appendMatch(matches []denyMatch, m denyMatch) []denyMatch {
	for _, have := range matches {
		if have == m {
			return matches
		}
	}
	return append(matches, m)
}

func matchOf(path string, d fs.DirEntry) (denyMatch, bool) {
	if d.Type()&fs.ModeSymlink == 0 {
		return denyMatch{Path: path, Dir: d.IsDir()}, true
	}
	target, err := filepath.EvalSymlinks(path)
	if err != nil {
		return denyMatch{}, false
	}
	fi, err := os.Stat(target)
	if err != nil {
		return denyMatch{}, false
	}
	return denyMatch{Path: target, Dir: fi.IsDir()}, true
}

func skipEntry(d fs.DirEntry) error {
	if d.IsDir() {
		return filepath.SkipDir
	}
	return nil
}

func matchAny(pats []string, rel string) bool {
	for _, p := range pats {
		if ok, _ := doublestar.Match(p, rel); ok {
			return true
		}
	}
	return false
}
