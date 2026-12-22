// Package receipt reports on a finished or live session event log: an outcome
// summary and a parent_id chain check. It only reads logs.
package receipt

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"

	"github.com/jasonli0226/jas-agent/core"
)

type header struct {
	V        int     `json:"v"`
	ID       string  `json:"id"`
	ParentID *string `json:"parent_id"`
	Seq      int64   `json:"seq"`
	TS       string  `json:"ts"`
	Type     string  `json:"type"`
}

// NewerVersionError reports an event written by a newer jas, which this
// binary must not misread (event-log reader rule 4).
type NewerVersionError struct {
	Line int
	V    int
}

func (e *NewerVersionError) Error() string {
	return fmt.Sprintf("line %d has event version %d; it was written by a newer jas (this one reads version %d); update jas", e.Line, e.V, core.EventVersion)
}

// eachEvent calls fn for every readable event and returns the line numbers
// of unreadable ones. Blank lines are skipped silently. Once fn returns
// false reading stops, leaving the rest of r unread: a caller hashing
// through r must drain it afterwards.
func eachEvent(r io.Reader, fn func(line int, h header, raw []byte) bool) ([]int, error) {
	var unreadable []int
	stopped := false
	err := core.ScanEvents(stopReader{r, &stopped}, func(line int, raw []byte) {
		if stopped {
			return
		}
		if raw == nil {
			unreadable = append(unreadable, line)
			return
		}
		if len(bytes.TrimSpace(raw)) == 0 {
			return
		}
		var h header
		if json.Unmarshal(raw, &h) != nil || h.Type == "" {
			unreadable = append(unreadable, line)
			return
		}
		stopped = !fn(line, h, raw)
	})
	return unreadable, err
}

// stopReader ends the stream once *stop is set, so a caller that needs only
// the first events does not drain a large log.
type stopReader struct {
	r    io.Reader
	stop *bool
}

func (s stopReader) Read(p []byte) (int, error) {
	if *s.stop {
		return 0, io.EOF
	}
	return s.r.Read(p)
}

// lastOpen tracks whether the newest open (events after the last
// session_started or session_resumed) has a session_ended: a cleanly ended
// session that was resumed and then killed must not read as ended.
type lastOpen struct {
	ended bool
}

func (o *lastOpen) see(typ string) {
	switch typ {
	case core.EvSessionStarted, core.EvSessionResumed:
		o.ended = false
	case core.EvSessionEnded:
		o.ended = true
	}
}
