package receipt

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/jasonli0226/jas-agent/core"
)

// Summary is the outcome of one session log, derived from it, never a
// replacement for it. Counts and tokens cover every open; the outcome fields
// (with the output checks and structured output) come from the last open only.
type Summary struct {
	SessionID        string              `json:"session_id,omitempty"`
	Path             string              `json:"path,omitempty"`
	Opens            int                 `json:"opens"`
	Ended            bool                `json:"ended"`
	Status           string              `json:"status,omitempty"`
	ExitCode         *int                `json:"exit_code,omitempty"`
	Reason           string              `json:"reason,omitempty"`
	Turns            int                 `json:"turns"`
	PromptTokens     int                 `json:"prompt_tokens"`
	CompletionTokens int                 `json:"completion_tokens"`
	CachedTokens     int                 `json:"cached_tokens"`
	CacheWriteTokens int                 `json:"cache_write_tokens,omitempty"`
	ReasoningTokens  int                 `json:"reasoning_tokens,omitempty"`
	StartedAt        string              `json:"started_at,omitempty"`
	EndedAt          string              `json:"ended_at,omitempty"`
	DurationMS       int64               `json:"duration_ms"`
	ToolCalls        int                 `json:"tool_calls"`
	ToolResults      map[string]int      `json:"tool_results"`
	ToolTime         map[string]ToolTime `json:"tool_time"`
	Elided           int                 `json:"elided"`
	Compactions      int                 `json:"compactions"`
	Approvals        Approvals           `json:"approvals"`
	ProtectDenied    int                 `json:"protect_denied"`
	Guards           *Guards             `json:"guards,omitempty"`
	Checks           []Check             `json:"checks"`
	ScenarioHash     string              `json:"scenario_hash,omitempty"`
	ProfileHash      string              `json:"profile_hash,omitempty"`
	JasVersion       string              `json:"jas_version,omitempty"`
	GitHead          string              `json:"git_head,omitempty"`
	GitDirty         *bool               `json:"git_dirty,omitempty"`
	Sandbox          []Sandbox           `json:"sandbox"`
	FinalMessage     string              `json:"final_message,omitempty"`
	StructuredOutput json.RawMessage     `json:"structured_output,omitempty"`
	OutputChecks     []OutputCheck       `json:"output_checks,omitempty"`
	UnreadableLines  int                 `json:"unreadable_lines"`
}

// ToolTime is the time one tool spent across its timed calls. Concurrent
// calls each count their own time, so the sum over tools can exceed the
// session's duration.
type ToolTime struct {
	Calls int   `json:"calls"`
	MS    int64 `json:"ms"`
}

// Approvals counts approval events by decision.
type Approvals struct {
	Granted     int `json:"granted"`
	Denied      int `json:"denied"`
	Unavailable int `json:"unavailable"`
}

// Guards counts guard verdicts by class. Summary holds nil when no guard
// check ran, so zeros always mean a guard was asked.
type Guards struct {
	Clean       int `json:"clean"`
	Unsure      int `json:"unsure"`
	Flagged     int `json:"flagged"`
	Unavailable int `json:"unavailable"`
}

// Check is one scenario check run.
type Check struct {
	Round    int    `json:"round"`
	Cmd      string `json:"cmd"`
	ExitCode int    `json:"exit_code"`
	TimedOut bool   `json:"timed_out"`
}

// OutputCheck is one output-schema check of the final answer.
type OutputCheck struct {
	Round  int  `json:"round"`
	Valid  bool `json:"valid"`
	Errors int  `json:"errors"`
}

// tokens are the token and turn counts one open contributes.
type tokens struct {
	Turns            int `json:"turns"`
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	CachedTokens     int `json:"cached_tokens"`
	CacheWriteTokens int `json:"cache_write_tokens"`
	ReasoningTokens  int `json:"reasoning_tokens"`
}

func (t *tokens) add(o tokens) {
	t.Turns += o.Turns
	t.PromptTokens += o.PromptTokens
	t.CompletionTokens += o.CompletionTokens
	t.CachedTokens += o.CachedTokens
	t.CacheWriteTokens += o.CacheWriteTokens
	t.ReasoningTokens += o.ReasoningTokens
}

type payload struct {
	tokens
	SessionID   string `json:"session_id"`
	ProfileHash string `json:"profile_hash"`
	JasVersion  string `json:"jas_version"`
	GitHead     string `json:"git_head"`
	GitDirty    *bool  `json:"git_dirty"`
	Scenario    *struct {
		Hash string `json:"hash"`
	} `json:"scenario"`
	Status   string          `json:"status"`
	ExitCode *int            `json:"exit_code"`
	Reason   string          `json:"reason"`
	Decision string          `json:"decision"`
	Class    string          `json:"class"`
	Final    bool            `json:"final"`
	Text     string          `json:"text"`
	Round    int             `json:"round"`
	Cmd      string          `json:"cmd"`
	TimedOut bool            `json:"timed_out"`
	CallID   string          `json:"call_id"`
	Tool     string          `json:"tool"`
	Args     json.RawMessage `json:"args"`

	Valid            *bool             `json:"valid"`
	StructuredOutput json.RawMessage   `json:"structured_output"`
	Errors           []json.RawMessage `json:"errors"`
}

// open is one session_started or session_resumed and what follows it.
// session_ended totals cover one open only (docs/event-log.md), so an open
// without one falls back to its own usage and turn_ended sums.
type open struct {
	ended *payload
	usage tokens
	turns int
}

func (o open) totals() tokens {
	if o.ended != nil {
		return o.ended.tokens
	}
	t := o.usage
	t.Turns = o.turns
	return t
}

// ErrNoEvents means the file holds no readable event: it is not a jas log.
var ErrNoEvents = errors.New("no readable event")

// Summarize reads a session log and derives its Summary. It fails on a read
// error, an event from a newer schema version, or a file with no readable
// event.
func Summarize(r io.Reader) (Summary, error) {
	s := Summary{ToolResults: map[string]int{}, ToolTime: map[string]ToolTime{}, Checks: []Check{}, Sandbox: []Sandbox{}}
	var sum tokens
	var calls callTimer
	var cur open
	var verr error
	events := 0
	unreadable, err := eachEvent(r, func(line int, h header, raw []byte) bool {
		if h.V > core.EventVersion {
			verr = &NewerVersionError{Line: line, V: h.V}
			return false
		}
		var p payload
		_ = json.Unmarshal(raw, &p) // the header already parsed; a payload field of an odd type stays zero
		events++
		if s.StartedAt == "" {
			s.StartedAt = h.TS
		}
		s.EndedAt = h.TS
		switch h.Type {
		case core.EvSessionStarted, core.EvSessionResumed:
			sum.add(cur.totals())
			cur = open{}
			calls.reset()
			s.OutputChecks, s.StructuredOutput = nil, nil
			s.Opens++
			s.Sandbox = append(s.Sandbox, sandboxOf(raw))
			if p.SessionID != "" {
				s.SessionID = p.SessionID
			}
			s.takeHashes(p)
		case core.EvContextReloaded, core.EvProfileChanged:
			s.takeHashes(p)
		case core.EvSessionEnded:
			cur.ended = &p
		case core.EvUsage:
			cur.usage.add(p.tokens)
		case core.EvTurnEnded:
			cur.turns += p.Turns
		case core.EvToolStarted:
			s.ToolCalls++
			calls.start(p.CallID, h.TS, p.Args)
		case core.EvToolResult:
			s.ToolResults[p.Status]++
			if _, ms, ok := calls.finish(p.CallID, h.TS, p.Status); ok {
				t := s.ToolTime[p.Tool]
				s.ToolTime[p.Tool] = ToolTime{Calls: t.Calls + 1, MS: t.MS + ms}
			}
		case core.EvElided:
			s.Elided++
		case core.EvCompaction:
			s.Compactions++
		case core.EvApproval:
			s.Approvals.count(p.Decision)
		case core.EvGuardChecked:
			if s.Guards == nil {
				s.Guards = &Guards{}
			}
			s.Guards.count(core.VerdictClass(p.Class))
		case core.EvProtectDenied:
			s.ProtectDenied++
		case core.EvCheckRan:
			s.Checks = append(s.Checks, Check{Round: p.Round, Cmd: p.Cmd, ExitCode: derefInt(p.ExitCode), TimedOut: p.TimedOut})
		case core.EvOutputChecked:
			valid := p.Valid != nil && *p.Valid
			s.OutputChecks = append(s.OutputChecks, OutputCheck{Round: p.Round, Valid: valid, Errors: len(p.Errors)})
			// only the last check counts: an answer a later round rejected is not the outcome
			s.StructuredOutput = nil
			if valid {
				// a valid null answer unmarshals to empty bytes, and logs written
				// before #463 omitted it altogether; omitempty would drop it
				s.StructuredOutput = p.StructuredOutput
				if len(s.StructuredOutput) == 0 {
					s.StructuredOutput = json.RawMessage("null")
				}
			}
		case core.EvAssistantMessage:
			if p.Final {
				s.FinalMessage = p.Text
			}
		}
		return true
	})
	if err != nil {
		return Summary{}, err
	}
	if verr != nil {
		return Summary{}, verr
	}
	if events == 0 {
		return Summary{}, ErrNoEvents
	}
	sum.add(cur.totals())
	s.Turns, s.PromptTokens, s.CompletionTokens = sum.Turns, sum.PromptTokens, sum.CompletionTokens
	s.CachedTokens, s.CacheWriteTokens, s.ReasoningTokens = sum.CachedTokens, sum.CacheWriteTokens, sum.ReasoningTokens
	if cur.ended != nil {
		s.Ended, s.Status, s.ExitCode, s.Reason = true, cur.ended.Status, cur.ended.ExitCode, cur.ended.Reason
	}
	s.UnreadableLines = len(unreadable)
	s.DurationMS = durationMS(s.StartedAt, s.EndedAt)
	return s, nil
}

func (s *Summary) takeHashes(p payload) {
	if p.ProfileHash != "" {
		s.ProfileHash = p.ProfileHash
	}
	if p.Scenario != nil && p.Scenario.Hash != "" {
		s.ScenarioHash = p.Scenario.Hash
	}
	if p.JasVersion != "" {
		s.JasVersion = p.JasVersion
	}
	// Head and dirty come from one git call pair, so they move together.
	if p.GitHead != "" {
		s.GitHead, s.GitDirty = p.GitHead, p.GitDirty
	}
}

func (a *Approvals) count(decision string) {
	switch decision {
	case "granted":
		a.Granted++
	case "denied":
		a.Denied++
	case "unavailable":
		a.Unavailable++
	}
}

func (g *Guards) count(class core.VerdictClass) {
	switch class {
	case core.VerdictClean:
		g.Clean++
	case core.VerdictUnsure:
		g.Unsure++
	case core.VerdictFlagged:
		g.Flagged++
	default:
		// a missing or unknown class must not pass a gate on unavailable
		g.Unavailable++
	}
}

func derefInt(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

func durationMS(from, to string) int64 {
	a, ok1 := parseTS(from)
	b, ok2 := parseTS(to)
	if !ok1 || !ok2 {
		return 0
	}
	return b.Sub(a).Milliseconds()
}

func parseTS(ts string) (time.Time, bool) {
	t, err := time.Parse(time.RFC3339Nano, ts)
	return t, err == nil
}

// FormatMS renders a duration for people: tenths of a second under a
// minute, whole seconds above.
func FormatMS(ms int64) string {
	if ms < 60_000 {
		return fmt.Sprintf("%.1fs", float64(ms)/1000)
	}
	return (time.Duration(ms) * time.Millisecond).Round(time.Second).String()
}

// ToolTimeText lists tools by time spent, longest first:
// "shell 9m12s (14), read 0.4s (30)". Empty when no call was timed.
func ToolTimeText(tt map[string]ToolTime) string {
	names := make([]string, 0, len(tt))
	for n := range tt {
		names = append(names, n)
	}
	sort.Slice(names, func(i, j int) bool {
		a, b := tt[names[i]], tt[names[j]]
		if a.MS != b.MS {
			return a.MS > b.MS
		}
		return names[i] < names[j]
	})
	parts := make([]string, len(names))
	for i, n := range names {
		parts[i] = fmt.Sprintf("%s %s (%d)", n, FormatMS(tt[n].MS), tt[n].Calls)
	}
	return strings.Join(parts, ", ")
}

// untimed statuses are results whose start, if any, does not bound the
// call: resume writes interrupted and not_run results for starts from an
// earlier open, and the offline gap would swamp the real time.
var untimed = map[string]bool{"interrupted": true, "not_run": true, "denied": true, "cancelled": true}

type callStart struct {
	at   time.Time
	ok   bool
	args json.RawMessage
}

// callTimer pairs each tool_result with the latest unmatched tool_started of
// the same call_id. Ids can repeat across turns, and a crafted log can repeat
// them freely, so pending starts are kept per id and dropped at every open.
type callTimer struct {
	pending map[string][]callStart
}

func (c *callTimer) reset() { c.pending = nil }

func (c *callTimer) start(id, ts string, args json.RawMessage) {
	if c.pending == nil {
		c.pending = map[string][]callStart{}
	}
	at, ok := parseTS(ts)
	c.pending[id] = append(c.pending[id], callStart{at: at, ok: ok, args: args})
}

// finish pops the result's start, if any, and reports the call's duration
// when it can be trusted.
func (c *callTimer) finish(id, ts, status string) (start *callStart, ms int64, timed bool) {
	starts := c.pending[id]
	if len(starts) == 0 {
		return nil, 0, false
	}
	st := starts[len(starts)-1]
	c.pending[id] = starts[:len(starts)-1]
	end, ok := parseTS(ts)
	if !st.ok || !ok || untimed[status] {
		return &st, 0, false
	}
	d := end.Sub(st.at).Milliseconds()
	return &st, d, d >= 0
}
