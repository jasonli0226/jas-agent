package core_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/internal/assert"
	"github.com/jasonli0226/jas-agent/providers/fake"
)

type stopTool struct{ flag *bool }

func (stopTool) Name() string            { return "stop" }
func (stopTool) Description() string     { return "stop" }
func (stopTool) Schema() json.RawMessage { return json.RawMessage(`{"type":"object"}`) }
func (stopTool) Kind() core.Kind         { return core.ReadOnly }
func (s stopTool) Call(context.Context, core.ExecPolicy, json.RawMessage) (core.Result, error) {
	*s.flag = true
	return core.Result{Output: "stopped"}, nil
}

func doneTurns() []fake.Turn {
	return []fake.Turn{{Calls: []fake.Call{{Name: "stop", Args: `{}`}}}, {Text: "unreached"}}
}

func TestSession_DoneEndsTurnOK(t *testing.T) {
	var stopped bool
	r := newRig(t, doneTurns(), stopTool{&stopped})
	r.cfg.Exec.Done = func() bool { return stopped }
	sum, err := core.Run(context.Background(), r.cfg)
	assert.NoErr(t, err)
	assert.Eq(t, sum.Turns, 1)
	assert.Eq(t, len(r.prov.Requests), 1)
	evs := r.events(t)
	last := evs[len(evs)-1]
	assert.Eq(t, last["type"], "session_ended")
	assert.Eq(t, last["status"], "ok")
}

func TestSession_DoneNilUnchanged(t *testing.T) {
	var stopped bool
	r := newRig(t, doneTurns(), stopTool{&stopped})
	sum, err := core.Run(context.Background(), r.cfg)
	assert.NoErr(t, err)
	assert.Eq(t, len(r.prov.Requests), 2)
	assert.Eq(t, sum.Final, "unreached")
}
