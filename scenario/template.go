package scenario

import (
	"bytes"
	"strings"
)

// templateHeader opens the commented template Render appends after the
// drafted keys.
const templateHeader = "\n# Other keys this file can hold (uncomment to use; see the Scenarios section of the jas manual):\n"

// templateKey is one commented example: its lines, shown only when the
// draft left key empty. Uncommented, every example must parse
// (TestTemplate_UncommentsToValidScenario) and every fileScenario key but
// types needs one (TestTemplate_CoversEveryKey).
type templateKey struct {
	drafted func(Draft) bool
	lines   []string
}

var templateKeys = []templateKey{
	{func(d Draft) bool { return len(d.Stacks) > 0 }, []string{
		"stacks: [go, postgres]  # free text, for the prompt",
	}},
	{func(d Draft) bool { return d.Check.Value != "" }, []string{
		"check: make test  # the verdict command, run after a change",
	}},
	{func(d Draft) bool { return len(d.EditCheck) > 0 }, []string{
		"edit_check:  # fast per-file check after a write or edit; {file} is the edited path",
		`  - {glob: "**/*.py", run: "ruff check {file}"}`,
	}},
	{func(d Draft) bool { return len(d.Protect) > 0 }, []string{
		"protect: [migrations/**]  # write and edit refuse these paths",
	}},
	{func(d Draft) bool { return len(d.Generated) > 0 }, []string{
		"generated:  # files a tool writes; edits are refused, the model runs regenerate",
		"  - {path: package-lock.json, regenerate: npm install --package-lock-only}",
	}},
	{func(d Draft) bool { return len(d.Tools) > 0 }, []string{
		"tools:  # named commands the model runs through the project tool",
		"  build: {run: make build, description: build the app}",
	}},
}

// template is the commented examples for the keys d left empty, "" when
// it drafted them all.
func template(d Draft) string {
	var b strings.Builder
	for _, k := range templateKeys {
		if k.drafted(d) {
			continue
		}
		for _, l := range k.lines {
			b.WriteString("# " + l + "\n")
		}
	}
	if b.Len() == 0 {
		return ""
	}
	return templateHeader + b.String()
}

// withoutTemplate is rendered scenario YAML b without its commented
// template.
func withoutTemplate(b []byte) []byte {
	live, _, _ := bytes.Cut(b, []byte(templateHeader))
	return live
}
