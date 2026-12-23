package core

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

// Event type names (design §3 "Event types (v1 contract)").
const (
	EvSessionStarted   = "session_started"
	EvAssistantMessage = "assistant_message"
	EvUsage            = "usage"
	EvToolStarted      = "tool_started"
	EvApproval         = "approval"
	EvGuardChecked     = "guard_checked"
	EvToolResult       = "tool_result"
	EvElided           = "elided"
	EvSessionEnded     = "session_ended"
	EvUserMessage      = "user_message"
	EvTurnStarted      = "turn_started"
	EvTurnEnded        = "turn_ended"
	EvSessionResumed   = "session_resumed"
	EvBudgetStop       = "budget_stop"
	EvCheckRan         = "check_ran"
	EvOutputChecked    = "output_checked" // jas run --output-schema validated the final reply
	EvModelChanged     = "model_changed"
	EvCompaction       = "compaction"
	EvSessionTitled    = "session_titled"
	EvContextReloaded  = "context_reloaded"
	EvInjected         = "injected"         // text added to the tool-results message by SessionConfig.Inject
	EvLoopNote         = "loop_note"        // the loop stop's note added to the tool-results message (SessionConfig.LoopStop)
	EvShellRan         = "shell_ran"        // the owner's ! or !! command finished (ShellRun)
	EvProfileChanged   = "profile_changed"  // /profile switched the session's profile
	EvTaskStarted      = "task_started"     // a background task began (TaskStarted)
	EvTaskFinished     = "task_finished"    // a background task ended (TaskFinished)
	EvTaskDelivered    = "task_delivered"   // a finished task's result reached the agent (TaskDelivered)
	EvDreamProposed    = "dream_proposed"   // jas dream wrote a proposal
	EvDreamApplied     = "dream_applied"    // jas dream apply changed memory
	EvDreamDiscarded   = "dream_discarded"  // jas dream discard dropped a proposal
	EvDreamUndone      = "dream_undone"     // jas dream undo restored memory
	EvBootstrapResult  = "bootstrap_result" // jas bootstrap finished
	EvWrapUp           = "wrap_up"          // a capped run's last request asks for the final answer
	EvProtectDenied    = "protect_denied"   // a write or edit hit a scenario-protected path
	EvEditCheckRan     = "edit_check_ran"   // a scenario edit_check ran after a write or edit
)

const (
	eventVersion = 1
	// EventVersion is the newest event schema version this binary reads.
	EventVersion = eventVersion
	logFileMode  = 0o600
	logDirMode   = 0o700
)

// ErrLogClosed is returned by appends after Close.
var ErrLogClosed = errors.New("event log closed")

// ErrSessionLocked is returned when another process already holds the log.
var ErrSessionLocked = errors.New("session is open in another jas process")

// Event is one line of the JSONL log. Data's fields are flattened next to the
// header fields when marshaled.
type Event struct {
	V        int
	ID       string
	ParentID *string
	Seq      int64
	TS       time.Time
	Type     string
	Data     any
}

// MarshalJSON emits the header followed by the payload's fields. Header
// fields win over payload fields of the same name.
func (e Event) MarshalJSON() ([]byte, error) {
	payload := map[string]json.RawMessage{}
	if e.Data != nil {
		raw, err := json.Marshal(e.Data)
		if err != nil {
			return nil, err
		}
		if string(raw) != "null" {
			if err := json.Unmarshal(raw, &payload); err != nil {
				return nil, fmt.Errorf("event payload must be a JSON object: %w", err)
			}
		}
	}
	header := []struct {
		key string
		val any
	}{
		{"v", e.V}, {"id", e.ID}, {"parent_id", e.ParentID},
		{"seq", e.Seq}, {"ts", e.TS.Format(time.RFC3339Nano)}, {"type", e.Type},
	}
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, h := range header {
		if i > 0 {
			buf.WriteByte(',')
		}
		v, err := json.Marshal(h.val)
		if err != nil {
			return nil, err
		}
		k, _ := json.Marshal(h.key)
		buf.Write(k)
		buf.WriteByte(':')
		buf.Write(v)
		delete(payload, h.key)
	}
	// Deterministic payload order via a sorted map encoding.
	if len(payload) > 0 {
		rest, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		buf.WriteByte(',')
		buf.Write(rest[1:]) // drop the leading '{'
		return buf.Bytes(), nil
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

// EventLog is the single-writer session log. Safe for concurrent use.
type EventLog interface {
	// Append writes an event and returns once it is written (not fsynced).
	Append(typ string, data any) error
	// AppendID is Append that also returns the written event's id.
	AppendID(typ string, data any) (id string, err error)
	// AppendSync writes an event and fsyncs before returning.
	AppendSync(typ string, data any) error
	// Sync waits for every earlier append, then fsyncs.
	Sync() error
	Close() error
}

type logReq struct {
	typ  string
	data any
	sync bool
	noop bool // Sync: write nothing, just fsync
	done chan logRes
}

// logRes is the outcome of one logReq: the id written ("" for a noop sync).
type logRes struct {
	id  string
	err error
}

type fileLog struct {
	f      *os.File
	w      io.Writer // where event lines go; f outside tests
	tee    io.Writer
	syncFn func(*os.File) error

	mu     sync.RWMutex // guards closed and sends on ch
	closed bool
	ch     chan logReq
	wg     sync.WaitGroup
	seq    int64
	lastID string // id of the last event written; the next event's parent
	torn   bool   // the file may end mid-line (failed write or crash); start the next event on a new line
}

// OpenEventLog opens (creating if needed) the JSONL log at path. tee, if
// non-nil, receives the same bytes as the file. redact, if non-nil, runs over
// every string value in each payload.
func OpenEventLog(path string, tee io.Writer, redact func(string) string) (EventLog, error) {
	return openEventLog(path, tee, redact, func(f *os.File) error { return f.Sync() })
}

// chmodUnsupported reports a chmod the filesystem cannot do (some CIFS, NFS
// or FAT mounts): the mount options set the log's mode there, and failing
// would make the log unopenable. A refused chmod still fails.
func chmodUnsupported(err error) bool {
	return errors.Is(err, errors.ErrUnsupported) || errors.Is(err, syscall.EINVAL)
}

func openEventLog(path string, tee io.Writer, redact func(string) string, syncFn func(*os.File) error) (EventLog, error) {
	if err := os.MkdirAll(filepath.Dir(path), logDirMode); err != nil {
		return nil, fmt.Errorf("create event log dir: %w", err)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_RDWR, logFileMode)
	if err != nil {
		return nil, fmt.Errorf("open event log: %w", err)
	}
	// OpenFile applies the mode only on create; a resumed log made looser
	// out of band is tightened too.
	if err := f.Chmod(logFileMode); err != nil && !chmodUnsupported(err) {
		f.Close()
		return nil, fmt.Errorf("event log mode: %w", err)
	}
	if err := lockFile(f); err != nil {
		f.Close()
		if errors.Is(err, ErrLocked) {
			return nil, ErrSessionLocked
		}
		return nil, fmt.Errorf("lock event log: %w", err)
	}
	seq, lastID, torn, err := resumeState(path, f)
	if err != nil {
		f.Close()
		return nil, err
	}
	l := &fileLog{seq: seq, lastID: lastID, torn: torn, f: f, w: f, tee: tee, syncFn: syncFn, ch: make(chan logReq)}
	l.wg.Add(1)
	go l.run()
	if redact == nil {
		return l, nil
	}
	return &redactingLog{fileLog: l, redact: redact}, nil
}

// resumeState scans an existing log for the last complete event line and
// returns its seq and id. A trailing partial line (crash mid-write) is ignored
// and reported as torn, so the first append starts on a new line; until then
// the file is left as it was.
func resumeState(path string, f *os.File) (int64, string, bool, error) {
	info, err := f.Stat()
	if err != nil {
		return 0, "", false, fmt.Errorf("read event log: %w", err)
	}
	size := info.Size()
	if size == 0 {
		return 0, "", false, nil
	}
	// Only the last complete event matters: read back from the end in
	// growing chunks until one is found (or the whole file was read).
	var seq int64
	var id string
	for chunk := int64(resumeTailChunk); ; chunk *= 2 {
		start := max(size-chunk, 0)
		data := make([]byte, size-start)
		if _, err := f.ReadAt(data, start); err != nil && !errors.Is(err, io.EOF) {
			return 0, "", false, fmt.Errorf("read event log %s: %w", path, err)
		}
		lines := bytes.Split(data, []byte{'\n'})
		if start > 0 {
			lines = lines[1:] // the first line may begin before the chunk
		}
		if seq, id = lastEvent(lines); id != "" || start == 0 {
			break
		}
	}
	if id == "" { // restarting at seq 1 would reuse ids and break the parent chain
		return 0, "", false, fmt.Errorf("event log %s has no complete event; refusing to append to it", path)
	}
	last := make([]byte, 1)
	if _, err := f.ReadAt(last, size-1); err != nil {
		return 0, "", false, fmt.Errorf("read event log %s: %w", path, err)
	}
	return seq, id, last[0] != '\n', nil
}

// resumeTailChunk is the first read size when resuming a log; it doubles
// until a complete event fits.
const resumeTailChunk = 64 << 10

// lastEvent returns the seq and id of the last line that is a complete event.
func lastEvent(lines [][]byte) (int64, string) {
	for i := len(lines) - 1; i >= 0; i-- {
		var h struct {
			ID  string `json:"id"`
			Seq int64  `json:"seq"`
		}
		if json.Unmarshal(lines[i], &h) == nil && h.ID != "" && h.Seq > 0 {
			return h.Seq, h.ID
		}
	}
	return 0, ""
}

func (l *fileLog) run() {
	defer l.wg.Done()
	for r := range l.ch {
		id, err := l.handle(r)
		r.done <- logRes{id, err}
	}
}

func (l *fileLog) handle(r logReq) (string, error) {
	var id string
	if !r.noop {
		l.seq++
		ev := Event{V: eventVersion, ID: fmt.Sprintf("e%06d", l.seq), Seq: l.seq,
			TS: time.Now().UTC(), Type: r.typ, Data: r.data}
		if l.lastID != "" {
			parent := l.lastID
			ev.ParentID = &parent
		}
		line, err := json.Marshal(ev)
		if err != nil {
			l.seq--
			return "", fmt.Errorf("encode event: %w", err)
		}
		line = append(line, '\n')
		out := line
		if l.torn {
			out = append([]byte{'\n'}, line...)
		}
		if _, err := l.w.Write(out); err != nil {
			l.torn = true
			return "", fmt.Errorf("write event log: %w", err)
		}
		l.torn = false
		l.lastID = ev.ID
		id = ev.ID
		if l.tee != nil {
			if _, err := l.tee.Write(line); err != nil {
				return id, fmt.Errorf("write event tee: %w", err)
			}
		}
	}
	if r.sync {
		if err := l.syncFn(l.f); err != nil {
			return id, fmt.Errorf("fsync event log: %w", err)
		}
	}
	return id, nil
}

func (l *fileLog) submit(r logReq) (string, error) {
	r.done = make(chan logRes, 1)
	l.mu.RLock()
	if l.closed {
		l.mu.RUnlock()
		return "", ErrLogClosed
	}
	l.ch <- r
	l.mu.RUnlock()
	res := <-r.done
	return res.id, res.err
}

func (l *fileLog) Append(typ string, data any) error {
	_, err := l.submit(logReq{typ: typ, data: data})
	return err
}

func (l *fileLog) AppendID(typ string, data any) (string, error) {
	return l.submit(logReq{typ: typ, data: data})
}

func (l *fileLog) AppendSync(typ string, data any) error {
	_, err := l.submit(logReq{typ: typ, data: data, sync: true})
	return err
}

func (l *fileLog) Sync() error {
	_, err := l.submit(logReq{noop: true, sync: true})
	return err
}

func (l *fileLog) Close() error {
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return nil
	}
	l.closed = true
	close(l.ch)
	l.mu.Unlock()
	l.wg.Wait()
	serr := l.syncFn(l.f)
	cerr := l.f.Close()
	return errors.Join(serr, cerr)
}

// redactingLog applies redact to every string in each payload before append.
type redactingLog struct {
	*fileLog
	redact func(string) string
}

func (r *redactingLog) Append(typ string, data any) error {
	d, err := redactPayload(data, r.redact)
	if err != nil {
		return err
	}
	return r.fileLog.Append(typ, d)
}

func (r *redactingLog) AppendID(typ string, data any) (string, error) {
	d, err := redactPayload(data, r.redact)
	if err != nil {
		return "", err
	}
	return r.fileLog.AppendID(typ, d)
}

func (r *redactingLog) AppendSync(typ string, data any) error {
	d, err := redactPayload(data, r.redact)
	if err != nil {
		return err
	}
	return r.fileLog.AppendSync(typ, d)
}

func redactPayload(data any, redact func(string) string) (any, error) {
	if data == nil {
		return nil, nil
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return nil, fmt.Errorf("encode event payload: %w", err)
	}
	var v any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber() // keep large integers exact
	if err := dec.Decode(&v); err != nil {
		return nil, fmt.Errorf("decode event payload: %w", err)
	}
	return walkRedact(v, redact), nil
}

// RedactValue applies redact to every string in a decoded JSON value, as the
// event log does for payloads. It rewrites v in place.
func RedactValue(v any, redact func(string) string) any { return walkRedact(v, redact) }

func walkRedact(v any, redact func(string) string) any {
	switch x := v.(type) {
	case string:
		return redact(x)
	case []any:
		for i := range x {
			x[i] = walkRedact(x[i], redact)
		}
	case map[string]any:
		for k, e := range x {
			x[k] = walkRedact(e, redact)
		}
	}
	return v
}

// NewSessionID returns "<UTC timestamp>-<6 hex>", e.g. 20061029T150405-a1b2c3.
func NewSessionID(now time.Time) string {
	var b [3]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(fmt.Sprintf("crypto/rand failed: %v", err))
	}
	return now.UTC().Format("20060102T150405") + "-" + hex.EncodeToString(b[:])
}
