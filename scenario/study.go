package scenario

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/bmatcuk/doublestar/v4"
	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/tools"
)

const (
	maxAgentsMDBytes = 16 << 10
	maxToolDescRunes = 200
	maxToolNameRunes = 32
	// maxGlobRunes bounds protect paths and edit_check globs: both reach
	// later system prompts through the scenario summary.
	maxGlobRunes = 256
	// maxGlobEntries bounds the directory entries a protect glob may read
	// while looking for its first match.
	maxGlobEntries = 100_000
)

// MaxSubmits is how many submit_draft calls a study allows.
const MaxSubmits = 2

// stackLabel bounds model stack names: they reach later system prompts.
var stackLabel = regexp.MustCompile(`^[a-z0-9][a-z0-9._+-]{0,31}$`)

// AgentsDraft is AGENTS.md text the study proposed. Mode is "new" or
// "additions".
type AgentsDraft struct {
	Mode string `json:"mode"`
	Text string `json:"text"`
}

// Study holds the state of one bootstrap model study: what it read and what
// it submitted. Its tools share it, and the executor may call them in
// parallel, so every field below mu is guarded by it.
type Study struct {
	base   Result
	policy core.ExecPolicy
	known  map[string]bool
	// gated maps a stage-1 approve: always run to the tools that carry it.
	// Such a run is known only under those names, so the model cannot move
	// it into check, an edit_check hook or another tool without approval.
	gated map[string][]string

	mu       sync.Mutex
	read     ReadSet
	submits  int
	done     bool
	accepted bool
	draft    Draft
	agents   *AgentsDraft
	notes    []string
}

// NewStudy starts a study refining base. p is used when a tool call
// arrives without a policy.
func NewStudy(base Result, p core.ExecPolicy) *Study {
	known, gated := knownCommands(base.Draft)
	return &Study{base: base, policy: p, known: known, gated: gated, read: ReadSet{}}
}

// knownCommands are the stage-1 commands, which pass the backing rule
// without evidence, and the approve-gated runs kept apart from them.
func knownCommands(d Draft) (known map[string]bool, gated map[string][]string) {
	known, gated = map[string]bool{}, map[string][]string{}
	if d.Check.Value != "" {
		for _, part := range strings.Split(d.Check.Value, " && ") {
			known[strings.TrimSpace(part)] = true
		}
	}
	for _, ec := range d.EditCheck {
		known[ec.Value.Run] = true
	}
	for _, t := range d.Tools {
		if t.Value.Tool.Approve == approveAlways {
			gated[t.Value.Tool.Run] = append(gated[t.Value.Tool.Run], t.Value.Name)
		} else {
			known[t.Value.Tool.Run] = true
		}
	}
	return known, gated
}

// Tools is the study's whole tool set: nothing that writes, runs commands
// or reaches the network.
func (s *Study) Tools() []core.Tool {
	return []core.Tool{trackedRead{s}, tools.Ls{}, tools.Grep{}, submitDraft{s}}
}

// Done reports whether the study has ended: an accepted submit, or the last
// allowed one rejected.
func (s *Study) Done() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.done
}

// Outcome is the refined draft when a submit was accepted, otherwise the
// stage-1 draft with no agents text or notes.
func (s *Study) Outcome() (d Draft, agents *AgentsDraft, notes []string, accepted bool, submits int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.accepted {
		return s.base.Draft, nil, nil, false, s.submits
	}
	return s.draft, s.agents, s.notes, true, s.submits
}

func (s *Study) policyFor(p core.ExecPolicy) core.ExecPolicy {
	if p.Root == "" {
		return s.policy
	}
	return p
}

// trackedRead is tools.Read that records each file it opened, so only those
// files can back a command.
type trackedRead struct{ s *Study }

func (trackedRead) Name() string            { return tools.Read{}.Name() }
func (trackedRead) Description() string     { return tools.Read{}.Description() }
func (trackedRead) Schema() json.RawMessage { return tools.Read{}.Schema() }
func (trackedRead) Kind() core.Kind         { return tools.Read{}.Kind() }

func (t trackedRead) Call(ctx context.Context, p core.ExecPolicy, args json.RawMessage) (core.Result, error) {
	p = t.s.policyFor(p)
	res, err := tools.Read{}.Call(ctx, p, args)
	if err != nil || res.IsError {
		return res, err
	}
	var a struct {
		Path string `json:"path"`
	}
	if json.Unmarshal(args, &a) != nil {
		return res, nil
	}
	if resolved, rerr := p.ResolveRead(a.Path); rerr == nil {
		t.s.mu.Lock()
		t.s.read[resolved] = true
		t.s.mu.Unlock()
	}
	return res, nil
}

type submitDraft struct{ s *Study }

type evidenced struct {
	Value    string   `json:"value"`
	Evidence []string `json:"evidence"`
}

type answer struct {
	Types     []string   `json:"types"`
	Stacks    []string   `json:"stacks"`
	Check     *evidenced `json:"check"`
	EditCheck []struct {
		Glob     string   `json:"glob"`
		Run      string   `json:"run"`
		Evidence []string `json:"evidence"`
	} `json:"edit_check"`
	Protect []struct {
		Path     string   `json:"path"`
		Evidence []string `json:"evidence"`
	} `json:"protect"`
	Tools map[string]struct {
		Run         string   `json:"run"`
		Description string   `json:"description"`
		Evidence    []string `json:"evidence"`
	} `json:"tools"`
	AgentsMD *AgentsDraft `json:"agents_md"`
	Notes    []string     `json:"notes"`
	// Generated is accepted so an answer carrying it is not refused, then
	// dropped: lockfile entries always come from stage 1.
	Generated json.RawMessage `json:"generated"`
}

func (submitDraft) Name() string    { return "submit_draft" }
func (submitDraft) Kind() core.Kind { return core.ReadOnly }
func (submitDraft) Description() string {
	return "Submit the refined scenario draft. Every field replaces the stage-1 field; leave a field out to drop it. " +
		"Commands need evidence (path:line of a file you read) unless they are already in the stage-1 draft. " +
		"At most two calls; the first accepted call ends the study."
}

func (submitDraft) Schema() json.RawMessage {
	ev := `{"type":"array","items":{"type":"string"},"description":"path:line of a file you opened with read"}`
	return json.RawMessage(`{"type":"object","properties":{` +
		`"types":{"type":"array","items":{"type":"string","enum":["` + strings.Join(Types, `","`) + `"]}},` +
		`"stacks":{"type":"array","items":{"type":"string"}},` +
		`"check":{"type":"object","properties":{"value":{"type":"string"},"evidence":` + ev + `},"required":["value"]},` +
		`"edit_check":{"type":"array","items":{"type":"object","properties":{"glob":{"type":"string"},"run":{"type":"string"},"evidence":` + ev + `},"required":["glob","run"]}},` +
		`"protect":{"type":"array","items":{"type":"object","properties":{"path":{"type":"string"},"evidence":` + ev + `},"required":["path"]}},` +
		`"tools":{"type":"object","additionalProperties":{"type":"object","properties":{"run":{"type":"string"},"description":{"type":"string"},"evidence":` + ev + `},"required":["run"]}},` +
		`"agents_md":{"type":"object","properties":{"mode":{"type":"string","enum":["new","additions"]},"text":{"type":"string"}},"required":["mode","text"]},` +
		`"notes":{"type":"array","items":{"type":"string"}}},` +
		`"required":["types"]}`)
}

func (t submitDraft) Call(_ context.Context, p core.ExecPolicy, args json.RawMessage) (core.Result, error) {
	s := t.s
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.done {
		return core.Result{Output: "submit_draft already ended the study; this call changed nothing", IsError: true}, nil
	}
	s.submits++
	d, problems := s.judge(args, s.policyFor(p))
	if len(problems) == 0 {
		s.done, s.accepted = true, true
		s.draft, s.agents, s.notes = d.draft, d.agents, d.notes
		return core.Result{Output: "draft accepted; the study is over"}, nil
	}
	msg := "submit_draft rejected:\n- " + strings.Join(problems, "\n- ")
	if s.submits >= MaxSubmits {
		s.done = true
		msg += "\nThat was the last submit: the run is over and the stage-1 draft will be used."
	} else {
		msg += "\nFix every problem and call submit_draft once more; it is the last try."
	}
	return core.Result{Output: msg, IsError: true}, nil
}

type judged struct {
	draft  Draft
	agents *AgentsDraft
	notes  []string
}

// judge validates an answer and turns it into a draft, or lists every
// problem it found.
func (s *Study) judge(args json.RawMessage, p core.ExecPolicy) (judged, []string) {
	dec := json.NewDecoder(bytes.NewReader(args))
	dec.DisallowUnknownFields()
	var a answer
	if err := dec.Decode(&a); err != nil {
		return judged{}, []string{"invalid arguments: " + err.Error()}
	}
	if _, err := dec.Token(); err != io.EOF {
		return judged{}, []string{"invalid arguments: trailing data after the JSON object"}
	}
	problems := append(s.checkShape(a, p.Root), s.checkCommands(a, p)...)
	if len(problems) > 0 {
		return judged{}, problems
	}
	d := s.merge(a)
	b, err := Render(d, "")
	if err == nil {
		_, err = Parse(b)
	}
	if err != nil {
		return judged{}, []string{"the draft does not validate: " + err.Error()}
	}
	var notes []string
	for _, n := range a.Notes {
		notes = append(notes, stripControl(n))
	}
	return judged{draft: d, agents: a.AgentsMD, notes: notes}, nil
}

// checkShape checks everything but the commands. Free text is bounded and
// free of control characters because it reaches later prompts and terminals.
func (s *Study) checkShape(a answer, root string) []string {
	var probs []string
	add := func(format string, args ...any) { probs = append(probs, fmt.Sprintf(format, args...)) }
	if len(a.Types) == 0 {
		add("types: name at least one of %s", strings.Join(Types, ", "))
	}
	for _, ty := range a.Types {
		if !slices.Contains(Types, ty) {
			add("types: unknown type %q (one of %s)", ty, strings.Join(Types, ", "))
		}
	}
	for i, st := range a.Stacks {
		if !stackLabel.MatchString(st) {
			add("stacks[%d]: %q must match %s", i, st, stackLabel)
		}
	}
	for i, ec := range a.EditCheck {
		if strings.TrimSpace(ec.Glob) == "" || hasControl(ec.Glob) || !doublestar.ValidatePattern(ec.Glob) {
			add("edit_check[%d].glob: %q is not a valid glob", i, ec.Glob)
		} else if utf8.RuneCountInString(ec.Glob) > maxGlobRunes {
			add("edit_check[%d].glob: at most %d characters", i, maxGlobRunes)
		}
	}
	for i, pr := range a.Protect {
		if msg := s.protectProblem(pr.Path, root); msg != "" {
			add("protect[%d]: %q %s", i, pr.Path, msg)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(a.Tools)) {
		if !toolName.MatchString(name) || utf8.RuneCountInString(name) > maxToolNameRunes {
			add("tools.%s: name must match [a-z0-9_-]+, at most %d characters", name, maxToolNameRunes)
		}
		if d := a.Tools[name].Description; hasControl(d) || utf8.RuneCountInString(d) > maxToolDescRunes {
			add("tools.%s.description: one line of at most %d characters, no control characters", name, maxToolDescRunes)
		}
	}
	if m := a.AgentsMD; m != nil {
		if m.Mode != "new" && m.Mode != "additions" {
			add("agents_md.mode: %q must be new or additions", m.Mode)
		}
		if strings.TrimSpace(m.Text) == "" {
			add("agents_md.text: must not be empty (leave agents_md out instead)")
		}
		if len(m.Text) > maxAgentsMDBytes {
			add("agents_md.text: %d bytes, at most %d", len(m.Text), maxAgentsMDBytes)
		}
		if strings.ContainsFunc(m.Text, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' }) {
			add("agents_md.text: no control characters other than newline and tab")
		}
	}
	return probs
}

func (s *Study) checkCommands(a answer, p core.ExecPolicy) []string {
	var probs []string
	cmd := func(field, run string, ev []string, known map[string]bool, allowAnd bool) {
		if err := checkCommand(run, ev, known, s.read, p, allowAnd); err != nil {
			probs = append(probs, fmt.Sprintf("%s: %v", field, err))
		}
	}
	// A gated run needs the user's approval each time, which check and
	// edit_check never ask for.
	hook := func(field, run string, ev []string, allowAnd bool) {
		for _, part := range strings.Split(run, " && ") {
			if names := s.gated[strings.TrimSpace(part)]; len(names) > 0 && !s.known[strings.TrimSpace(part)] {
				probs = append(probs, fmt.Sprintf("%s: %q needs approval (tools.%s has approve: always); keep it in that tool",
					field, strings.TrimSpace(part), names[0]))
				return
			}
		}
		cmd(field, run, ev, s.known, allowAnd)
	}
	if a.Check != nil {
		if strings.TrimSpace(a.Check.Value) == "" {
			probs = append(probs, "check.value: must not be empty (leave check out to drop it)")
		} else {
			hook("check", a.Check.Value, a.Check.Evidence, true)
		}
	}
	for i, ec := range a.EditCheck {
		if strings.TrimSpace(ec.Run) == "" {
			probs = append(probs, fmt.Sprintf("edit_check[%d].run: must not be empty", i))
		} else {
			hook(fmt.Sprintf("edit_check[%d].run", i), ec.Run, ec.Evidence, false)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(a.Tools)) {
		t := a.Tools[name]
		if strings.TrimSpace(t.Run) == "" {
			probs = append(probs, fmt.Sprintf("tools.%s.run: must not be empty", name))
			continue
		}
		known := s.known
		if slices.Contains(s.gated[t.Run], name) {
			known = map[string]bool{t.Run: true}
		}
		cmd("tools."+name+".run", t.Run, t.Evidence, known, false)
	}
	return probs
}

// isControl covers what can break a line or hide text on a terminal or in a
// prompt: C0/C1 controls, format characters such as bidi overrides and
// zero-width spaces, and the Unicode line and paragraph separators.
func isControl(r rune) bool {
	return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029'
}

func hasControl(s string) bool { return strings.ContainsFunc(s, isControl) }

func stripControl(s string) string {
	return strings.Map(func(r rune) rune {
		if isControl(r) {
			return -1
		}
		return r
	}, s)
}

// protectProblem is "" when path is a valid in-repo glob that is in the
// stage-1 draft or matches something under root. A glob must really match:
// its non-glob prefix alone can be the repo root, which would let any text
// after "**/" through to later prompts.
func (s *Study) protectProblem(path, root string) string {
	switch {
	case blankPath(path):
		return "must name a path or glob inside the repo"
	case hasControl(path):
		return "must not contain control characters or line breaks"
	case utf8.RuneCountInString(path) > maxGlobRunes:
		return fmt.Sprintf("is longer than %d characters", maxGlobRunes)
	case !doublestar.ValidatePattern(path):
		return "is not a valid glob"
	case escapes(path):
		return "must stay inside the repo root"
	case slices.ContainsFunc(s.base.Draft.Protect, func(b sourced[string]) bool { return b.Value == path }):
		return ""
	}
	if !strings.ContainsAny(path, "*?[{") {
		// Lstat: a symlink named in the repo exists even when its target does not.
		if _, err := os.Lstat(filepath.Join(root, filepath.FromSlash(path))); err != nil {
			return "matches nothing in the repo"
		}
		return ""
	}
	return globProblem(path, root, maxGlobEntries)
}

var errGlobHit = errors.New("glob matched")

// globProblem looks for one match of pattern under root, reading at most
// limit directory entries and never following symlinks out.
func globProblem(pattern, root string, limit int) string {
	fsys := &cappedFS{FS: os.DirFS(root), left: limit}
	err := doublestar.GlobWalk(fsys, pattern, func(string, fs.DirEntry) error { return errGlobHit }, doublestar.WithNoFollow())
	switch {
	case errors.Is(err, errGlobHit):
		return ""
	case fsys.capped:
		return fmt.Sprintf("matched nothing in the first %d entries of the repo", limit)
	}
	return "matches nothing in the repo"
}

// cappedFS stops reading directories once left entries have been read.
type cappedFS struct {
	fs.FS
	left   int
	capped bool
}

func (c *cappedFS) ReadDir(name string) ([]fs.DirEntry, error) {
	if c.left <= 0 {
		c.capped = true
		return nil, fs.ErrPermission
	}
	es, err := fs.ReadDir(c.FS, name)
	c.left -= len(es)
	return es, err
}
