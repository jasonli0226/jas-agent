package receipt

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"sort"

	"github.com/jasonli0226/jas-agent/core"
)

// Problem kinds. Orphan and unreadable are what the event-log contract calls
// normal after a failed write or a crash; the rest fail verify.
const (
	KindBrokenChain  = "broken_chain"
	KindOrphan       = "orphan"
	KindNewerVersion = "newer_version"
	KindSeqOrder     = "seq_order"
	KindEmpty        = "empty"
	KindUnreadable   = "unreadable"
)

// VerifyResult is the chain check of one log file. A passing check catches
// accidental corruption or a careless edit, not tampering: anyone who can
// rewrite the file can recompute the chain.
type VerifyResult struct {
	Path            string    `json:"path,omitempty"`
	SHA256          string    `json:"sha256"`
	Events          int       `json:"events"`
	FirstSeq        int64     `json:"first_seq"`
	LastSeq         int64     `json:"last_seq"`
	Ended           bool      `json:"ended"`
	OK              bool      `json:"ok"`
	Problems        []Problem `json:"problems"`
	UnreadableLines int       `json:"unreadable_lines"`
	Sandbox         []Sandbox `json:"sandbox"`
	// Sandboxed is true when every open ran under a sandbox backend. It is
	// read from the log, so it is only as trustworthy as the file: a
	// captured --json stream, which the agent cannot rewrite, not the copy
	// in the jas home of an unsandboxed run.
	Sandboxed bool `json:"sandboxed"`
}

// Problem is one finding at a 1-based line of the file.
type Problem struct {
	Line   int    `json:"line"`
	Kind   string `json:"kind"`
	Detail string `json:"detail"`
}

// Fails reports whether the problem fails verify.
func (p Problem) Fails() bool {
	return p.Kind != KindOrphan && p.Kind != KindUnreadable
}

type link struct {
	id   string
	line int
}

// Verify hashes r and checks its parent_id chain. It fails only on a read
// error; findings go in the result.
func Verify(r io.Reader) (VerifyResult, error) {
	h := sha256.New()
	res := VerifyResult{Problems: []Problem{}, Sandbox: []Sandbox{}}
	var open lastOpen
	var prev, before *link
	add := func(line int, kind, format string, a ...any) {
		res.Problems = append(res.Problems, Problem{Line: line, Kind: kind, Detail: fmt.Sprintf(format, a...)})
	}
	unreadable, err := eachEvent(io.TeeReader(r, h), func(line int, ev header, raw []byte) bool {
		if ev.V > core.EventVersion {
			add(line, KindNewerVersion, "event version %d; this jas reads version %d; update jas", ev.V, core.EventVersion)
			return false
		}
		parent := ""
		if ev.ParentID != nil {
			parent = *ev.ParentID
		}
		cur := &link{id: ev.ID, line: line}
		switch {
		case res.Events == 0:
			if ev.ParentID != nil {
				add(line, KindBrokenChain, "first event has parent_id %q", parent)
			}
			res.FirstSeq = ev.Seq
		case ev.Seq <= res.LastSeq:
			add(line, KindSeqOrder, "seq %d after seq %d", ev.Seq, res.LastSeq)
		}
		switch {
		case res.Events == 0:
			prev = cur
		case ev.ParentID != nil && parent == prev.id:
			before, prev = prev, cur
		case ev.ParentID != nil && before != nil && parent == before.id:
			// A failed write that landed whole except its newline becomes
			// readable once the next write starts a new line, yet the next
			// event names the last successful write as parent.
			add(prev.line, KindOrphan, "event %s is not a parent of any later event (failed write)", prev.id)
			prev = cur
		default:
			add(line, KindBrokenChain, "parent_id %q, want %q", parent, prev.id)
			before, prev = prev, cur
		}
		res.Events++
		res.LastSeq = ev.Seq
		open.see(ev.Type)
		if ev.Type == core.EvSessionStarted || ev.Type == core.EvSessionResumed {
			res.Sandbox = append(res.Sandbox, sandboxOf(raw))
		}
		return true
	})
	if err != nil {
		return VerifyResult{}, err
	}
	// An early stop leaves the tail unread; the hash must cover the whole file.
	if _, err := io.Copy(h, r); err != nil {
		return VerifyResult{}, err
	}
	for _, line := range unreadable {
		add(line, KindUnreadable, "line is not a readable event")
	}
	if res.Events == 0 {
		add(0, KindEmpty, "no readable event")
	}
	sort.SliceStable(res.Problems, func(i, j int) bool { return res.Problems[i].Line < res.Problems[j].Line })
	res.SHA256 = hex.EncodeToString(h.Sum(nil))
	res.Ended = open.ended
	res.UnreadableLines = len(unreadable)
	res.Sandboxed = allProtected(res.Sandbox)
	res.OK = true
	for _, p := range res.Problems {
		if p.Fails() {
			res.OK = false
		}
	}
	return res, nil
}
