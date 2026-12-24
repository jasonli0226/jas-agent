package core

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
	"github.com/jasonli0226/jas-agent/providers"
)

type fakeGuard struct {
	v     Verdict
	err   error
	got   UntrustedResult
	calls int

	av          Verdict
	aerr        error
	gotAction   UntrustedAction
	actionCalls int
}

func (g *fakeGuard) CheckAction(_ context.Context, a UntrustedAction) (Verdict, error) {
	g.actionCalls++
	g.gotAction = a
	return g.av, g.aerr
}

func (g *fakeGuard) Check(_ context.Context, r UntrustedResult) (Verdict, error) {
	g.calls++
	g.got = r
	return g.v, g.err
}

func verdictOf(c VerdictClass) *Verdict { return &Verdict{Class: c} }

func guardEvents(l *fakeLog) []logRec {
	var out []logRec
	for _, r := range l.snapshot() {
		if r.Typ == EvGuardChecked {
			out = append(out, r)
		}
	}
	return out
}

func TestGuard_NoReviewerRule(t *testing.T) {
	denyEv := map[string]string{"decision": "denied", "source": "guard", "reason": "no_reviewer"}
	unavail := func() Gate { return &reviewGate{fn: decide(Unavailable)} }
	tests := []struct {
		name     string
		gate     func() Gate
		verdict  *Verdict
		deny     bool
		approval map[string]string // nil: no approval event
	}{
		{"unavail/no guard", unavail, nil, false, map[string]string{"decision": "unavailable"}},
		{"unavail/clean", unavail, verdictOf(VerdictClean), false, nil},
		{"unavail/unsure", unavail, verdictOf(VerdictUnsure), true, denyEv},
		{"unavail/flagged", unavail, verdictOf(VerdictFlagged), true, denyEv},
		{"unavail/unavailable", unavail, verdictOf(VerdictUnavailable), true, denyEv},
		{"no reviewer/flagged", func() Gate { return AllowAll{} }, verdictOf(VerdictFlagged), true, denyEv},
		{"no reviewer/clean", func() Gate { return AllowAll{} }, verdictOf(VerdictClean), false, nil},
		{"auto/flagged", func() Gate { return &reviewGate{fn: decide(AutoGranted)} }, verdictOf(VerdictFlagged), false, nil},
		{"granted/flagged", func() Gate { return &reviewGate{fn: decide(Granted)} }, verdictOf(VerdictFlagged), false,
			map[string]string{"decision": "granted", "source": "human", "reason": "human_granted"}},
		{"denied/clean", func() Gate { return &reviewGate{fn: decide(Denied)} }, verdictOf(VerdictClean), true,
			map[string]string{"decision": "denied", "source": "human", "reason": "human_denied"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			log := &fakeLog{}
			e := untrustedExec(log, tc.gate(), newFetch())
			if tc.verdict != nil {
				e.Guard = &fakeGuard{v: *tc.verdict}
			}
			res, err := e.Run(context.Background(), []providers.ContentBlock{fetchCall()})
			assert.NoErr(t, err)
			if tc.deny {
				assert.Eq(t, statuses(log)[0], statusDenied)
				assert.Eq(t, strings.HasPrefix(res[0].Text, "denied:"), true)
				if tc.approval["source"] == "guard" {
					want := "denied: the guard rated this web page " + string(tc.verdict.Class) + " and no one could review it"
					assert.Eq(t, res[0].Text, want)
				} else {
					assert.Eq(t, res[0].Text, "denied: the user did not approve this web page")
				}
			} else {
				assert.Eq(t, strings.HasPrefix(res[0].Text, untrustedLabel), true)
			}
			ev := approvalEvents(log)
			if tc.approval == nil {
				assert.Eq(t, len(ev), 0)
				return
			}
			assert.Eq(t, len(ev), 1)
			assert.Eq(t, ev[0].Data["stage"].(string), "result")
			for _, k := range []string{"decision", "source", "reason"} {
				got, has := ev[0].Data[k].(string)
				want, wantHas := tc.approval[k]
				assert.Eq(t, has, wantHas)
				assert.Eq(t, got, want)
			}
		})
	}
}

func TestGuard_CheckedEvent(t *testing.T) {
	log := &fakeLog{}
	e := untrustedExec(log, &reviewGate{fn: decide(Unavailable)}, newFetch())
	e.Guard = &fakeGuard{v: Verdict{
		Class: VerdictFlagged, Scores: map[string]float64{"addresses_agent": 0.98},
		Model: "typesafe/jev-1.13-20260917", Source: SourceGuard,
		Usage: GuardUsage{InputTokens: 405, Cost: 0.000017},
	}}
	_, err := e.Run(context.Background(), []providers.ContentBlock{fetchCall()})
	assert.NoErr(t, err)
	ev := guardEvents(log)
	assert.Eq(t, len(ev), 1)
	d := ev[0].Data
	assert.Eq(t, d["call_id"].(string), "1")
	assert.Eq(t, d["tool"].(string), "web_fetch")
	assert.Eq(t, d["stage"].(string), "result")
	assert.Eq(t, d["class"].(string), "flagged")
	assert.Eq(t, d["reason"].(string), "guard_flagged")
	assert.Eq(t, d["scores"].(map[string]any)["addresses_agent"].(float64), 0.98)
	assert.Eq(t, d["guard_model"].(string), "typesafe/jev-1.13-20260917")
	assert.Eq(t, d["source"].(string), "guard")
	assert.Eq(t, d["usage"].(map[string]any)["input_tokens"].(float64), 405.0)
	_, has := d["truncated"]
	assert.Eq(t, has, false)
	_, has = d["error"]
	assert.Eq(t, has, false)
	idx := func(typ string) int {
		for i, r := range log.snapshot() {
			if r.Typ == typ {
				return i
			}
		}
		return -1
	}
	assert.Eq(t, idx(EvGuardChecked) < idx(EvApproval), true)

	log = &fakeLog{}
	e = untrustedExec(log, AllowAll{}, newFetch())
	e.Guard = &fakeGuard{v: Verdict{Class: VerdictUnavailable, Err: "timeout", Truncated: true}}
	_, err = e.Run(context.Background(), []providers.ContentBlock{fetchCall()})
	assert.NoErr(t, err)
	d = guardEvents(log)[0].Data
	assert.Eq(t, d["error"].(string), "timeout")
	assert.Eq(t, d["truncated"].(bool), true)
	assert.Eq(t, d["reason"].(string), "guard_unavailable")
}

func TestGuard_ReviewerSeesVerdict(t *testing.T) {
	g := &reviewGate{fn: decide(AutoGranted)}
	e := untrustedExec(&fakeLog{}, g, newFetch())
	e.Guard = &fakeGuard{v: Verdict{Class: VerdictUnsure}}
	_, err := e.Run(context.Background(), []providers.ContentBlock{fetchCall()})
	assert.NoErr(t, err)
	assert.Eq(t, g.gotRes.Verdict != nil, true)
	assert.Eq(t, g.gotRes.Verdict.Class, VerdictUnsure)
}

func TestGuard_SeesRedactedText(t *testing.T) {
	fg := &fakeGuard{v: Verdict{Class: VerdictClean}}
	e := untrustedExec(&fakeLog{}, AllowAll{}, newFetch())
	e.Guard = fg
	_, err := e.Run(context.Background(), []providers.ContentBlock{fetchCall()})
	assert.NoErr(t, err)
	assert.Eq(t, fg.calls, 1)
	assert.NotContains(t, fg.got.Text, "sk-ant-")
}

type blockingGuard struct{ entered chan struct{} }

func (g blockingGuard) CheckAction(ctx context.Context, _ UntrustedAction) (Verdict, error) {
	return Verdict{}, ctx.Err()
}

func (g blockingGuard) Check(ctx context.Context, _ UntrustedResult) (Verdict, error) {
	close(g.entered)
	<-ctx.Done()
	return Verdict{}, ctx.Err()
}

func TestGuard_CancelledMidCheck(t *testing.T) {
	log := &fakeLog{}
	ctx, cancel := context.WithCancel(context.Background())
	e := untrustedExec(log, AllowAll{}, newFetch())
	entered := make(chan struct{})
	e.Guard = blockingGuard{entered: entered}
	go func() { <-entered; cancel() }()
	_, _ = e.Run(ctx, []providers.ContentBlock{fetchCall()})
	select {
	case <-entered:
	default:
		t.Fatal("guard was never entered")
	}
	assert.Eq(t, statuses(log)[0], statusCancelled)
	assert.Eq(t, len(guardEvents(log)), 0)
}

func TestGuard_NotCalledForErrorResult(t *testing.T) {
	fg := &fakeGuard{v: Verdict{Class: VerdictFlagged}}
	tool := newFetch()
	tool.isErr = true
	e := untrustedExec(&fakeLog{}, AllowAll{}, tool)
	e.Guard = fg
	_, err := e.Run(context.Background(), []providers.ContentBlock{fetchCall()})
	assert.NoErr(t, err)
	assert.Eq(t, fg.calls, 0)
}

func TestGuard_NilScoresLogAsEmptyObject(t *testing.T) {
	d := Verdict{Class: VerdictUnavailable}.eventData("c", "t", "result")
	b, err := json.Marshal(d["scores"])
	assert.NoErr(t, err)
	assert.Eq(t, string(b), "{}")
}
