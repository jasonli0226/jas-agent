package receipt

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
)

func verify(t *testing.T, log string) VerifyResult {
	t.Helper()
	v, err := Verify(strings.NewReader(log))
	assert.NoErr(t, err)
	return v
}

// ev is one raw v1 event line with an explicit chain.
func ev(id string, parent string, seq int, typ string) string {
	p := `null`
	if parent != "" {
		p = `"` + parent + `"`
	}
	return `{"v":1,"id":"` + id + `","parent_id":` + p + `,"seq":` + strconv.Itoa(seq) + `,"ts":"2026-12-21T10:00:00Z","type":"` + typ + `"}`
}

func lines(ls ...string) string { return strings.Join(ls, "\n") + "\n" }

func kinds(v VerifyResult) string {
	var out []string
	for _, p := range v.Problems {
		out = append(out, p.Kind)
	}
	return strings.Join(out, ",")
}

func TestVerify_CleanChain(t *testing.T) {
	log := (&logBuilder{}).add("session_started", nil).add("turn_started", nil).
		add("turn_ended", nil).add("session_ended", m{"status": "ok"}).String()
	v := verify(t, log)
	assert.Eq(t, v.OK, true)
	assert.Eq(t, v.Events, 4)
	assert.Eq(t, v.FirstSeq, int64(1))
	assert.Eq(t, v.LastSeq, int64(4))
	assert.Eq(t, v.Ended, true)
	sum := sha256.Sum256([]byte(log))
	assert.Eq(t, v.SHA256, hex.EncodeToString(sum[:]))
	assert.Eq(t, kinds(v), "")
}

func TestVerify_SeqGapAllowed(t *testing.T) {
	v := verify(t, lines(ev("e000001", "", 1, "session_started"), ev("e000002", "e000001", 2, "turn_started"), ev("e000004", "e000002", 4, "turn_ended")))
	assert.Eq(t, v.OK, true)
	assert.Eq(t, kinds(v), "")
}

func TestVerify_FailedWriteOrphan(t *testing.T) {
	v := verify(t, lines(ev("e000001", "", 1, "session_started"), ev("e000002", "e000001", 2, "turn_started"),
		ev("e000003", "e000002", 3, "usage"), ev("e000004", "e000002", 4, "turn_ended"), ev("e000005", "e000004", 5, "turn_started")))
	assert.Eq(t, v.OK, true)
	assert.Eq(t, kinds(v), KindOrphan)
	assert.Eq(t, v.Problems[0].Line, 3)
}

func TestVerify_EditedParent(t *testing.T) {
	v := verify(t, lines(ev("e000001", "", 1, "session_started"), ev("e000002", "e000001", 2, "turn_started"),
		ev("e000003", "e000009", 3, "turn_ended"), ev("e000004", "e000003", 4, "turn_started")))
	assert.Eq(t, v.OK, false)
	assert.Eq(t, kinds(v), KindBrokenChain)
	assert.Eq(t, v.Problems[0].Line, 3)
}

func TestVerify_FirstEventHasParent(t *testing.T) {
	v := verify(t, lines(ev("e000002", "e000001", 2, "turn_started")))
	assert.Eq(t, v.OK, false)
	assert.Eq(t, kinds(v), KindBrokenChain)
	assert.Eq(t, v.Problems[0].Line, 1)
}

func TestVerify_SeqNotIncreasing(t *testing.T) {
	v := verify(t, lines(ev("e000001", "", 1, "session_started"), ev("e000002", "e000001", 2, "turn_started"), ev("e000003", "e000002", 2, "turn_ended")))
	assert.Eq(t, v.OK, false)
	assert.Eq(t, kinds(v), KindSeqOrder)
}

func TestVerify_TornMidFileLine(t *testing.T) {
	v := verify(t, lines(ev("e000001", "", 1, "session_started"), `{"v":1,"id":"e0000`, ev("e000003", "e000001", 3, "turn_started")))
	assert.Eq(t, v.OK, true)
	assert.Eq(t, v.UnreadableLines, 1)
	assert.Eq(t, kinds(v), KindUnreadable)
	assert.Eq(t, v.Problems[0].Line, 2)
}

func TestVerify_NewerVersion(t *testing.T) {
	v := verify(t, lines(ev("e000001", "", 1, "session_started"),
		`{"v":2,"id":"e000002","parent_id":"e000001","seq":2,"ts":"2026-12-21T10:00:00Z","type":"turn_started"}`))
	assert.Eq(t, v.OK, false)
	assert.Eq(t, kinds(v), KindNewerVersion)
}

// The hash covers the whole file even when an early stop leaves events unread.
func TestVerify_NewerVersionHashesWholeFile(t *testing.T) {
	in := lines(ev("e000001", "", 1, "session_started"),
		`{"v":2,"id":"e000002","parent_id":"e000001","seq":2,"ts":"2026-12-21T10:00:00Z","type":"turn_started"}`) +
		strings.Repeat(ev("e000003", "e000002", 3, "usage")+"\n", 20000)
	v := verify(t, in)
	sum := sha256.Sum256([]byte(in))
	assert.Eq(t, v.SHA256, hex.EncodeToString(sum[:]))
}

func TestVerify_ResumedNotEnded(t *testing.T) {
	log := (&logBuilder{}).add("session_started", nil).add("session_ended", nil).
		add("session_resumed", nil).add("turn_started", nil).String()
	v := verify(t, log)
	assert.Eq(t, v.OK, true)
	assert.Eq(t, v.Ended, false)
}

func TestVerify_NotALog(t *testing.T) {
	v := verify(t, "# README\nhello\n")
	assert.Eq(t, v.OK, false)
	assert.Eq(t, v.UnreadableLines, 2)
	assert.Contains(t, kinds(v), KindEmpty)
}

func TestVerify_Sandboxed(t *testing.T) {
	bw := m{"level": "required", "backend": "bwrap"}
	v := verify(t, (&logBuilder{}).add("session_started", m{"sandbox": bw}).
		add("session_resumed", m{"sandbox": bw}).String())
	assert.Eq(t, v.Sandboxed, true)
	assert.Eq(t, len(v.Sandbox), 2)

	for name, second := range map[string]m{
		"backend none": {"sandbox": m{"level": "auto", "backend": "none"}},
		"no record":    nil,
	} {
		v := verify(t, (&logBuilder{}).add("session_started", m{"sandbox": bw}).add("session_resumed", second).String())
		assert.Eq(t, v.OK, true)
		if v.Sandboxed {
			t.Errorf("%s: sandboxed = true", name)
		}
	}
	assert.Eq(t, verify(t, lines(ev("e000001", "", 1, "turn_started"))).Sandboxed, false)
}
