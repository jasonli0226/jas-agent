package core_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/internal/assert"
	"github.com/jasonli0226/jas-agent/providers"
)

type profileSubagentStub struct {
	ask   core.ProfileAsk
	needs bool
	calls int
}

func (*profileSubagentStub) Name() string            { return core.SubagentTool }
func (*profileSubagentStub) Description() string     { return "subagent" }
func (*profileSubagentStub) Schema() json.RawMessage { return json.RawMessage(`{"type":"object"}`) }
func (*profileSubagentStub) Kind() core.Kind         { return core.ReadOnly }
func (s *profileSubagentStub) ProfileAsk(core.ExecPolicy, json.RawMessage) (core.ProfileAsk, bool) {
	return s.ask, s.needs
}
func (s *profileSubagentStub) Call(context.Context, core.ExecPolicy, json.RawMessage) (core.Result, error) {
	s.calls++
	return core.Result{Output: "ran"}, nil
}

func TestGrants_Profile(t *testing.T) {
	g := core.NewGrants(false)
	assert.Eq(t, g.CoversProfile("reviewer"), false)
	assert.Eq(t, g.CoversProfile(""), false)

	disp := g.AddProfile("reviewer")
	assert.Eq(t, disp, "profile: reviewer")
	assert.Eq(t, g.CoversProfile("reviewer"), true)
	assert.Eq(t, g.CoversProfile("other"), false)
	assert.Eq(t, slices.Equal(g.List(), []string{"profile: reviewer"}), true)
	assert.Eq(t, g.Remove(disp), true)
	assert.Eq(t, g.CoversProfile("reviewer"), false)
}

func TestApprover_ProfileNonInteractiveMatrix(t *testing.T) {
	cases := []struct {
		name          string
		level         core.Level
		crossProvider bool
		wantCalls     int
		wantErrCode   int
		wantIsError   bool
	}{
		{"same-provider-never", core.Never, false, 1, 0, false},
		{"same-provider-shell", core.ShellOnly, false, 1, 0, false},
		{"same-provider-mutating", core.AllMutating, false, 0, core.ExitApprovalNeeded, true},
		{"cross-provider-never-refused", core.Never, true, 0, 0, true},
		{"cross-provider-shell-exit5", core.ShellOnly, true, 0, core.ExitApprovalNeeded, true},
		{"cross-provider-mutating-exit5", core.AllMutating, true, 0, core.ExitApprovalNeeded, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stub := &profileSubagentStub{
				needs: true,
				ask: core.ProfileAsk{
					Profile:       "reviewer",
					Summary:       "openai/gpt-5-mini, read_only",
					CrossProvider: tc.crossProvider,
				},
			}
			logPath := filepath.Join(t.TempDir(), "events.jsonl")
			log, err := core.OpenEventLog(logPath, nil, nil)
			assert.NoErr(t, err)
			defer log.Close()

			e := &core.Executor{
				Reg:    core.NewRegistry(stub),
				Policy: core.ExecPolicy{Root: t.TempDir()},
				Gate:   &core.Approver{Level: tc.level, Interactive: false},
				Log:    log,
			}
			call := providers.ContentBlock{
				Type:      providers.BlockToolUse,
				ToolUseID: "p1",
				Name:      core.SubagentTool,
				Input:     json.RawMessage(`{"prompt":"check","profile":"reviewer"}`),
			}
			res, err := e.Run(context.Background(), []providers.ContentBlock{call})
			if tc.wantErrCode != 0 {
				var ee *core.ExitError
				if !errors.As(err, &ee) || ee.Code != tc.wantErrCode {
					t.Fatalf("got err=%v, want exit code %d", err, tc.wantErrCode)
				}
			} else {
				assert.NoErr(t, err)
			}
			assert.Eq(t, stub.calls, tc.wantCalls)
			assert.Eq(t, len(res), 1)
			assert.Eq(t, res[0].IsError, tc.wantIsError)
		})
	}
}

func TestApprover_ProfileInteractivePrompt(t *testing.T) {
	stub := &profileSubagentStub{
		needs: true,
		ask: core.ProfileAsk{
			Profile:       "reviewer",
			Summary:       "anthropic/claude-sonnet, read_only",
			CrossProvider: true,
		},
	}
	var out bytes.Buffer
	app := &core.Approver{
		Level:       core.Never,
		Interactive: true,
		In:          strings.NewReader("y\n"),
		Out:         &out,
	}
	d, err := app.Allow(context.Background(), core.AskProfile(stub, stub.ask), json.RawMessage(`{"profile":"reviewer"}`), nil)
	assert.NoErr(t, err)
	assert.Eq(t, d, core.Granted)
	assert.Contains(t, out.String(), `profile "reviewer"`)
	assert.Contains(t, out.String(), "anthropic/claude-sonnet, read_only")
	assert.Contains(t, out.String(), "cross-provider")
}

// TestApprover_AskAlwaysWrappingAskProfile verifies M2: AskAlways suppresses
// standing grants while keeping the profile prompt summary and cross-provider
// non-interactive refusal at Never.
func TestApprover_AskAlwaysWrappingAskProfile(t *testing.T) {
	stub := &profileSubagentStub{
		needs: true,
		ask: core.ProfileAsk{
			Profile:       "reviewer",
			Summary:       "anthropic/claude-sonnet, read_only",
			CrossProvider: true,
		},
	}
	wrapped := core.AskAlways(core.AskProfile(stub, stub.ask))
	_, direct := core.ProfileAskOf(wrapped)
	assert.Eq(t, direct, false)
	assert.Eq(t, core.MustAsk(wrapped), true)
	sum := core.SummarizeToolRedacted(wrapped, json.RawMessage(`{"profile":"reviewer"}`), nil)
	assert.Contains(t, sum, `profile "reviewer"`)
	assert.Contains(t, sum, "cross-provider")

	app := &core.Approver{Level: core.Never, Interactive: false}
	d, err := app.Allow(context.Background(), wrapped, json.RawMessage(`{"profile":"reviewer"}`), nil)
	assert.NoErr(t, err)
	assert.Eq(t, d, core.Refused)
}

type parallelProfileStub struct {
	mu      sync.Mutex
	active  atomic.Int32
	maxSeen atomic.Int32
	gate    chan struct{}
}

func (*parallelProfileStub) Name() string            { return core.SubagentTool }
func (*parallelProfileStub) Description() string     { return "subagent" }
func (*parallelProfileStub) Schema() json.RawMessage { return json.RawMessage(`{"type":"object"}`) }
func (*parallelProfileStub) Kind() core.Kind         { return core.ReadOnly }
func (*parallelProfileStub) ProfileAsk(_ core.ExecPolicy, args json.RawMessage) (core.ProfileAsk, bool) {
	var a struct {
		Profile string `json:"profile"`
	}
	_ = json.Unmarshal(args, &a)
	return core.ProfileAsk{Profile: a.Profile, Summary: "openai/gpt-5-mini, read_only"}, a.Profile != ""
}
func (s *parallelProfileStub) Call(context.Context, core.ExecPolicy, json.RawMessage) (core.Result, error) {
	cur := s.active.Add(1)
	for {
		prev := s.maxSeen.Load()
		if cur <= prev || s.maxSeen.CompareAndSwap(prev, cur) {
			break
		}
	}
	if cur == 2 {
		s.mu.Lock()
		select {
		case <-s.gate:
		default:
			close(s.gate)
		}
		s.mu.Unlock()
	}
	select {
	case <-s.gate:
	case <-time.After(2 * time.Second):
	}
	s.active.Add(-1)
	return core.Result{Output: "ok"}, nil
}

// TestExecutor_CrossProfileReadOnlyFanOutRunsInParallel verifies M1:
// auto-granted read_only delegations to different profiles still fan out in
// parallel within a single tool batch.
func TestExecutor_CrossProfileReadOnlyFanOutRunsInParallel(t *testing.T) {
	stub := &parallelProfileStub{gate: make(chan struct{})}
	logPath := filepath.Join(t.TempDir(), "events.jsonl")
	log, err := core.OpenEventLog(logPath, nil, nil)
	assert.NoErr(t, err)
	defer log.Close()

	e := &core.Executor{
		Reg:    core.NewRegistry(stub),
		Policy: core.ExecPolicy{Root: t.TempDir()},
		Gate:   &core.Approver{Level: core.Never, Interactive: false},
		Log:    log,
	}
	calls := []providers.ContentBlock{
		{Type: providers.BlockToolUse, ToolUseID: "1", Name: core.SubagentTool, Input: json.RawMessage(`{"prompt":"a","profile":"reviewer"}`)},
		{Type: providers.BlockToolUse, ToolUseID: "2", Name: core.SubagentTool, Input: json.RawMessage(`{"prompt":"b","profile":"security"}`)},
	}
	res, err := e.Run(context.Background(), calls)
	assert.NoErr(t, err)
	assert.Eq(t, len(res), 2)
	assert.Eq(t, res[0].IsError, false)
	assert.Eq(t, res[1].IsError, false)
	assert.Eq(t, stub.maxSeen.Load(), int32(2))
}
