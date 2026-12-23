package gitx

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// rawGit is a git child started without ReadOnly.
var rawGit = regexp.MustCompile(`exec\.Command(Context)?\(\s*(?:[^,"]*,\s*)?"git"`)

func TestRawGitPattern(t *testing.T) {
	for _, src := range []string{
		`exec.Command("git", "status")`,
		"exec.CommandContext(ctx,\n\t\"git\", \"log\")",
		`exec.CommandContext(context.Background(), "git")`,
		"exec.Command(\n\t\"git\",\n)",
	} {
		if !rawGit.MatchString(src) {
			t.Errorf("%q: want matched", src)
		}
	}
	for _, src := range []string{`exec.Command("go", "test")`, `exec.Command(shell, "-c", "git status")`} {
		if rawGit.MatchString(src) {
			t.Errorf("%q: want not matched", src)
		}
	}
}

// Every non-test git child goes through ReadOnly; this file's own helper and
// the test fixtures are the exceptions.
func TestNoRawGitCommands(t *testing.T) {
	root := filepath.Join("..", "..")
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == ".git" || d.Name() == ".jas" || d.Name() == "testutil" || d.Name() == "gitx") {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if loc := rawGit.FindIndex(b); loc != nil {
			t.Errorf("%s: git started without gitx.ReadOnly: %s", p, b[loc[0]:loc[1]])
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
