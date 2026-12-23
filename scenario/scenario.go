// Package scenario reads a repo's .jas/scenario.yaml: what the repo is, the
// command that says the work is good, protected paths and named tools.
package scenario

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

// File is the scenario's path relative to the repo root.
const File = ".jas/scenario.yaml"

// MaxFileBytes caps every repo file the package reads, the scenario included.
const MaxFileBytes = 1 << 20

// Types is the v1 set of repo types.
var Types = []string{"web", "server", "cli", "library", "ml", "infra", "other"}

const (
	// DefaultTimeout bounds a tool and the end-of-run check.
	DefaultTimeout = 10 * time.Minute
	// DefaultEditCheckTimeout bounds one edit_check command.
	DefaultEditCheckTimeout = 30 * time.Second

	approveAlways = "always"
)

var toolName = regexp.MustCompile(`^[a-z0-9_-]+$`)

// EditCheck is a fast per-file check run after a write or edit to a path
// matching Glob; {file} in Run is the edited path.
type EditCheck struct {
	Glob string `yaml:"glob"`
	Run  string `yaml:"run"`
}

// Generated is a file a tool writes as a side effect.
type Generated struct {
	Path       string `yaml:"path"`
	Regenerate string `yaml:"regenerate"`
}

// Tool is a named project command the model can run.
type Tool struct {
	Run         string        `yaml:"run"`
	Description string        `yaml:"description"`
	Approve     string        `yaml:"approve"` // "" or "always"
	Timeout     time.Duration `yaml:"-"`       // 0 = DefaultTimeout
}

// AlwaysAsks reports approve: always: the tool asks at every approval level
// and no grant covers it.
func (t Tool) AlwaysAsks() bool { return t.Approve == approveAlways }

// Scenario is a parsed .jas/scenario.yaml. Every field is optional.
type Scenario struct {
	Types     []string
	Stacks    []string
	Check     string
	EditCheck []EditCheck
	Protect   []string
	Generated []Generated
	Tools     map[string]Tool
	Hash      string // core.ContentHash of the file bytes; set by Load
}

type fileTool struct {
	Tool    `yaml:",inline"`
	Timeout string `yaml:"timeout"`
}

type fileScenario struct {
	Types     []string            `yaml:"types"`
	Stacks    []string            `yaml:"stacks"`
	Check     string              `yaml:"check"`
	EditCheck []EditCheck         `yaml:"edit_check"`
	Protect   []string            `yaml:"protect"`
	Generated []Generated         `yaml:"generated"`
	Tools     map[string]fileTool `yaml:"tools"`
}

func errf(format string, a ...any) error {
	return fmt.Errorf("%s: %s", File, fmt.Sprintf(format, a...))
}

// unknownFieldRe matches the decoder's message for an unknown key, which
// names jas's internal Go type.
var unknownFieldRe = regexp.MustCompile(`^(line \d+): field (.+) not found in type \S+$`)

// decodeErr words a decode error for the file's author: one line per
// problem, unknown keys named as keys.
func decodeErr(err error) string {
	var te *yaml.TypeError
	if !errors.As(err, &te) {
		return err.Error()
	}
	lines := make([]string, len(te.Errors))
	for i, e := range te.Errors {
		if m := unknownFieldRe.FindStringSubmatch(e); m != nil {
			e = fmt.Sprintf("%s: unknown key %q", m[1], m[2])
		}
		lines[i] = e
	}
	return strings.Join(lines, "; ")
}

// Parse decodes b strictly (unknown keys are an error) and validates it.
func Parse(b []byte) (Scenario, error) {
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	var f fileScenario
	if err := dec.Decode(&f); err != nil && !errors.Is(err, io.EOF) {
		return Scenario{}, errf("%s", decodeErr(err))
	}
	s := Scenario{
		Types: f.Types, Stacks: f.Stacks, Check: f.Check,
		EditCheck: f.EditCheck, Protect: f.Protect, Generated: f.Generated,
	}
	if len(f.Tools) > 0 {
		s.Tools = make(map[string]Tool, len(f.Tools))
	}
	for name, ft := range f.Tools {
		t := ft.Tool
		if ft.Timeout != "" {
			d, err := time.ParseDuration(ft.Timeout)
			if err != nil || d <= 0 {
				return Scenario{}, errf("tools.%s.timeout: %q is not a positive duration such as 30s or 2h", name, ft.Timeout)
			}
			t.Timeout = d
		}
		s.Tools[name] = t
	}
	s.normalize()
	if err := s.Validate(); err != nil {
		return Scenario{}, err
	}
	return s, nil
}
