package tasks

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jasonli0226/jas-agent/core"
)

// ActivityCap is the maximum number of live activity entries kept per subagent.
const ActivityCap = 200

const maxActivityTextRunes = 120

// ActivityEntry is one redacted, sanitized live activity line from a subagent.
type ActivityEntry struct {
	At   time.Time
	Text string
}

// ActivitySnapshot is a point-in-time copy of a subagent's live activity feed.
type ActivitySnapshot struct {
	Phase     string
	InTokens  int
	OutTokens int
	Entries   []ActivityEntry
}

// ActivityFeed is a bounded, thread-safe in-memory ring buffer fed by a tee on
// a subagent's EventLog. Every stored string is redacted and sanitized before
// entering the ring.
type ActivityFeed struct {
	started time.Time
	now     func() time.Time
	redact  func(string) string

	mu        sync.Mutex
	phase     string
	prevPhase string
	waiting   bool
	inTokens  int
	outTokens int
	entries   []ActivityEntry
	inFlight  map[string]inFlightCall
	nextSeq   uint64
}

type inFlightCall struct {
	tool    string
	summary string
	seq     uint64 // matches entrySeq in entries when still in ring
}

// NewActivityFeed returns a ready ActivityFeed starting at started.
func NewActivityFeed(started time.Time, now func() time.Time, redact func(string) string) *ActivityFeed {
	if now == nil {
		now = time.Now
	}
	if redact == nil {
		redact = func(s string) string { return s }
	}
	return &ActivityFeed{
		started:  started,
		now:      now,
		redact:   redact,
		phase:    "thinking…",
		inFlight: map[string]inFlightCall{},
	}
}

// Snapshot returns a copy of f's current phase, live token totals, and recent
// entries (oldest first, at most ActivityCap).
func (f *ActivityFeed) Snapshot() ActivitySnapshot {
	if f == nil {
		return ActivitySnapshot{}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	entries := make([]ActivityEntry, len(f.entries))
	copy(entries, f.entries)
	return ActivitySnapshot{
		Phase:     f.phase,
		InTokens:  f.inTokens,
		OutTokens: f.outTokens,
		Entries:   entries,
	}
}

// SetWaiting marks the subagent as waiting on an approval prompt (or back to
// its previous phase once answered).
func (f *ActivityFeed) SetWaiting(waiting bool) {
	if f == nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case waiting && !f.waiting:
		f.waiting = true
		f.prevPhase = f.phase
		f.phase = "waiting approval"
		f.appendLocked("waiting approval")
	case !waiting && f.waiting:
		f.waiting = false
		if f.prevPhase != "" {
			f.phase = f.prevPhase
		} else {
			f.phase = "thinking…"
		}
		f.prevPhase = ""
	}
}

// WrapEventLog returns a core.EventLog that forwards every call to inner and
// mirrors child events into f without blocking or modifying inner's behavior.
func (f *ActivityFeed) WrapEventLog(inner core.EventLog) core.EventLog {
	if f == nil || inner == nil {
		return inner
	}
	return &activityTeeLog{inner: inner, feed: f}
}

type activityTeeLog struct {
	inner core.EventLog
	feed  *ActivityFeed
}

func (t *activityTeeLog) Append(typ string, data any) error {
	t.feed.observe(typ, data)
	return t.inner.Append(typ, data)
}

func (t *activityTeeLog) AppendID(typ string, data any) (string, error) {
	t.feed.observe(typ, data)
	return t.inner.AppendID(typ, data)
}

func (t *activityTeeLog) AppendSync(typ string, data any) error {
	t.feed.observe(typ, data)
	return t.inner.AppendSync(typ, data)
}

func (t *activityTeeLog) Sync() error  { return t.inner.Sync() }
func (t *activityTeeLog) Close() error { return t.inner.Close() }

func (f *ActivityFeed) observe(typ string, data any) {
	raw, err := json.Marshal(data)
	if err != nil {
		return
	}
	switch typ {
	case core.EvUsage:
		var u struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
		}
		if json.Unmarshal(raw, &u) == nil {
			f.mu.Lock()
			f.inTokens += u.PromptTokens
			f.outTokens += u.CompletionTokens
			f.mu.Unlock()
		}
	case core.EvToolStarted:
		var ev struct {
			CallID string          `json:"call_id"`
			Tool   string          `json:"tool"`
			Args   json.RawMessage `json:"args"`
		}
		if json.Unmarshal(raw, &ev) != nil || ev.Tool == "" {
			return
		}
		label := f.cleanToolSummary(ev.Tool, ev.Args)
		f.mu.Lock()
		seq := f.appendLocked(label + " (running…)")
		if ev.CallID != "" {
			f.inFlight[ev.CallID] = inFlightCall{tool: ev.Tool, summary: label, seq: seq}
		}
		if !f.waiting {
			f.phase = label
		} else {
			f.prevPhase = label
		}
		f.mu.Unlock()
	case core.EvToolResult:
		var ev struct {
			CallID string `json:"call_id"`
			Tool   string `json:"tool"`
			Status string `json:"status"`
			Output string `json:"output"`
		}
		if json.Unmarshal(raw, &ev) != nil {
			return
		}
		f.mu.Lock()
		call, ok := f.inFlight[ev.CallID]
		delete(f.inFlight, ev.CallID)
		label := call.summary
		if !ok {
			label = f.clean(ev.Tool)
		}
		outcome := f.compactOutcome(ev.Tool, ev.Status, ev.Output)
		line := label + " → " + outcome
		if !ok || !f.replaceLocked(call.seq, line) {
			f.appendLocked(line)
		}
		nextPhase := "thinking…"
		for _, c := range f.inFlight {
			nextPhase = c.summary
			break
		}
		if !f.waiting {
			f.phase = nextPhase
		} else {
			f.prevPhase = nextPhase
		}
		f.mu.Unlock()
	case core.EvAssistantMessage:
		var ev struct {
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		}
		if json.Unmarshal(raw, &ev) != nil {
			return
		}
		var text, thinking string
		for _, b := range ev.Content {
			switch b.Type {
			case "text":
				if text == "" {
					text = firstLine(b.Text)
				}
			case "thinking":
				if thinking == "" {
					thinking = firstLine(b.Text)
				}
			}
		}
		if text != "" {
			f.mu.Lock()
			f.appendLocked("note: " + f.clip(f.clean(text)))
			f.mu.Unlock()
		} else if thinking != "" {
			f.mu.Lock()
			f.appendLocked("thinking: " + f.clip(f.clean(thinking)))
			f.mu.Unlock()
		}
	case core.EvWrapUp:
		f.mu.Lock()
		if !f.waiting {
			f.phase = "wrapping up…"
		} else {
			f.prevPhase = "wrapping up…"
		}
		f.appendLocked("wrapping up…")
		f.mu.Unlock()
	case core.EvUserMessage:
		var ev struct {
			Steer   bool `json:"steer"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		}
		if json.Unmarshal(raw, &ev) != nil || !ev.Steer {
			return
		}
		for _, b := range ev.Content {
			if b.Type == "text" {
				if line := firstLine(b.Text); line != "" {
					f.mu.Lock()
					f.appendLocked("steered: " + f.clip(f.clean(line)))
					f.mu.Unlock()
					break
				}
			}
		}
	}
}

// entrySeq tracks the sequence number of each entry in f.entries so in-place
// tool updates stay accurate even after the ring buffer wraps. We store seq in
// a parallel offset: the entry at index i has sequence (f.nextSeq - len(f.entries) + i + 1).
func (f *ActivityFeed) appendLocked(text string) uint64 {
	f.nextSeq++
	e := ActivityEntry{At: f.now(), Text: text}
	if len(f.entries) >= ActivityCap {
		copy(f.entries, f.entries[1:])
		f.entries[len(f.entries)-1] = e
	} else {
		f.entries = append(f.entries, e)
	}
	return f.nextSeq
}

func (f *ActivityFeed) replaceLocked(seq uint64, text string) bool {
	if seq == 0 || len(f.entries) == 0 {
		return false
	}
	firstSeq := f.nextSeq - uint64(len(f.entries)) + 1
	if seq < firstSeq || seq > f.nextSeq {
		return false
	}
	idx := int(seq - firstSeq)
	f.entries[idx] = ActivityEntry{At: f.now(), Text: text}
	return true
}

func (f *ActivityFeed) clean(s string) string {
	return core.Sanitize(f.redact(s))
}

func (f *ActivityFeed) clip(s string) string {
	if utf8.RuneCountInString(s) <= maxActivityTextRunes {
		return s
	}
	return string([]rune(s)[:maxActivityTextRunes]) + "…"
}

func (f *ActivityFeed) cleanToolSummary(tool string, args json.RawMessage) string {
	t := f.clean(tool)
	redactedArgs := json.RawMessage(f.redact(string(args)))
	var m map[string]any
	_ = json.Unmarshal(redactedArgs, &m)
	var subj string
	switch tool {
	case "read", "write", "edit":
		subj, _ = m["path"].(string)
	case "ls":
		subj, _ = m["path"].(string)
		if subj == "" {
			subj = "."
		}
	case "grep":
		pat, _ := m["pattern"].(string)
		p, _ := m["path"].(string)
		if pat != "" {
			subj = fmt.Sprintf("%q", pat)
			if p != "" {
				subj += " " + p
			}
		}
	case "shell":
		subj, _ = m["command"].(string)
	default:
		subj = core.SummarizeCall(tool, redactedArgs)
	}
	subj = f.clip(f.clean(subj))
	if subj == "" {
		return t
	}
	return t + " " + subj
}

func (f *ActivityFeed) compactOutcome(tool, status, output string) string {
	switch status {
	case "ok":
		out := strings.TrimRight(output, "\n")
		n := 0
		if out != "" {
			n = strings.Count(out, "\n") + 1
		}
		switch tool {
		case "read":
			return plural(n, "line", "lines")
		case "ls":
			return plural(n, "entry", "entries")
		case "grep":
			return plural(n, "match", "matches")
		}
		return "ok"
	case "error":
		if first := firstLine(output); first != "" {
			return "error: " + f.clip(f.clean(first))
		}
		return "error"
	}
	return f.clean(status)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func firstLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return line
		}
	}
	return ""
}

// FormatActivity formats snap's entries as timestamped "[MM:SS] <text>" lines
// relative to started.
func FormatActivity(started time.Time, snap ActivitySnapshot) []string {
	lines := make([]string, 0, len(snap.Entries))
	for _, e := range snap.Entries {
		d := e.At.Sub(started)
		if d < 0 {
			d = 0
		}
		secs := int(d / time.Second)
		lines = append(lines, fmt.Sprintf("[%02d:%02d] %s", secs/60, secs%60, e.Text))
	}
	return lines
}
