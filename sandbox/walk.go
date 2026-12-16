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
// is not descended; .git is skipped. A matched symlink yields its resolved
// target, because a mount on the link lands on the target anyway; a
// dangling one hides nothing and is skipped. partial is true when the cap
// stopped the walk, so later entries went unchecked.
func walkDeny(root string, patterns []string, maxEntries int, maxTime time.Duration) (matches []denyMatch, partial bool) {
	pats := make([]string, len(patterns))
	for i, p := range patterns {
		pats[i] = strings.ToLower(p)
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
		if d.Name() == ".git" {
			return skipEntry(d)
		}
		rel, err := filepath.Rel(root, path)
		if err != nil || !matchAny(pats, strings.ToLower(filepath.ToSlash(rel))) {
			return nil
		}
		if m, ok := matchOf(path, d); ok {
			matches = append(matches, m)
		}
		return skipEntry(d)
	})
	return matches, errors.Is(err, errWalkCap)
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
