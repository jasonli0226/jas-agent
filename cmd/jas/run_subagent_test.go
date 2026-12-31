package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/internal/assert"
	"github.com/jasonli0226/jas-agent/internal/testutil"
	"github.com/jasonli0226/jas-agent/providers"
	"github.com/jasonli0226/jas-agent/providers/fake"
)

func parseJSONL(t *testing.T, out string) []map[string]any {
	t.Helper()
	var events []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var ev map[string]any
		assert.NoErr(t, json.Unmarshal([]byte(line), &ev))
		events = append(events, ev)
	}
	return events
}

func requestToolNames(t *testing.T, body []byte) []string {
	t.Helper()
	var req struct {
		Tools []struct {
			Function struct {
				Name string `json:"name"`
			} `json:"function"`
		} `json:"tools"`
	}
	assert.NoErr(t, json.Unmarshal(body, &req))
	names := make([]string, 0, len(req.Tools))
	for _, tl := range req.Tools {
		names = append(names, tl.Function.Name)
	}
	return names
}

func TestRunCmd_SubagentsFlag(t *testing.T) {
	ra, err := parseRun([]string{"--subagents", "task"})
	assert.NoErr(t, err)
	assert.Eq(t, ra.subagents, true)
	if _, ok := ra.flags["subagents"]; ok {
		t.Fatal("subagents leaked into settings flags")
	}
	raDefault, err := parseRun([]string{"task"})
	assert.NoErr(t, err)
	assert.Eq(t, raDefault.subagents, false)
}

func TestCLI_RunSubagentsDefaultOffUnchanged(t *testing.T) {
	url, bodies := testutil.FakeOpenAI(t, []fake.Turn{{Text: "ok"}})
	out, _, code := runJas(t, []string{"JAS_MODEL=m", "JAS_BASE_URL=" + url, "JAS_API_KEY=test-api-key-value"}, "run", "--json", "say ok")
	assert.Eq(t, code, 0)
	b := bodies()
	assert.Eq(t, len(b), 1)
	names := requestToolNames(t, b[0])
	if slices.Contains(names, core.SubagentTool) {
		t.Fatalf("default jas run exposed subagent tool: %v", names)
	}
	evs := parseJSONL(t, out)
	if _, has := evs[0]["subagents"]; has {
		t.Fatalf("default jas run wrote subagents metadata: %v", evs[0])
	}
}

func TestCLI_RunSubagentsParallelReadOnlyRefusesBackgroundAndLogsReceipt(t *testing.T) {
	dir := t.TempDir()
	assert.NoErr(t, os.WriteFile(filepath.Join(dir, "a.txt"), []byte("alpha"), 0o600))
	home := testutil.TempHome(t)

	// Turn 0: parent emits a refused background:true call and two foreground read_only subagents.
	// Turns 1 & 2: the two foreground subagents answer in parallel.
	// Turn 3: parent synthesizes the final answer.
	url, bodies := testutil.FakeOpenAI(t, []fake.Turn{
		{Calls: []fake.Call{
			{Name: core.SubagentTool, Args: `{"prompt":"bg","background":true}`},
			{Name: core.SubagentTool, Args: `{"prompt":"check part 1"}`},
			{Name: core.SubagentTool, Args: `{"prompt":"check part 2"}`},
		}},
		{Text: "sub-report-A", Usage: providers.Usage{PromptTokens: 40, CompletionTokens: 10}},
		{Text: "sub-report-B", Usage: providers.Usage{PromptTokens: 50, CompletionTokens: 12}},
		{Text: "synthesized"},
	})
	out, errOut, code := runJasIn(t, dir, []string{
		"JAS_MODEL=m", "JAS_BASE_URL=" + url, "JAS_API_KEY=test-api-key-value", "JAS_HOME=" + home,
	}, "run", "--subagents", "--json", "audit in parallel")
	if code != 0 {
		t.Fatalf("exit %d; stderr: %s\nstdout: %s", code, errOut, out)
	}

	// Verify parent tool surface has subagent and no background task_* tools.
	b := bodies()
	parentTools := requestToolNames(t, b[0])
	if !slices.Contains(parentTools, core.SubagentTool) {
		t.Fatalf("expected subagent tool in %v", parentTools)
	}
	for _, banned := range []string{core.TaskShellTool, core.TaskStatusTool, core.TaskOutputTool, "task_stop"} {
		if slices.Contains(parentTools, banned) {
			t.Fatalf("jas run --subagents must not expose %s: %v", banned, parentTools)
		}
	}

	evs := parseJSONL(t, out)
	assert.Eq(t, evs[0]["subagents"], any(true))
	sessionID := evs[0]["session_id"].(string)

	var bgRefused bool
	var taskStarts, taskFinishes int
	for _, ev := range evs {
		switch ev["type"] {
		case core.EvToolResult:
			if ev["tool"] == core.SubagentTool && ev["status"] == "error" && strings.Contains(ev["output"].(string), "chat") {
				bgRefused = true
			}
		case core.EvTaskStarted:
			taskStarts++
			assert.Eq(t, ev["kind"], any(core.TaskKindSubagent))
			assert.Eq(t, ev["background"], any(false))
			assert.Eq(t, ev["mode"], any("read_only"))
			assert.Eq(t, ev["model"], any("m"))
			evPath, _ := ev["events"].(string)
			assert.Contains(t, evPath, ".events.jsonl")
			_, err := os.Stat(evPath)
			assert.NoErr(t, err)
		case core.EvTaskFinished:
			taskFinishes++
			assert.Eq(t, ev["state"], any("done"))
			assert.Eq(t, ev["kind"], any(core.TaskKindSubagent))
			if ev["in_tokens"].(float64) <= 0 || ev["out_tokens"].(float64) <= 0 {
				t.Fatalf("missing token counts on task_finished: %v", ev)
			}
		}
	}
	assert.Eq(t, bgRefused, true)
	assert.Eq(t, taskStarts, 2)
	assert.Eq(t, taskFinishes, 2)

	// Child reports exist on disk.
	_, err := os.Stat(filepath.Join(home, sessionsDir, sessionID, tasksDir, "1.md"))
	assert.NoErr(t, err)
	_, err = os.Stat(filepath.Join(home, sessionsDir, sessionID, tasksDir, "2.md"))
	assert.NoErr(t, err)
}

func TestCLI_RunSubagentsReadOnlyRefusesEditAndOmitsShell(t *testing.T) {
	url, bodies := testutil.FakeOpenAI(t, []fake.Turn{
		// Parent tries edit (refused) and read_only (allowed, without shell).
		{Calls: []fake.Call{
			{Name: core.SubagentTool, Args: `{"prompt":"modify files","mode":"edit"}`},
			{Name: core.SubagentTool, Args: `{"prompt":"inspect code","mode":"read_only"}`},
		}},
		{Text: "child read-only findings"},
		{Text: "final audit"},
	})
	out, errOut, code := runJas(t, []string{"JAS_MODEL=m", "JAS_BASE_URL=" + url, "JAS_API_KEY=test-api-key-value"}, "run", "--read-only", "--subagents", "--json", "audit")
	if code != 0 {
		t.Fatalf("exit %d; stderr: %s\nstdout: %s", code, errOut, out)
	}

	b := bodies()
	assert.Eq(t, len(b), 3)
	// Request 1 is the child read_only subagent: must NOT have shell, write, edit, project, or subagent.
	childTools := requestToolNames(t, b[1])
	for _, banned := range []string{"shell", "write", "edit", "project", core.SubagentTool} {
		if slices.Contains(childTools, banned) {
			t.Fatalf("read-only child subagent must not have %s: %v", banned, childTools)
		}
	}
	for _, want := range []string{"read", "ls", "grep"} {
		if !slices.Contains(childTools, want) {
			t.Fatalf("read-only child subagent missing %s: %v", want, childTools)
		}
	}

	var editRefused bool
	for _, ev := range parseJSONL(t, out) {
		if ev["type"] == core.EvToolResult && ev["tool"] == core.SubagentTool && ev["status"] == "error" &&
			strings.Contains(ev["output"].(string), "read-only") {
			editRefused = true
		}
	}
	assert.Eq(t, editRefused, true)
}

func TestCLI_RunSubagentsEditForwardsTouchedToScenarioCheck(t *testing.T) {
	dir := t.TempDir() // non-git dir: trackChanges relies on forwarded Touched!
	assert.NoErr(t, os.MkdirAll(filepath.Join(dir, ".jas"), 0o700))
	assert.NoErr(t, os.WriteFile(filepath.Join(dir, ".jas", "scenario.yaml"), []byte("check: test -f edited.txt\n"), 0o600))

	url, _ := testutil.FakeOpenAI(t, []fake.Turn{
		{Calls: []fake.Call{{Name: core.SubagentTool, Args: `{"prompt":"create edited.txt","mode":"edit"}`}}},
		// Child writes edited.txt then finishes.
		{Calls: []fake.Call{{Name: "write", Args: `{"path":"edited.txt","content":"hello\n"}`}}},
		{Text: "wrote edited.txt"},
		// Parent finishes; scenario check must trigger because child touched edited.txt.
		{Text: "all done"},
	})
	out, errOut, code := runJasIn(t, dir, []string{
		"JAS_MODEL=m", "JAS_BASE_URL=" + url, "JAS_API_KEY=test-api-key-value",
	}, "run", "--subagents", "--trust-project", "--json", "delegate edit")
	if code != 0 {
		t.Fatalf("exit %d; stderr: %s\nstdout: %s", code, errOut, out)
	}
	var sawCheck bool
	for _, ev := range parseJSONL(t, out) {
		if ev["type"] == core.EvCheckRan {
			sawCheck = true
			assert.Eq(t, ev["exit_code"].(float64), 0.0)
		}
	}
	assert.Eq(t, sawCheck, true)
}

func TestCLI_RunSubagentsSharedMaxTokensExits7WithCacheWeights(t *testing.T) {
	// With --max-tokens 10000:
	// Parent turn 0 settles: 500 uncached + 100 out = 600.
	// Child turn 1 settles: 10000 prompt with 5000 cached (0.1 -> 500) + 4000 cache_write (1.25 -> 5000) + 1000 uncached + 3500 out = 10000!
	// Wait: parent turn 0 also estimates output cap, so pass --max-output-tokens 1000 so estimates stay tiny.
	// Total after child turn 1 = 600 + 10000 = 10600 > 10000, so parent's next request overflows pool "run" -> exit 7.
	url, _ := testutil.FakeOpenAI(t, []fake.Turn{
		{
			Calls: []fake.Call{{Name: core.SubagentTool, Args: `{"prompt":"work"}`}},
			Usage: providers.Usage{PromptTokens: 500, CompletionTokens: 100},
		},
		{
			Text: "child done",
			Usage: providers.Usage{
				PromptTokens:     10000,
				CachedTokens:     5000, // 5000 * 0.1 = 500
				CacheWriteTokens: 4000, // 4000 * 1.25 = 5000 (uncached = 1000) -> prompt charge 6500
				CompletionTokens: 3500, // total child charge = 10000
			},
		},
		{Text: "should never reach parent reply"},
	})
	out, errOut, code := runJas(t, []string{
		"JAS_MODEL=m", "JAS_BASE_URL=" + url, "JAS_API_KEY=test-api-key-value",
	}, "run", "--subagents", "--max-tokens", "10000", "--max-output-tokens", "1000", "--json", "budget test")
	if code != core.ExitBudget {
		t.Fatalf("want exit 7, got %d; stderr: %s\nstdout: %s", code, errOut, out)
	}
	var sawBudgetStop bool
	for _, ev := range parseJSONL(t, out) {
		if ev["type"] == core.EvBudgetStop && ev["reason"] == "tokens" && ev["pool"] == "run" {
			sawBudgetStop = true
			// Parent 600 + child weighted 10000 = 10600 (proves root cache weights 0.1 and 1.25 applied to child).
			assert.Eq(t, ev["used"].(float64), 10600.0)
		}
	}
	assert.Eq(t, sawBudgetStop, true)
}

func TestCLI_RunSubagentsSharedTimeoutExits7(t *testing.T) {
	var (
		mu   sync.Mutex
		turn int
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		n := turn
		turn++
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		fl, _ := w.(http.Flusher)
		if n == 0 {
			w.Write([]byte(`data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_0","type":"function","function":{"name":"subagent","arguments":"{\"prompt\":\"hang\"}"}}]},"finish_reason":null}]}` + "\n\n"))
			w.Write([]byte(`data: {"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}` + "\n\n"))
			w.Write([]byte("data: [DONE]\n\n"))
			if fl != nil {
				fl.Flush()
			}
			return
		}
		// Child request blocks mid-stream until the parent's --timeout cancels ctx.
		w.Write([]byte(`data: {"choices":[{"index":0,"delta":{"role":"assistant","content":"working..."},"finish_reason":null}]}` + "\n\n"))
		if fl != nil {
			fl.Flush()
		}
		<-r.Context().Done()
	}))
	t.Cleanup(srv.Close)

	out, errOut, code := runJas(t, []string{
		"JAS_MODEL=m", "JAS_BASE_URL=" + srv.URL, "JAS_API_KEY=test-api-key-value",
	}, "run", "--subagents", "--timeout", "300ms", "--json", "timeout test")
	if code != core.ExitBudget {
		t.Fatalf("want exit 7, got %d; stderr: %s\nstdout: %s", code, errOut, out)
	}
	var sawTimeout, sawTaskTimedOut bool
	for _, ev := range parseJSONL(t, out) {
		if ev["type"] == core.EvBudgetStop && ev["reason"] == "timeout" {
			sawTimeout = true
		}
		if ev["type"] == core.EvTaskFinished && ev["state"] == "timed_out" && ev["stop_reason"] == "timeout" {
			sawTaskTimedOut = true
		}
	}
	if !sawTimeout || !sawTaskTimedOut {
		t.Fatalf("sawTimeout=%v sawTaskTimedOut=%v\nstdout:\n%s", sawTimeout, sawTaskTimedOut, out)
	}
}

func TestCLI_RunSubagentsCrossProviderAndSameProviderProfiles(t *testing.T) {
	var (
		otherMu   sync.Mutex
		otherHits int
	)
	otherSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		otherMu.Lock()
		otherHits++
		otherMu.Unlock()
		http.Error(w, "should never be contacted", http.StatusTeapot)
	}))
	t.Cleanup(otherSrv.Close)

	setupHome := func(t *testing.T, primaryURL string) string {
		t.Helper()
		home := testutil.TempHome(t)
		// Global config registers "primary" and "other" providers.
		cfg := map[string]any{
			"provider": "primary",
			"model":    "main-model",
			"providers": map[string]any{
				"primary": map[string]any{"base_url": primaryURL},
				"other":   map[string]any{"base_url": otherSrv.URL},
			},
		}
		b, err := json.Marshal(cfg)
		assert.NoErr(t, err)
		assert.NoErr(t, os.WriteFile(filepath.Join(home, configFile), b, 0o600))
		auth := map[string]any{
			"primary": map[string]any{"key": "primary-key"},
			"other":   map[string]any{"key": "other-key"},
		}
		ab, err := json.Marshal(auth)
		assert.NoErr(t, err)
		assert.NoErr(t, os.WriteFile(filepath.Join(home, authFile), ab, 0o600))

		// Same-provider profile "helper"
		helperDir := filepath.Join(home, "profiles", "helper")
		assert.NoErr(t, os.MkdirAll(helperDir, 0o700))
		assert.NoErr(t, os.WriteFile(filepath.Join(helperDir, "config.json"), []byte(`{"model":"helper-model"}`), 0o600))

		// Cross-provider profile "ext"
		extDir := filepath.Join(home, "profiles", "ext")
		assert.NoErr(t, os.MkdirAll(extDir, 0o700))
		assert.NoErr(t, os.WriteFile(filepath.Join(extDir, "config.json"), []byte(`{"model":"other/ext-model"}`), 0o600))
		return home
	}

	t.Run("cross-provider-never-refuses-and-continues", func(t *testing.T) {
		url, _ := testutil.FakeOpenAI(t, []fake.Turn{
			{Calls: []fake.Call{{Name: core.SubagentTool, Args: `{"prompt":"egress","profile":"ext"}`}}},
			{Text: "recovered"},
		})
		home := setupHome(t, url)
		out, errOut, code := runJas(t, []string{"JAS_HOME=" + home}, "run", "--subagents", "--approve=never", "--json", "test")
		if code != 0 {
			t.Fatalf("want exit 0, got %d; stderr: %s\nstdout: %s", code, errOut, out)
		}
		var sawRefused bool
		for _, ev := range parseJSONL(t, out) {
			if ev["type"] == core.EvToolResult && ev["tool"] == core.SubagentTool && ev["status"] == "denied" {
				sawRefused = true
			}
		}
		assert.Eq(t, sawRefused, true)
	})

	t.Run("cross-provider-shell-exits-5", func(t *testing.T) {
		url, _ := testutil.FakeOpenAI(t, []fake.Turn{
			{Calls: []fake.Call{{Name: core.SubagentTool, Args: `{"prompt":"egress","profile":"ext"}`}}},
		})
		home := setupHome(t, url)
		_, errOut, code := runJas(t, []string{"JAS_HOME=" + home}, "run", "--subagents", "--approve=shell", "--json", "test")
		if code != core.ExitApprovalNeeded {
			t.Fatalf("want exit 5, got %d; stderr: %s", code, errOut)
		}
	})

	t.Run("same-provider-shell-auto-allowed", func(t *testing.T) {
		url, _ := testutil.FakeOpenAI(t, []fake.Turn{
			{Calls: []fake.Call{{Name: core.SubagentTool, Args: `{"prompt":"assist","profile":"helper"}`}}},
			{Text: "helper report"},
			{Text: "done"},
		})
		home := setupHome(t, url)
		out, errOut, code := runJas(t, []string{"JAS_HOME=" + home}, "run", "--subagents", "--approve=shell", "--json", "test")
		if code != 0 {
			t.Fatalf("want exit 0, got %d; stderr: %s\nstdout: %s", code, errOut, out)
		}
		var sawHelper bool
		for _, ev := range parseJSONL(t, out) {
			if ev["type"] == core.EvTaskStarted && ev["profile"] == "helper" && ev["model"] == "helper-model" {
				sawHelper = true
			}
		}
		assert.Eq(t, sawHelper, true)
	})

	t.Run("same-provider-mutating-exits-5", func(t *testing.T) {
		url, _ := testutil.FakeOpenAI(t, []fake.Turn{
			{Calls: []fake.Call{{Name: core.SubagentTool, Args: `{"prompt":"assist","profile":"helper"}`}}},
		})
		home := setupHome(t, url)
		_, errOut, code := runJas(t, []string{"JAS_HOME=" + home}, "run", "--subagents", "--approve=mutating", "--json", "test")
		if code != core.ExitApprovalNeeded {
			t.Fatalf("want exit 5, got %d; stderr: %s", code, errOut)
		}
	})

	otherMu.Lock()
	defer otherMu.Unlock()
	assert.Eq(t, otherHits, 0)
}

func TestCLI_RunSubagentsResumeAdvancesNextID(t *testing.T) {
	dir := t.TempDir()
	home := testutil.TempHome(t)
	url, _ := testutil.FakeOpenAI(t, []fake.Turn{
		// Run 1: spawns task #1.
		{Calls: []fake.Call{{Name: core.SubagentTool, Args: `{"prompt":"step 1"}`}}},
		{Text: "report 1"},
		{Text: "run 1 done"},
		// Run 2 (--resume): spawns task #2.
		{Calls: []fake.Call{{Name: core.SubagentTool, Args: `{"prompt":"step 2"}`}}},
		{Text: "report 2"},
		{Text: "run 2 done"},
	})
	env := []string{"JAS_MODEL=m", "JAS_BASE_URL=" + url, "JAS_API_KEY=test-api-key-value", "JAS_HOME=" + home}
	out1, errOut1, code1 := runJasIn(t, dir, env, "run", "--subagents", "--json", "part 1")
	if code1 != 0 {
		t.Fatalf("run 1 exit %d; stderr: %s", code1, errOut1)
	}
	evs1 := parseJSONL(t, out1)
	sessionID := evs1[0]["session_id"].(string)

	out2, errOut2, code2 := runJasIn(t, dir, env, "run", "--subagents", "--resume", sessionID, "--json", "part 2")
	if code2 != 0 {
		t.Fatalf("run 2 exit %d; stderr: %s\nstdout: %s", code2, errOut2, out2)
	}
	var sawTask2 bool
	for _, ev := range parseJSONL(t, out2) {
		if ev["type"] == core.EvTaskStarted {
			assert.Eq(t, ev["task_id"].(float64), 2.0)
			sawTask2 = true
		}
	}
	assert.Eq(t, sawTask2, true)
	_, err := os.Stat(filepath.Join(home, sessionsDir, sessionID, tasksDir, "1.events.jsonl"))
	assert.NoErr(t, err)
	_, err = os.Stat(filepath.Join(home, sessionsDir, sessionID, tasksDir, "2.events.jsonl"))
	assert.NoErr(t, err)
}
