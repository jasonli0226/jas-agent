package scenario

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const (
	// maxWalkDepth is the deepest path (in components) the extension walk sees.
	maxWalkDepth = 4
	// maxWalkFiles stops the extension walk in very large trees.
	maxWalkFiles = 20000
)

// walkFileCap is maxWalkFiles; a variable so tests can lower it.
var walkFileCap = maxWalkFiles

// walkSkip are directory names the extension walk never enters.
var walkSkip = []string{".git", "node_modules", "vendor", "target", "dist", "build", ".venv", ".jas"}

// errWalkCap ends the walk at walkFileCap files.
var errWalkCap = errors.New("walk cap")

// walkExts returns, for each extension in exts, the first repo-relative
// path ending in it. WalkDir never follows symlinked directories, so the
// walk cannot leave the root or loop.
func (s *scanner) walkExts(exts []string) map[string]string {
	found := map[string]string{}
	files := 0
	err := filepath.WalkDir(s.root, func(abs string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // unreadable entry: skip it, keep walking
		}
		rel, _ := filepath.Rel(s.root, abs)
		rel = filepath.ToSlash(rel)
		if rel == "." {
			return nil
		}
		depth := strings.Count(rel, "/") + 1
		if d.IsDir() {
			if slices.Contains(walkSkip, d.Name()) || depth >= maxWalkDepth {
				return filepath.SkipDir
			}
			return nil
		}
		if files++; files > walkFileCap {
			return errWalkCap
		}
		ext := strings.TrimPrefix(filepath.Ext(d.Name()), ".")
		if slices.Contains(exts, ext) {
			if _, ok := found[ext]; !ok {
				found[ext] = rel
			}
		}
		return nil
	})
	if errors.Is(err, errWalkCap) {
		s.warnf("scan stopped after %d files", walkFileCap)
	}
	return found
}

// insideRoot reports whether abs, with symlinks resolved, stays inside the
// root and is not denied. A path that does not resolve is refused.
func (s *scanner) insideRoot(abs string) bool {
	r, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(s.root, r)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	return !s.deny(r)
}

// isSymlink reports whether rel is a symlink (not followed).
func (s *scanner) isSymlink(rel string) bool {
	fi, err := os.Lstat(s.abs(rel))
	return err == nil && fi.Mode()&fs.ModeSymlink != 0
}

func (s *scanner) scanExts() {
	found := s.walkExts([]string{"ipynb", "tf"})
	for _, ext := range []string{"ipynb", "tf"} {
		if p, ok := found[ext]; ok {
			s.facts.add("glob:"+ext, p)
		}
	}
}
