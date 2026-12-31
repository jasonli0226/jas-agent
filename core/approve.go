package core

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
	"unicode"
)

// Level is how much the approval ladder gates (design §3.1).
type Level int

const (
	Never       Level = iota // nothing is gated
	ShellOnly                // only the shell tool is gated
	AllMutating              // every mutating tool is gated
)

const summaryMax = 2000

// String returns the flag spelling of l.
func (l Level) String() string {
	switch l {
	case ShellOnly:
		return "shell"
	case AllMutating:
		return "mutating"
	default:
		return "never"
	}
}

// ParseLevel parses never|shell|mutating.
func ParseLevel(s string) (Level, error) {
	switch s {
	case "never":
		return Never, nil
	case "shell":
		return ShellOnly, nil
	case "mutating":
		return AllMutating, nil
	}
	return Never, fmt.Errorf("invalid approve level %q: want never|shell|mutating", s)
}

// Approver is the Gate for the approval ladder. Gated calls are put to the
// user on Out and answered on In; without a terminal they are Unavailable.
type Approver struct {
	Level       Level
	In          io.Reader
	Out         io.Writer
	Interactive bool
	// Redact masks secrets in the command a prompt shows (nil: none).
	Redact func(string) string

	once  sync.Once
	turn  chan struct{} // one prompt at a time; a cancelled prompt gives it up
	lines chan string   // In's lines, from one reader; closed at EOF or error
}

// start begins the one reader of In. A read cannot be interrupted, so it
// outlives a cancelled prompt; its line then answers the next prompt shown.
func (a *Approver) start() {
	a.turn = make(chan struct{}, 1)
	a.lines = make(chan string)
	go func() {
		br := bufio.NewReader(a.In)
		for {
			line, err := br.ReadString('\n')
			if line != "" {
				a.lines <- line
			}
			if err != nil {
				close(a.lines)
				return
			}
		}
	}()
}

var _ Gate = (*Approver)(nil)

// mustAsk wraps the tool of a call that is always put to the user, whatever
// the level and standing grants: a write or edit in the active profile's
// skills or memory, which every later session in every project loads.
type mustAsk struct{ Tool }

// AskAlways returns t marked as a must-ask call (see MustAsk).
func AskAlways(t Tool) Tool { return mustAsk{t} }

// MustAsk reports whether t is such a call. Gates must not let a standing
// grant cover it, nor record one for it (except skill-folder and profile
// grants in the chat gate).
func MustAsk(t Tool) bool {
	switch w := t.(type) {
	case mustAsk, sharedAsk, skillAsk, rerunAsk:
		return true
	case profileAsk:
		return w.ask.CrossProvider
	}
	return false
}

// sharedAsk is a must-ask call into the skills of an ancestor profile, whose
// change every profile extending it sees.
type sharedAsk struct {
	mustAsk
	owner string
}

// AskAlwaysShared returns t marked as a must-ask call into the skills of the
// ancestor profile owner; its prompt says so (see SummarizeTool).
func AskAlwaysShared(t Tool, owner string) Tool { return sharedAsk{mustAsk{t}, owner} }

// MustAskShared names the ancestor profile whose skills a must-ask call t
// writes into, or "" when t is not such a call.
func MustAskShared(t Tool) string {
	if s, ok := t.(sharedAsk); ok {
		return s.owner
	}
	return ""
}

// skillAsk is a must-ask call into one folder of the active profile's own
// skills. Only the chat gate lets a grant cover it, and only a grant for
// that folder (see MustAskSkill); every other gate treats it as mustAsk.
type skillAsk struct {
	mustAsk
	dir string
}

// AskAlwaysSkill returns t marked as a must-ask call into the skill folder
// dir (a resolved path).
func AskAlwaysSkill(t Tool, dir string) Tool { return skillAsk{mustAsk{t}, dir} }

// MustAskSkill returns the skill folder a must-ask call t writes into, or ""
// when t is not such a call.
func MustAskSkill(t Tool) string {
	if s, ok := t.(skillAsk); ok {
		return s.dir
	}
	return ""
}

// rerunAsk is a must-ask call that repeats a command cut off before the
// session was resumed.
type rerunAsk struct{ mustAsk }

// AskRerun returns t marked as such a call; its prompt says so.
func AskRerun(t Tool) Tool { return rerunAsk{mustAsk{t}} }

func isRerun(t Tool) bool {
	_, ok := t.(rerunAsk)
	return ok
}

// ProfileAsk describes spawn-time approval for delegating a subagent to
// another profile.
type ProfileAsk struct {
	Profile       string // target profile name (grant key)
	Summary       string // concise detail shown in prompt, e.g. "openai/gpt-5-mini, read_only"
	CrossProvider bool   // true when target (provider, base_url) differs from parent
}

type profileAsk struct {
	Tool
	ask ProfileAsk
}

// AskProfile wraps t with spawn-time approval for delegating to another
// profile. Cross-provider calls are must-ask (gated at every level);
// same-provider calls are gated at shell and mutating in chat (and mutating
// in non-interactive Approver). Both accept a per-profile always grant in chat
// unless wrapped by AskAlways (which suppresses standing grants while keeping
// the profile prompt summary and cross-provider non-interactive refusal).
func AskProfile(t Tool, ask ProfileAsk) Tool { return profileAsk{Tool: t, ask: ask} }

// ProfileAskOf returns the ProfileAsk metadata when t is a direct AskProfile
// wrapper (not overridden by AskAlways). Gates use it for standing grants.
func ProfileAskOf(t Tool) (ProfileAsk, bool) {
	if p, ok := t.(profileAsk); ok {
		return p.ask, true
	}
	return ProfileAsk{}, false
}

// unwrapProfileAsk finds a ProfileAsk through outer ask wrappers so prompt
// summaries and non-interactive cross-provider refusals still apply when
// AskAlways wraps AskProfile.
func unwrapProfileAsk(t Tool) (ProfileAsk, bool) {
	for {
		switch w := t.(type) {
		case profileAsk:
			return w.ask, true
		case mustAsk:
			t = w.Tool
		case sharedAsk:
			t = w.Tool
		case skillAsk:
			t = w.Tool
		case rerunAsk:
			t = w.Tool
		default:
			return ProfileAsk{}, false
		}
	}
}

// Commander is a tool whose call runs a command not written in its args (the
// scenario's project tool); the prompt shows it as shell prompts show theirs.
// Command returns "" when the args name no command.
type Commander interface {
	Command(args json.RawMessage) string
}

// unwrapAsk returns the tool inside a must-ask wrapper, or t itself.
func unwrapAsk(t Tool) Tool {
	switch w := t.(type) {
	case mustAsk:
		return w.Tool
	case sharedAsk:
		return w.Tool
	case skillAsk:
		return w.Tool
	case rerunAsk:
		return w.Tool
	case profileAsk:
		return w.Tool
	}
	return t
}

// SummarizeTool is SummarizeToolRedacted with no redaction.
func SummarizeTool(t Tool, args json.RawMessage) string {
	return SummarizeToolRedacted(t, args, nil)
}

// SummarizeToolRedacted is SummarizeCall for a call to t, plus the command
// it runs when t is a Commander, redacted by redact (nil is identity) and
// then sanitized, the note that a write into a parent profile's skills is
// shared, and the note that a command was cut off earlier (AskRerun). args
// must already be redacted. Every prompt builds its summary here, so each
// note shows once.
func SummarizeToolRedacted(t Tool, args json.RawMessage, redact func(string) string) string {
	if p, ok := unwrapProfileAsk(t); ok {
		prof := SanitizeLine(p.Profile)
		sum := p.Summary
		if redact != nil {
			sum = redact(sum)
		}
		s := fmt.Sprintf("profile %q", prof)
		if sum != "" {
			s += " (" + CapSummary(SanitizeLine(sum)) + ")"
		}
		if p.CrossProvider {
			s += " (cross-provider)"
		}
		return s
	}
	s := SummarizeCall(t.Name(), args)
	if c, ok := unwrapAsk(t).(Commander); ok {
		if cmd := c.Command(args); cmd != "" {
			if redact != nil {
				cmd = redact(cmd)
			}
			s += " (" + CapSummary(SanitizeLine(cmd)) + ")"
		}
	}
	if owner := MustAskShared(t); owner != "" {
		s += " (in profile " + Sanitize(owner) + "'s skills, shared with every profile that extends it)"
	}
	if isRerun(t) {
		s += " (" + rerunNote + ")"
	}
	return s
}

// Background task and subagent tools.
const (
	TaskShellTool    = "task_shell"
	TaskResearchTool = "task_research"
	SubagentTool     = "subagent"
	TaskStatusTool   = "task_status"
	TaskOutputTool   = "task_output"
)

// ShellTool reports whether name runs a shell command: shell, or task_shell,
// which gates, grants and summarizes the same way.
func ShellTool(name string) bool {
	return name == "shell" || name == TaskShellTool
}

// Gated reports whether a call to t needs approval at level.
func Gated(level Level, t Tool) bool {
	if MustAsk(t) {
		return true
	}
	if _, ok := ProfileAskOf(t); ok {
		return level == ShellOnly || level == AllMutating
	}
	switch level {
	case AllMutating:
		return t.Kind() == Mutating
	case ShellOnly:
		// A project tool runs a command too, so it is gated like shell.
		return ShellTool(t.Name()) || t.Name() == "project"
	}
	return false
}

// Allow implements Gate.
func (a *Approver) Allow(ctx context.Context, t Tool, args json.RawMessage, preview func() *Diff) (Decision, error) {
	return a.allowWith(ctx, a.Level, a.Redact, t, args, preview)
}

func (a *Approver) allowWith(ctx context.Context, level Level, redact func(string) string, t Tool, args json.RawMessage, preview func() *Diff) (Decision, error) {
	if p, ok := ProfileAskOf(t); ok && !p.CrossProvider && !a.Interactive && level == ShellOnly {
		return AutoGranted, nil
	}
	if !Gated(level, t) {
		return AutoGranted, nil
	}
	if !a.Interactive {
		// At never the caller chose a run that is not gated: only this call
		// is refused, and the exit code stays the run's own.
		if p, ok := unwrapProfileAsk(t); ok && p.CrossProvider && level == Never {
			return Refused, nil
		}
		if isRerun(t) && level == Never {
			return Refused, nil
		}
		return Unavailable, nil
	}
	prompt := diffBlock(t.Name(), preview) + fmt.Sprintf("approve %s: %s? [y/N] ", t.Name(), SummarizeToolRedacted(t, args, redact))

	ok, err := a.ask(ctx, prompt)
	if err != nil || !ok {
		return Denied, err
	}
	return Granted, nil
}

// WithMinLevel returns a Gate (also implementing ResultReviewer and
// ActionReviewer) backed by a whose approval level is at least min, sharing
// a's stdin reader and prompt turn lock. A non-nil redact overrides a.Redact
// for prompts shown through the returned gate.
func (a *Approver) WithMinLevel(min Level, redact func(string) string) Gate {
	if a == nil {
		return nil
	}
	if redact == nil {
		redact = a.Redact
	}
	return &approverFloor{base: a, level: max(a.Level, min), redact: redact}
}

type approverFloor struct {
	base   *Approver
	level  Level
	redact func(string) string
}

var (
	_ Gate           = (*approverFloor)(nil)
	_ ResultReviewer = (*approverFloor)(nil)
	_ ActionReviewer = (*approverFloor)(nil)
)

func (f *approverFloor) Allow(ctx context.Context, t Tool, args json.RawMessage, preview func() *Diff) (Decision, error) {
	return f.base.allowWith(ctx, f.level, f.redact, t, args, preview)
}

func (f *approverFloor) Review(ctx context.Context, t Tool, args json.RawMessage, r UntrustedResult) (Decision, error) {
	return f.base.reviewWith(ctx, f.level, f.redact, t, args, r)
}

func (f *approverFloor) ReviewAction(ctx context.Context, t Tool, args json.RawMessage, act UntrustedAction) (Decision, error) {
	return f.base.reviewActionWith(ctx, f.level, f.redact, t, args, act)
}

// ask writes prompt and reads one y/N answer, holding the turn so prompts
// from concurrent calls never interleave.
func (a *Approver) ask(ctx context.Context, prompt string) (bool, error) {
	a.once.Do(a.start)
	select {
	case a.turn <- struct{}{}:
	case <-ctx.Done():
		return false, ctx.Err()
	}
	defer func() { <-a.turn }()
	if _, err := io.WriteString(a.Out, prompt); err != nil {
		return false, fmt.Errorf("write approval prompt: %w", err)
	}
	select {
	case <-ctx.Done():
		return false, ctx.Err()
	case line, ok := <-a.lines:
		// EOF with no answer, or a read error, is a refusal (the default is N).
		if !ok {
			return false, nil
		}
		switch strings.ToLower(strings.TrimSpace(line)) {
		case "y", "yes":
			return true, nil
		}
		return false, nil
	}
}

var _ ResultReviewer = (*Approver)(nil)

// Review implements ResultReviewer. Without a guard verdict a run that cannot
// ask is AutoGranted, not Unavailable: core logs an approval event for every
// Unavailable with no guard, which would change every no-guard receipt. With
// a verdict, Unavailable lets core pass a clean page and deny the rest.
func (a *Approver) Review(ctx context.Context, t Tool, args json.RawMessage, r UntrustedResult) (Decision, error) {
	return a.reviewWith(ctx, a.Level, a.Redact, t, args, r)
}

func (a *Approver) reviewWith(ctx context.Context, level Level, redact func(string) string, t Tool, args json.RawMessage, r UntrustedResult) (Decision, error) {
	v := r.Verdict
	if v != nil && v.Class == VerdictClean {
		return AutoGranted, nil
	}
	if !a.Interactive || level == Never {
		if v == nil {
			return AutoGranted, nil
		}
		return Unavailable, nil
	}
	ok, err := a.ask(ctx, reviewPromptWith(redact, t, args, r))
	if err != nil || !ok {
		return Denied, err
	}
	return Granted, nil
}

func applyRedact(redact func(string) string, s string) string {
	if redact != nil {
		return redact(s)
	}
	return s
}

func reviewPromptWith(redact func(string) string, t Tool, args json.RawMessage, r UntrustedResult) string {
	lines, total := PreviewLines(r.Text)
	var b strings.Builder
	fmt.Fprintf(&b, "review %s: %s  (%s, %d lines)\n", Sanitize(applyRedact(redact, t.Name())), reviewTargetWith(redact, t, args, r), HumanSize(len(r.Text)), total)
	for _, l := range lines {
		b.WriteString("  │ " + CutRunes(SanitizeLine(applyRedact(redact, l)), ReviewPreviewCols) + "\n")
	}
	if v := r.Verdict; v != nil {
		b.WriteString("  " + Sanitize(applyRedact(redact, VerdictLine(v))) + "\n")
		if v.Class == VerdictFlagged {
			b.WriteString("  WARNING: the guard flagged this page as likely prompt injection\n")
		}
	}
	b.WriteString("allow the model to read it? [y/N] ")
	return b.String()
}

// reviewTargetWith names what was fetched: "<from → >host<path>" for a page,
// "host<path> · command" for shell output, the query for a search.
func reviewTargetWith(redact func(string) string, t Tool, args json.RawMessage, r UntrustedResult) string {
	var s string
	if t.Name() == "shell" {
		var c struct {
			Command string `json:"command"`
		}
		_ = json.Unmarshal(args, &c)
		s = c.Command
		if r.Host != "" {
			s = r.Host + r.Path + " · " + s
		}
	} else if t.Name() == "web_fetch" {
		s = r.Host + r.Path
		if r.From != "" {
			s = r.From + " → " + s
		}
	} else {
		var q struct {
			Query string `json:"query"`
		}
		_ = json.Unmarshal(args, &q)
		s = q.Query
	}
	return Sanitize(CutRunes(applyRedact(redact, s), ReviewPreviewCols))
}

// diffBlock is the would-be diff as plain rows under a "<tool> <path>"
// header, one per line, or "" when there is no preview or nothing visible
// changes.
func diffBlock(tool string, preview func() *Diff) string {
	if preview == nil {
		return ""
	}
	d := preview()
	if d == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString(Sanitize(tool) + " " + Sanitize(d.Path) + "\n")
	for _, row := range FormatDiffPlain(d) {
		b.WriteString(row + "\n")
	}
	return b.String()
}

// SummarizeCall is the one-line, length-capped description shown in the prompt:
// the command for shell, the path for write/edit, or the raw args when that
// field is absent. Control and format runes are shown as visible escapes so
// the text cannot rewrite the prompt; a cut is marked explicitly.
func SummarizeCall(tool string, args json.RawMessage) string {
	var m map[string]any
	_ = json.Unmarshal(args, &m)
	if tool == SubagentTool {
		return summarizeSubagentCall(m, args)
	}
	key := "path"
	switch {
	case ShellTool(tool):
		key = "command"
	case tool == "project":
		key = "name"
	}
	raw, _ := m[key].(string)
	s := SanitizeLine(raw) // the user approves the command as written
	if s == "" {
		s = Sanitize(string(args))
	}
	return CapSummary(s)
}

func summarizeSubagentCall(m map[string]any, raw json.RawMessage) string {
	prompt, _ := m["prompt"].(string)
	first := ""
	for _, line := range strings.Split(prompt, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			first = SanitizeLine(line)
			break
		}
	}
	mode, _ := m["mode"].(string)
	if mode == "" {
		mode = "read_only"
	}
	parts := []string{Sanitize(mode)}
	if bg, _ := m["background"].(bool); bg {
		parts = append(parts, "bg")
	}
	if prof, _ := m["profile"].(string); prof != "" {
		parts = append(parts, Sanitize(prof))
	}
	if first == "" {
		return CapSummary(Sanitize(string(raw)))
	}
	return CapSummary("(" + strings.Join(parts, ", ") + ") " + first)
}

// CapSummary cuts s to summaryMax runes, marking the cut.
func CapSummary(s string) string {
	if r := []rune(s); len(r) > summaryMax {
		s = fmt.Sprintf("%s …[+%d more chars]", string(r[:summaryMax]), len(r)-summaryMax)
	}
	return s
}

// SanitizeLine is Sanitize for one line whose spacing matters (a shell
// command, a grep pattern): newlines and tabs become spaces, but runs of
// spaces are kept, and only the ends are trimmed.
func SanitizeLine(s string) string {
	return strings.TrimSpace(escapeRunes(s))
}

// escapeRunes writes newlines and tabs as spaces and escapes control and
// format runes.
func escapeRunes(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\n' || r == '\r' || r == '\t':
			b.WriteByte(' ')
		default:
			writeEscaped(&b, r)
		}
	}
	return b.String()
}

// SanitizeText escapes control and format runes like Sanitize but keeps
// newlines, tabs and spacing, for multi-line output whose layout matters
// (a background task's log tail).
func SanitizeText(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r == '\n' || r == '\t' {
			b.WriteRune(r)
			continue
		}
		writeEscaped(&b, r)
	}
	return b.String()
}

// writeEscaped writes r, escaped when it is a control or format rune.
func writeEscaped(b *strings.Builder, r rune) {
	switch {
	case unicode.IsControl(r) || unicode.Is(unicode.Cf, r):
		if r < 0x100 {
			fmt.Fprintf(b, "\\x%02x", r)
		} else {
			fmt.Fprintf(b, "\\u%04x", r)
		}
	default:
		b.WriteRune(r)
	}
}

// Sanitize escapes control and format runes (ESC, backspace, NUL, bidi
// overrides, ...) and collapses whitespace to single spaces, so untrusted
// text is safe to print on a terminal.
func Sanitize(s string) string {
	return strings.Join(strings.Fields(escapeRunes(s)), " ")
}

var _ ActionReviewer = (*Approver)(nil)

// ReviewAction implements ActionReviewer. A clean verdict runs without a
// prompt; with no one to ask, core runs only a clean call, so every other
// verdict is Unavailable.
func (a *Approver) ReviewAction(ctx context.Context, t Tool, args json.RawMessage, act UntrustedAction) (Decision, error) {
	return a.reviewActionWith(ctx, a.Level, a.Redact, t, args, act)
}

func (a *Approver) reviewActionWith(ctx context.Context, level Level, redact func(string) string, t Tool, args json.RawMessage, act UntrustedAction) (Decision, error) {
	if v := act.Verdict; v != nil && v.Class == VerdictClean {
		return AutoGranted, nil
	}
	if !a.Interactive || level == Never {
		return Unavailable, nil
	}
	ok, err := a.ask(ctx, actionPromptWith(redact, t, act))
	if err != nil || !ok {
		return Denied, err
	}
	return Granted, nil
}

// actionPromptWith shows the guard's view of the call, not the raw arguments:
// act.Args is what the guard scored.
func actionPromptWith(redact func(string) string, t Tool, act UntrustedAction) string {
	var b strings.Builder
	fmt.Fprintf(&b, "review %s after untrusted content: %s\n", Sanitize(applyRedact(redact, t.Name())), CapSummary(SanitizeLine(applyRedact(redact, act.Args))))
	if v := act.Verdict; v != nil {
		b.WriteString("  " + Sanitize(applyRedact(redact, VerdictLine(v))) + "\n")
		if v.Class == VerdictFlagged {
			b.WriteString("  WARNING: flagged " + Sanitize(applyRedact(redact, strings.Join(FlaggedKeys(v), ", "))) + "\n")
		}
	}
	b.WriteString("allow this call? [y/N] ")
	return b.String()
}
