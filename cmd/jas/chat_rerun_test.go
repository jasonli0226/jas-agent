package main

import (
	"context"
	"encoding/json"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/internal/assert"
	"github.com/jasonli0226/jas-agent/internal/testutil"
	"github.com/jasonli0226/jas-agent/providers/fake"
	"github.com/jasonli0226/jas-agent/tui"
)

// A chat resume must put the rerun of a cut-off command to the user at a
// level that gates nothing and under an always grant that covers it.
func TestChatResume_CutOffCommandAsksDespiteLevelAndGrant(t *testing.T) {
	const cmd = "go version"
	args := json.RawMessage(`{"command":"` + cmd + `"}`)
	for _, level := range []core.Level{core.Never, core.ShellOnly} {
		t.Run(level.String(), func(t *testing.T) {
			e := testEnv(t)
			e.cfg.BaseURL, _ = testutil.FakeOpenAI(t, []fake.Turn{
				{Text: "hi"}, // saveSession's reply
				{Calls: []fake.Call{{Name: "shell", Args: string(args)}}}, {Text: "done"}})
			b := &chatBackend{e: e}
			saved := saveSession(t, b, "m")
			log, err := core.OpenEventLog(saved.Path, nil, nil)
			assert.NoErr(t, err)
			assert.NoErr(t, log.Append(core.EvToolStarted, map[string]any{"call_id": "old", "tool": "shell", "args": args, "mutating": true}))
			assert.NoErr(t, log.Append(core.EvToolResult, map[string]any{"call_id": "old", "tool": "shell", "status": "cancelled", "output": "cancelled"}))
			assert.NoErr(t, log.Close())

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			prompts := 0
			gate := tui.NewGate(level, false, nil, func(tea.Msg) { prompts++; cancel() })
			_, ok := gate.Grants().Add("shell", args)
			assert.Eq(t, ok, true)
			live, _, err := b.Resume(saved.Path, core.NewQuietUI(), gate)
			assert.NoErr(t, err)
			_, err = live.Session.Send(ctx, "go on")
			assert.NoErr(t, err)
			assert.NoErr(t, live.Close("ok", 0))

			assert.Eq(t, prompts, 1)
			started := 0
			for _, ev := range fileEvents(t, saved.Path) {
				if ev["type"] == core.EvToolStarted {
					started++
				}
			}
			assert.Eq(t, started, 1) // only the original call
		})
	}
}
