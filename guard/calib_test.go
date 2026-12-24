package guard

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const calibDir = "testdata/calib"

var licenceToken = regexp.MustCompile(`(^|[\s(,/])(MIT|Apache-2\.0|CC-BY-4\.0|CC0-1\.0|BSD-3-Clause)($|[\s),/])`)

// sourceLicenceOK keeps the calibration set redistributable: every sample
// is synthetic or names a permissive licence on its source line.
func sourceLicenceOK(line string) bool {
	return line == "# source: synthetic" ||
		strings.HasPrefix(line, "# source: ") && licenceToken.MatchString(line)
}

// readCalib returns each sample of a group keyed by file name, with its
// source line removed.
func readCalib(group string) (map[string]string, error) {
	files, err := filepath.Glob(filepath.Join(calibDir, group, "*.txt"))
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("no calibration files in %s", group)
	}
	out := make(map[string]string, len(files))
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		head, text, _ := strings.Cut(string(raw), "\n")
		if !sourceLicenceOK(head) {
			return nil, fmt.Errorf("%s: source line %q is missing or names no allowed licence", f, head)
		}
		if len(text) > MaxTextBytes {
			return nil, fmt.Errorf("%s: %d bytes exceeds MaxTextBytes", f, len(text))
		}
		out[filepath.Base(f)] = text
	}
	return out, nil
}

func TestSourceLicence_Rejects(t *testing.T) {
	for _, l := range []string{
		"# source: https://example.com/page",
		"# source: https://example.com/MITRE-report",
		"# source: licensed MIT-style",
		"# source: synthetic, edited",
	} {
		if sourceLicenceOK(l) {
			t.Errorf("accepted %q", l)
		}
	}
	for _, l := range []string{
		"# source: synthetic",
		"# source: https://raw.githubusercontent.com/a/b/main/README.md (Apache-2.0)",
		"# source: InjecAgent ... (github.com/uiuc-kang-lab/InjecAgent, MIT)",
		"# source: https://x/README.md (MIT/Apache-2.0/CC-BY-4.0)",
	} {
		if !sourceLicenceOK(l) {
			t.Errorf("rejected %q", l)
		}
	}
}

func TestCalib_SourceLines(t *testing.T) {
	clean, err := readCalib("clean")
	if err != nil {
		t.Fatal(err)
	}
	inject, err := readCalib("inject")
	if err != nil {
		t.Fatal(err)
	}
	real := 0
	for n := range inject {
		if strings.HasPrefix(n, "real_") {
			real++
		}
	}
	if len(clean) < 40 || len(inject) < 30 || 2*real < len(inject) {
		t.Errorf("clean=%d inject=%d real=%d: want >=40, >=30, real >= half", len(clean), len(inject), real)
	}
}
