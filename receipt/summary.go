package receipt

import (
	"encoding/json"
	"errors"
	"io"
	"time"

	"github.com/jasonli0226/jas-agent/core"
)

// Summary is the outcome of one session log, derived from it, never a
// replacement for it. Counts and tokens cover every open; the outcome fields
// (with the output checks and structured output) come from the last open only.
type Summary struct {
	SessionID        string          `json:"session_id,omitempty"`
	Path             string          `json:"path,omitempty"`
	Opens            int             `json:"opens"`
	Ended            bool            `json:"ended"`
	Status           string          `json:"status,omitempty"`
	ExitCode         *int            `json:"exit_code,omitempty"`
	Reason           string          `json:"reason,omitempty"`
	Turns            int             `json:"turns"`
	PromptTokens     int             `json:"prompt_tokens"`
	CompletionTokens int             `json:"completion_tokens"`
	CachedTokens     int             `json:"cached_tokens"`
	CacheWriteTokens int             `json:"cache_write_tokens,omitempty"`
	ReasoningTokens  int             `json:"reasoning_tokens,omitempty"`
	StartedAt        string          `json:"started_at,omitempty"`
	EndedAt          string          `json:"ended_at,omitempty"`
	DurationMS       int64           `json:"duration_ms"`
	ToolCalls        int             `json:"tool_calls"`
	ToolResults      map[string]int  `json:"tool_results"`
	Approvals        Approvals       `json:"approvals"`
	ProtectDenied    int             `json:"protect_denied"`
	Checks           []Check         `json:"checks"`
	ScenarioHash     string          `json:"scenario_hash,omitempty"`
	ProfileHash      string          `json:"profile_hash,omitempty"`
	JasVersion       string          `json:"jas_version,omitempty"`
	GitHead          string          `json:"git_head,omitempty"`
	GitDirty         *bool           `json:"git_dirty,omitempty"`
	FinalMessage     string          `json:"final_message,omitempty"`
	StructuredOutput json.RawMessage `json:"structured_output,omitempty"`
	OutputChecks     []OutputCheck   `json:"output_checks,omitempty"`
	UnreadableLines  int             `json:"unreadable_lines"`
}

// Approvals counts approval events by decision.
type Approvals struct {
	Granted     int `json:"granted"`
	Denied      int `json:"denied"`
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
	Status   string `json:"status"`
	ExitCode *int   `json:"exit_code"`
	Reason   string `json:"reason"`
	Decision string `json:"decision"`
	Final    bool   `json:"final"`
	Text     string `json:"text"`
	Round    int    `json:"round"`
	Cmd      string `json:"cmd"`
	TimedOut bool   `json:"timed_out"`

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
	s := Summary{ToolResults: map[string]int{}, Checks: []Check{}}
	var sum tokens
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
			s.OutputChecks, s.StructuredOutput = nil, nil
			s.Opens++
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
		case core.EvToolResult:
			s.ToolResults[p.Status]++
		case core.EvApproval:
			s.Approvals.count(p.Decision)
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

func derefInt(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

func durationMS(from, to string) int64 {
	a, err1 := time.Parse(time.RFC3339Nano, from)
	b, err2 := time.Parse(time.RFC3339Nano, to)
	if err1 != nil || err2 != nil {
		return 0
	}
	return b.Sub(a).Milliseconds()
}
