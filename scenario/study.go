package scenario

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/bmatcuk/doublestar/v4"
	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/tools"
)

const (
	maxAgentsMDBytes = 16 << 10
	maxSubmits       = 2
)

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
	return &Study{base: base, policy: p, known: knownCommands(base.Draft), read: ReadSet{}}
}

// knownCommands are the stage-1 commands, which pass the backing rule
// without evidence.
func knownCommands(d Draft) map[string]bool {
	known := map[string]bool{}
	if d.Check.Value != "" {
		for _, part := range strings.Split(d.Check.Value, " && ") {
			known[strings.TrimSpace(part)] = true
		}
	}
	for _, ec := range d.EditCheck {
		known[ec.Value.Run] = true
	}
	for _, t := range d.Tools {
		known[t.Value.Tool.Run] = true
	}
	return known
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
	if s.submits >= maxSubmits {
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
	problems := s.checkAnswer(a, p)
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
	return judged{draft: d, agents: a.AgentsMD, notes: a.Notes}, nil
}

func (s *Study) checkAnswer(a answer, p core.ExecPolicy) []string {
	var probs []string
	add := func(format string, args ...any) { probs = append(probs, fmt.Sprintf(format, args...)) }
	cmd := func(field, run string, ev []string, allowAnd bool) {
		if err := checkCommand(run, ev, s.known, s.read, p, allowAnd); err != nil {
			add("%s: %v", field, err)
		}
	}
	if len(a.Types) == 0 {
		add("types: name at least one of %s", strings.Join(Types, ", "))
	}
	for _, ty := range a.Types {
		if !slices.Contains(Types, ty) {
			add("types: unknown type %q (one of %s)", ty, strings.Join(Types, ", "))
		}
	}
	for i, st := range a.Stacks {
		if strings.TrimSpace(st) == "" {
			add("stacks[%d]: must not be empty", i)
		}
	}
	if a.Check != nil {
		if strings.TrimSpace(a.Check.Value) == "" {
			add("check.value: must not be empty (leave check out to drop it)")
		} else {
			cmd("check", a.Check.Value, a.Check.Evidence, true)
		}
	}
	for i, ec := range a.EditCheck {
		if strings.TrimSpace(ec.Glob) == "" || !doublestar.ValidatePattern(ec.Glob) {
			add("edit_check[%d].glob: %q is not a valid glob", i, ec.Glob)
		}
		if strings.TrimSpace(ec.Run) == "" {
			add("edit_check[%d].run: must not be empty", i)
		} else {
			cmd(fmt.Sprintf("edit_check[%d].run", i), ec.Run, ec.Evidence, false)
		}
	}
	for i, pr := range a.Protect {
		if msg := s.protectProblem(pr.Path, p.Root); msg != "" {
			add("protect[%d]: %q %s", i, pr.Path, msg)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(a.Tools)) {
		t := a.Tools[name]
		if !toolName.MatchString(name) {
			add("tools.%s: name must match [a-z0-9_-]+", name)
		}
		if strings.TrimSpace(t.Run) == "" {
			add("tools.%s.run: must not be empty", name)
		} else {
			cmd("tools."+name+".run", t.Run, t.Evidence, false)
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
	}
	return probs
}

// protectProblem is "" when path is a valid in-repo glob that is in the
// stage-1 draft or whose non-glob prefix exists under root.
func (s *Study) protectProblem(path, root string) string {
	switch {
	case blankPath(path):
		return "must name a path or glob inside the repo"
	case !doublestar.ValidatePattern(path):
		return "is not a valid glob"
	case escapes(path):
		return "must stay inside the repo root"
	case slices.ContainsFunc(s.base.Draft.Protect, func(b sourced[string]) bool { return b.Value == path }):
		return ""
	}
	prefix := path
	if i := strings.IndexAny(path, "*?[{"); i >= 0 {
		prefix = path[:max(strings.LastIndex(path[:i], "/"), 0)]
	}
	// Lstat: a symlink named in the repo exists even when its target does not.
	if _, err := os.Lstat(filepath.Join(root, filepath.FromSlash(prefix))); err != nil {
		return "matches nothing in the repo"
	}
	return ""
}

// merge replaces the stage-1 fields with the answer's. A value equal to a
// stage-1 value keeps the stage-1 evidence; any other is marked Model.
func (s *Study) merge(a answer) Draft {
	base := s.base.Draft
	d := Draft{Generated: base.Generated, Warnings: base.Warnings}
	d.Types = mergePicks(base.Types, a.Types, "types", &d.Removed)
	d.Stacks = mergePicks(base.Stacks, a.Stacks, "stacks", &d.Removed)

	var check []sourced[string]
	if a.Check != nil {
		check = []sourced[string]{{Value: a.Check.Value, Evidence: a.Check.Evidence, Model: true}}
	}
	var baseCheck []sourced[string]
	if base.Check.Value != "" {
		baseCheck = []sourced[string]{base.Check}
	}
	if c := mergeSourced(baseCheck, check, eqValue[string], func(v string) string { return "check: " + v }, &d.Removed); len(c) > 0 {
		d.Check = c[0]
	}

	var ecs []sourced[EditCheck]
	for _, ec := range a.EditCheck {
		ecs = append(ecs, sourced[EditCheck]{Value: EditCheck{ec.Glob, ec.Run}, Evidence: ec.Evidence, Model: true})
	}
	d.EditCheck = mergeSourced(base.EditCheck, ecs, eqValue[EditCheck],
		func(v EditCheck) string { return "edit_check: " + v.Glob + ": " + v.Run }, &d.Removed)

	var prot []sourced[string]
	for _, pr := range a.Protect {
		prot = append(prot, sourced[string]{Value: pr.Path, Evidence: pr.Evidence, Model: true})
	}
	d.Protect = mergeSourced(base.Protect, prot, eqValue[string], func(v string) string { return "protect: " + v }, &d.Removed)

	var tls []sourced[namedTool]
	for _, name := range slices.Sorted(maps.Keys(a.Tools)) {
		t := a.Tools[name]
		tool := Tool{Run: t.Run, Description: t.Description}
		// A tool the user must approve stays approve-gated whatever the model proposes.
		if i := slices.IndexFunc(base.Tools, func(b sourced[namedTool]) bool { return b.Value.Name == name }); i >= 0 {
			tool.Approve = base.Tools[i].Value.Tool.Approve
		}
		tls = append(tls, sourced[namedTool]{Value: namedTool{name, tool}, Evidence: t.Evidence, Model: true})
	}
	d.Tools = mergeSourced(base.Tools, tls, sameTool,
		func(v namedTool) string { return "tools: " + v.Name + ": " + v.Tool.Run }, &d.Removed)
	return d
}

func eqValue[T comparable](base, ans T) bool { return base == ans }

// sameTool treats a model tool as the stage-1 one when only its missing
// description differs.
func sameTool(base, ans namedTool) bool {
	return base.Name == ans.Name && base.Tool.Run == ans.Tool.Run &&
		(ans.Tool.Description == "" || ans.Tool.Description == base.Tool.Description)
}

func mergeSourced[T any](base, ans []sourced[T], eq func(base, ans T) bool, show func(T) string, removed *[]string) []sourced[T] {
	out := make([]sourced[T], 0, len(ans))
	for _, v := range ans {
		if i := slices.IndexFunc(base, func(b sourced[T]) bool { return eq(b.Value, v.Value) }); i >= 0 {
			v = base[i]
		}
		out = append(out, v)
	}
	for _, b := range base {
		if !slices.ContainsFunc(ans, func(v sourced[T]) bool { return eq(b.Value, v.Value) }) {
			*removed = append(*removed, show(b.Value))
		}
	}
	return out
}

func mergePicks(base []Pick, names []string, field string, removed *[]string) []Pick {
	out := make([]Pick, 0, len(names))
	for _, n := range names {
		if i := slices.IndexFunc(base, func(b Pick) bool { return b.Name == n }); i >= 0 {
			out = append(out, base[i])
		} else {
			out = append(out, Pick{Name: n, Model: true})
		}
	}
	for _, b := range base {
		if !slices.Contains(names, b.Name) {
			*removed = append(*removed, field+": "+b.Name)
		}
	}
	return out
}
