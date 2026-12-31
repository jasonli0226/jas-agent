package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/internal/assert"
	"github.com/jasonli0226/jas-agent/providers/fake"
	"github.com/jasonli0226/jas-agent/tasks"
	"github.com/jasonli0226/jas-agent/tools"
)

type nopEventLog struct{}

func (nopEventLog) Append(string, any) error           { return nil }
func (nopEventLog) AppendID(string, any) (string, error) { return "", nil }
func (nopEventLog) AppendSync(string, any) error       { return nil }
func (nopEventLog) Sync() error                        { return nil }
func (nopEventLog) Close() error                       { return nil }

func liveSubagentChat(t *testing.T, turns ...fake.Turn) (*testChat, chan *core.Session, chan *tasks.ActivityFeed) {
	t.Helper()
	c := newTasksChat(t)
	dir := t.TempDir()
	log, err := core.OpenEventLog(filepath.Join(dir, "events.jsonl"), nil, nil)
	assert.NoErr(t, err)
	prov := &fake.Provider{Turns: turns}
	sessions := make(chan *core.Session, 8)
	feeds := make(chan *tasks.ActivityFeed, 8)
	mgr := tasks.New(tasks.Config{
		Dir: filepath.Join(dir, "tasks"), Policy: core.ExecPolicy{Root: dir}, Log: log, NextID: 1,
		Subagent: func(spec tasks.SubagentSpec) (tasks.Subagent, error) {
			rawLog, err := core.OpenEventLog(spec.EventsPath, nil, nil)
			if err != nil {
				return tasks.Subagent{}, err
			}
			var rlog core.EventLog = rawLog
			if spec.Activity != nil {
				rlog = spec.Activity.WrapEventLog(rawLog)
			}
			ex := &core.Executor{
				Reg: core.NewRegistry(tools.ReadOnly()...), Policy: core.ExecPolicy{Root: dir},
				Gate: core.AllowAll{}, Log: rlog,
			}
			s, err := core.NewSession(core.SessionConfig{
				Provider: prov, Model: "m", System: "subagent", Exec: ex, Log: rlog,
				UI: core.NewQuietUI(), MaxTurns: 10, WrapUp: true,
			})
			if err != nil {
				_ = rawLog.Close()
				return tasks.Subagent{}, err
			}
			sessions <- s
			feeds <- spec.Activity
			return tasks.Subagent{Session: s, Profile: spec.Profile, Model: "m", Close: func(status string, code int) error {
				err := s.Close(status, code)
				_ = rawLog.Close()
				return err
			}}, nil
		},
	})
	t.Cleanup(func() {
		mgr.StopAll()
		_ = log.Close()
	})
	c.m.live.Tasks = mgr
	return c, sessions, feeds
}

func TestTaskPanel_ListInspectSwitchScrollAndStop(t *testing.T) {
	c, _, feeds := liveSubagentChat(t, fake.Turn{Block: true})
	// Start #1 shell task and #2 background subagent.
	_, err := c.m.live.Tasks.StartShell("echo line1; echo line2; sleep 30", 0, "owner")
	assert.NoErr(t, err)
	_, err = c.m.live.Tasks.StartBackground(tasks.SubagentRequest{
		Prompt: "audit auth", Mode: tasks.ModeReadOnly, Background: true, Profile: "reviewer", By: "agent",
	})
	assert.NoErr(t, err)
	feed := <-feeds
	log := feed.WrapEventLog(nopEventLog{})
	for i := range 25 {
		assert.NoErr(t, log.Append(core.EvToolStarted, map[string]any{
			"call_id": fmt.Sprintf("c%d", i), "tool": "grep",
			"args": json.RawMessage(fmt.Sprintf(`{"pattern":"tok%d","path":"core/"}`, i)),
		}))
		assert.NoErr(t, log.Append(core.EvToolResult, map[string]any{
			"call_id": fmt.Sprintf("c%d", i), "tool": "grep", "status": "ok", "output": "a\nb\n",
		}))
	}
	assert.NoErr(t, log.Append(core.EvUsage, map[string]any{"prompt_tokens": 8000, "completion_tokens": 400}))

	c.key("ctrl+t")
	v := ansi.Strip(c.view())
	assert.Contains(t, v, "▸ tasks & subagents (2)")
	assert.Contains(t, v, "> #2 subagent (read_only · reviewer)")
	assert.Contains(t, v, "8.4k tok")

	// Move down to #1 shell, then back up to #2 subagent.
	c.key("down")
	assert.Contains(t, ansi.Strip(c.view()), "> #1 shell")
	c.key("up")
	assert.Contains(t, ansi.Strip(c.view()), "> #2 subagent")

	// Enter opens Process view for #2 with live activity feed auto-following the tail.
	c.key("enter")
	assert.Eq(t, c.m.taskInspectID, 2)
	assert.Eq(t, c.m.taskInspectTail, true)
	v = ansi.Strip(c.view())
	assert.Contains(t, v, "▸ #2 subagent (read_only · reviewer)")
	assert.Contains(t, v, `"tok24"`)

	// Scrolling up disables auto-follow and shows earlier entries.
	c.update(tea.KeyPressMsg{Code: tea.KeyPgUp})
	assert.Eq(t, c.m.taskInspectTail, false)
	assert.Contains(t, ansi.Strip(c.view()), `"tok0"`)

	// Tab switches directly to #1 shell task without returning to list.
	c.update(tea.KeyPressMsg{Code: tea.KeyTab})
	assert.Eq(t, c.m.taskInspectID, 1)
	assert.Contains(t, ansi.Strip(c.view()), "▸ #1 shell")

	// '[' switches back to #2.
	c.update(tea.KeyPressMsg{Code: '[', Text: "["})
	assert.Eq(t, c.m.taskInspectID, 2)

	// 'x' stops #2 from Process view without logging synchronously in Update.
	c.update(tea.KeyPressMsg{Code: 'x', Text: "x"})
	assert.Contains(t, c.m.hint, "stopping task #2")
	c.waitTask(2, "stopped")

	// Esc returns to Task list view; second Esc closes the panel.
	c.key("esc")
	assert.Eq(t, c.m.taskInspectID, 0)
	assert.Eq(t, c.m.taskPanel, true)
	c.key("esc")
	assert.Eq(t, c.m.taskPanel, false)
}

func TestTaskPanel_SteerStashesDraftAndYieldsToApproval(t *testing.T) {
	c, sessions, _ := liveSubagentChat(t, fake.Turn{Block: true})
	_, err := c.m.live.Tasks.StartBackground(tasks.SubagentRequest{
		Prompt: "look around", Background: true, By: "owner",
	})
	assert.NoErr(t, err)
	rs := <-sessions

	// Enter steer mode from list view, submit a steer, and verify delivery.
	c.key("ctrl+t")
	c.update(tea.KeyPressMsg{Code: 's', Text: "s"})
	assert.Eq(t, c.m.steerTaskID, 1)
	assert.Eq(t, c.m.input.Prompt, "steer #1> ")
	c.typeText("focus on core/exec.go")
	c.key("enter")
	assert.Eq(t, c.m.steerTaskID, 0)
	assert.Eq(t, c.m.input.Prompt, defaultPrompt)
	assert.Eq(t, c.m.hint, "steered subagent #1")
	eqStrings(t, rs.TakeSteering(), []string{"focus on core/exec.go"})

	// Now verify draft preservation when an approval interrupts steer mode.
	c.m.input.SetValue("my unsent chat draft")
	c.m.enterSteer(1)
	assert.Eq(t, c.m.steerTaskID, 1)
	assert.Eq(t, c.m.input.Value(), "")
	c.typeText("half typed steer")

	// A foreground approval arrives while steering: steer cancels cleanly and
	// the original chat draft survives in m.stash until the approval finishes.
	c.fakeRun()
	reply := make(chan string, 1)
	c.update(approvalMsg{prompt: "approve shell: go test? [y/N]", reply: reply})
	assert.Eq(t, c.m.steerTaskID, 0)
	assert.Eq(t, c.m.input.Prompt, defaultPrompt)
	assert.Eq(t, c.m.approval != nil, true)
	c.submit("y")
	assert.Eq(t, <-reply, "y")
	assert.Eq(t, c.m.input.Value(), "my unsent chat draft")
}

func TestTaskPanel_DeliveryWaitsWhileSteerActive(t *testing.T) {
	c, _, _ := liveSubagentChat(t, fake.Turn{Block: true})
	_, err := c.m.live.Tasks.StartBackground(tasks.SubagentRequest{
		Prompt: "look around", Background: true, By: "owner",
	})
	assert.NoErr(t, err)
	c.key("ctrl+t")
	c.update(tea.KeyPressMsg{Code: 's', Text: "s"})
	assert.Eq(t, c.m.steerTaskID, 1)

	// A parked delivery offer must wait while steer mode holds m.input.
	c.m.deliveryPending = append(c.m.deliveryPending, deliverMsg{ids: []int{9}})
	c.now = c.now.Add(time.Minute)
	c.update(parkedTickMsg{})
	assert.Eq(t, c.m.deliver == nil, true)
	assert.Eq(t, c.m.steerTaskID, 1)

	// Exiting steer mode allows the parked delivery offer to open cleanly.
	c.key("esc")
	assert.Eq(t, c.m.steerTaskID, 0)
	c.now = c.now.Add(researcherPromptIdle)
	c.update(parkedTickMsg{})
	assert.Eq(t, c.m.deliver != nil, true)
}

func TestTasks_SlashSteerAndLiveActivityOutput(t *testing.T) {
	c, sessions, feeds := liveSubagentChat(t, fake.Turn{Block: true})
	_, err := c.m.live.Tasks.StartBackground(tasks.SubagentRequest{
		Prompt: "inspect", Background: true, By: "owner",
	})
	assert.NoErr(t, err)
	rs := <-sessions
	feed := <-feeds
	log := feed.WrapEventLog(nopEventLog{})
	assert.NoErr(t, log.Append(core.EvToolStarted, map[string]any{
		"call_id": "r1", "tool": "read", "args": json.RawMessage(`{"path":"core/tokens.go"}`),
	}))
	assert.NoErr(t, log.Append(core.EvToolResult, map[string]any{
		"call_id": "r1", "tool": "read", "status": "ok", "output": "l1\nl2\n",
	}))

	// Live /tasks 1 prints the live activity stream instead of "still researching".
	c.submit("/tasks 1")
	assert.Contains(t, c.printedText(), "read core/tokens.go → 2 lines")

	// /tasks steer 1 <text> steers the running subagent directly.
	c.submit("/tasks steer 1 check   spacing too")
	eqStrings(t, rs.TakeSteering(), []string{"check   spacing too"})
	assert.Contains(t, c.printedText(), "steered subagent #1")
}

func TestSpinner_ForegroundSubagentLoader(t *testing.T) {
	c, _, feeds := liveSubagentChat(t, fake.Turn{Block: true}, fake.Turn{Block: true})
	c.fakeRun()

	ctx1, cancel1 := context.WithCancel(context.Background())
	defer cancel1()
	go func() {
		_, _ = c.m.live.Tasks.StartForeground(ctx1, tasks.SubagentRequest{
			Prompt: "fix exec", Mode: tasks.ModeEdit, Profile: "go-dev", By: "agent",
		})
	}()
	feed1 := <-feeds
	log1 := feed1.WrapEventLog(nopEventLog{})
	assert.NoErr(t, log1.Append(core.EvToolStarted, map[string]any{
		"call_id": "e1", "tool": "edit", "args": json.RawMessage(`{"path":"core/exec.go"}`),
	}))
	assert.NoErr(t, log1.Append(core.EvUsage, map[string]any{"prompt_tokens": 14000, "completion_tokens": 200}))

	loader1 := ansi.Strip(c.m.loader())
	assert.Contains(t, loader1, "subagent#1 (edit · go-dev): edit core/exec.go · 14.2k tok · Ctrl+T inspect")

	// Add a second concurrent foreground subagent: loader switches to plural summary.
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	go func() {
		_, _ = c.m.live.Tasks.StartForeground(ctx2, tasks.SubagentRequest{
			Prompt: "audit", Mode: tasks.ModeReadOnly, By: "agent",
		})
	}()
	feed2 := <-feeds
	assert.NoErr(t, feed2.WrapEventLog(nopEventLog{}).Append(core.EvUsage, map[string]any{"prompt_tokens": 5800, "completion_tokens": 0}))

	loader2 := ansi.Strip(c.m.loader())
	assert.Contains(t, loader2, "2 subagents running (20.0k tok) · Ctrl+T inspect")
}
