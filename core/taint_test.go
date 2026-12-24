package core_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/internal/assert"
	"github.com/jasonli0226/jas-agent/providers"
	"github.com/jasonli0226/jas-agent/providers/fake"
)

type taintFetch struct{}

func (taintFetch) Name() string            { return "web_fetch" }
func (taintFetch) Description() string     { return "fetch" }
func (taintFetch) Schema() json.RawMessage { return json.RawMessage(`{"type":"object"}`) }
func (taintFetch) Kind() core.Kind         { return core.ReadOnly }
func (taintFetch) UntrustedSource() string { return "web page" }
func (taintFetch) Call(context.Context, core.ExecPolicy, json.RawMessage) (core.Result, error) {
	return core.Result{Output: "page text", Origin: "https://b.example/x"}, nil
}

type taintGate struct {
	core.AllowAll
	d core.Decision
}

func (g taintGate) Review(context.Context, core.Tool, json.RawMessage, core.UntrustedResult) (core.Decision, error) {
	return g.d, nil
}

func fetchBlock() []providers.ContentBlock {
	return []providers.ContentBlock{{Type: providers.BlockToolUse, ToolUseID: "1", Name: "web_fetch",
		Input: json.RawMessage(`{"url":"https://a.example/x"}`)}}
}

func taintExec(d core.Decision) *core.Executor {
	return &core.Executor{
		Reg: core.NewRegistry(taintFetch{}), Gate: taintGate{d: d}, Log: nopLog{},
	}
}

func TestTaint_PassedUntrustedResultTaints(t *testing.T) {
	e := taintExec(core.AutoGranted)
	_, err := e.Run(context.Background(), fetchBlock())
	assert.NoErr(t, err)
	assert.Eq(t, e.Tainted(), true)
	_, heads, _ := e.TaintSnapshot()
	assert.Eq(t, len(heads), 1)
	assert.Eq(t, heads[0].Host, "b.example")
	assert.Eq(t, heads[0].Source, "web page")
	assert.Eq(t, heads[0].Text, "page text")
}

func TestTaint_DeniedResultDoesNotTaint(t *testing.T) {
	e := taintExec(core.Denied)
	_, err := e.Run(context.Background(), fetchBlock())
	assert.NoErr(t, err)
	assert.Eq(t, e.Tainted(), false)
}

func TestTaint_SnapshotIsTakenAtEntry(t *testing.T) {
	e := taintExec(core.AutoGranted)
	_, _ = e.Run(context.Background(), fetchBlock())
	_, heads, _ := e.TaintSnapshot()
	heads[0].Text = "mutated"
	_, again, _ := e.TaintSnapshot()
	assert.Eq(t, again[0].Text, "page text")
}

func TestTaint_SurvivesCompaction(t *testing.T) {
	r := newRig(t, []fake.Turn{
		{Text: "A1" + tokens(100)}, {Text: "A2" + tokens(100)}, {Text: "A3" + tokens(100)},
		{Text: summaryReply},
	})
	s := newCompactSession(t, r, &core.CompactConfig{Reserve: 0, Keep: 150, Model: "small"})
	ctx := context.Background()
	for _, u := range []string{"u1", "u2", "u3"} {
		send(t, s, ctx, u+tokens(100))
	}
	r.cfg.Exec.Taint(core.UntrustedHead{Source: "web page", Host: "b.example", Text: "x"})
	_, err := s.Compact(ctx, "")
	assert.NoErr(t, err)
	assert.Eq(t, r.cfg.Exec.Tainted(), true)
	_, heads, _ := r.cfg.Exec.TaintSnapshot()
	assert.Eq(t, len(heads), 1)
}

func taintedSession(t *testing.T, sticky bool, turns ...fake.Turn) (*core.Session, *core.Executor) {
	t.Helper()
	r := newRig(t, turns)
	sc := r.sessionConfig()
	sc.TaintSticky = sticky
	s, err := core.NewSession(sc)
	assert.NoErr(t, err)
	r.cfg.Exec.Taint(core.UntrustedHead{Source: "web page", Host: "b.example", Text: "x"})
	return s, r.cfg.Exec
}

func TestTaint_ChatPromptClears(t *testing.T) {
	s, e := taintedSession(t, false, fake.Turn{Text: "ok"})
	send(t, s, context.Background(), "fresh prompt")
	assert.Eq(t, e.Tainted(), false)
	_, heads, task := e.TaintSnapshot()
	assert.Eq(t, len(heads), 0)
	assert.Eq(t, task, "fresh prompt")
}

func TestTaint_SteerKeeps(t *testing.T) {
	s, e := taintedSession(t, false, fake.Turn{Text: "ok"}, fake.Turn{Text: "ok"})
	s.Steer("also this")
	send(t, s, context.Background(), "first prompt")
	_, _, task := e.TaintSnapshot()
	assert.Eq(t, task, "first prompt\n\nalso this")
	assert.Eq(t, e.Tainted(), false)
}

func TestTaint_StickyPromptKeeps(t *testing.T) {
	s, e := taintedSession(t, true, fake.Turn{Text: "ok"})
	send(t, s, context.Background(), "prompt")
	assert.Eq(t, e.Tainted(), true)
	_, heads, task := e.TaintSnapshot()
	assert.Eq(t, len(heads), 1)
	assert.Eq(t, task, "prompt")
}

func TestTaint_TaskIsRedacted(t *testing.T) {
	r := newRig(t, []fake.Turn{{Text: "ok"}})
	r.cfg.Exec.Redact = func(s string) string { return strings.ReplaceAll(s, "SECRET", "[redacted]") }
	s, err := core.NewSession(r.sessionConfig())
	assert.NoErr(t, err)
	send(t, s, context.Background(), "use SECRET")
	_, _, task := r.cfg.Exec.TaintSnapshot()
	assert.Eq(t, task, "use [redacted]")
}

func TestTaint_HeadsCapped(t *testing.T) {
	e := &core.Executor{}
	for i := 0; i < 10; i++ {
		e.Taint(core.UntrustedHead{Host: string(rune('a' + i)), Text: strings.Repeat("é", 5*1024)})
	}
	_, heads, _ := e.TaintSnapshot()
	assert.Eq(t, len(heads), 8)
	assert.Eq(t, heads[0].Host, "c")
	assert.Eq(t, heads[7].Host, "j")
	for _, h := range heads {
		assert.Eq(t, len(h.Text) <= 4096, true)
		assert.Eq(t, strings.ToValidUTF8(h.Text, "") == h.Text, true)
	}
}

type nopLog struct{}

func (nopLog) Append(string, any) error             { return nil }
func (nopLog) AppendID(string, any) (string, error) { return "", nil }
func (nopLog) AppendSync(string, any) error         { return nil }
func (nopLog) Sync() error                          { return nil }
func (nopLog) Close() error                         { return nil }

func userMessages(t *testing.T, r *rig) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, e := range r.events(t) {
		if e["type"] == core.EvUserMessage {
			out = append(out, e)
		}
	}
	return out
}

func TestTaint_UnvouchedPromptKeeps(t *testing.T) {
	r := newRig(t, []fake.Turn{{Text: "ok"}, {Text: "ok"}})
	s, err := core.NewSession(r.sessionConfig())
	assert.NoErr(t, err)
	e := r.cfg.Exec
	send(t, s, context.Background(), "owner task")
	e.Taint(core.UntrustedHead{Source: "web page", Host: "b.example", Text: "x"})
	_, err = s.SendPrompt(context.Background(), core.Prompt{Text: "[background task results]", Unvouched: true})
	assert.NoErr(t, err)
	assert.Eq(t, e.Tainted(), true)
	_, heads, task := e.TaintSnapshot()
	assert.Eq(t, len(heads), 1)
	assert.Eq(t, task, "owner task")
	um := userMessages(t, r)
	assert.Eq(t, len(um), 2)
	_, has := um[0]["vouched"]
	assert.Eq(t, has, false)
	assert.Eq(t, um[1]["vouched"], any(false))
}

func TestTaint_PromptTaskIsOwnerTextOnly(t *testing.T) {
	s, e := taintedSession(t, false, fake.Turn{Text: "ok"})
	_, err := s.SendPrompt(context.Background(), core.Prompt{Text: "[task #1 report]\n\nhello", Task: "hello"})
	assert.NoErr(t, err)
	assert.Eq(t, e.Tainted(), false)
	_, _, task := e.TaintSnapshot()
	assert.Eq(t, task, "hello")
	assert.Eq(t, len(s.Messages()), 2)
	assert.Eq(t, s.Messages()[0].Content[0].Text, "[task #1 report]\n\nhello")
}

func TestTaint_MidTurnSteerJoinsTask(t *testing.T) {
	r := newRig(t, []fake.Turn{
		{Calls: []fake.Call{{Name: "ls", Args: `{}`}}},
		{Text: "ok"},
	})
	s, err := core.NewSession(r.sessionConfig())
	assert.NoErr(t, err)
	s.Steer("also this")
	send(t, s, context.Background(), "first prompt")
	_, _, task := r.cfg.Exec.TaintSnapshot()
	assert.Eq(t, task, "first prompt\n\nalso this")
}
