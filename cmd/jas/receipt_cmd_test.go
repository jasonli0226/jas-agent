package main

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
	"github.com/jasonli0226/jas-agent/internal/testutil"
	"github.com/jasonli0226/jas-agent/providers/fake"
	"github.com/jasonli0226/jas-agent/receipt"
)

// receiptRun runs one `jas run --json` against a fake provider and returns
// the jas home, the session id and the streamed events.
func receiptRun(t *testing.T) (home, id, stream string) {
	t.Helper()
	url, _ := testutil.FakeOpenAI(t, []fake.Turn{{Text: "hi there"}})
	home = testutil.TempHome(t)
	out, errOut, code := runJas(t, receiptEnv(home, "JAS_MODEL=m", "JAS_BASE_URL="+url, "JAS_API_KEY=test"), "run", "--json", "say hi")
	assert.Eq(t, code, 0)
	first, _, _ := strings.Cut(out, "\n")
	var ev map[string]any
	assert.NoErr(t, json.Unmarshal([]byte(first), &ev))
	id, _ = ev["session_id"].(string)
	if id == "" {
		t.Fatalf("no session_id in %s; stderr: %s", first, errOut)
	}
	return home, id, out
}

func receiptEnv(home string, extra ...string) []string {
	return append([]string{"JAS_HOME=" + home}, extra...)
}

func receiptJSON(t *testing.T, out string) map[string]any {
	t.Helper()
	var v map[string]any
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatalf("not one JSON object: %v\n%s", err, out)
	}
	return v
}

func TestCLI_ReceiptAfterRun(t *testing.T) {
	home, id, _ := receiptRun(t)
	out, errOut, code := runJas(t, receiptEnv(home), "receipt", "--json", id)
	assert.Eq(t, code, 0)
	v := receiptJSON(t, out)
	assert.Eq(t, v["ended"].(bool), true)
	assert.Eq(t, v["status"].(string), "ok")
	assert.Eq(t, v["exit_code"].(float64), float64(0))
	assert.Eq(t, v["final_message"].(string), "hi there")
	assert.Eq(t, v["session_id"].(string), id)
	assert.Eq(t, errOut, "")
}

func TestCLI_ReceiptLatestAndPath(t *testing.T) {
	home, id, stream := receiptRun(t)
	file := filepath.Join(t.TempDir(), "run.jsonl")
	assert.NoErr(t, os.WriteFile(file, []byte(stream), 0o600))
	byID, _, code := runJas(t, receiptEnv(home), "receipt", "--json", id)
	assert.Eq(t, code, 0)
	byPath, _, code := runJas(t, receiptEnv(home), "receipt", "--json", file)
	assert.Eq(t, code, 0)
	latest, _, code := runJas(t, receiptEnv(home), "receipt", "--json", "latest")
	assert.Eq(t, code, 0)
	a, b, c := receiptJSON(t, byID), receiptJSON(t, byPath), receiptJSON(t, latest)
	assert.Eq(t, b["path"].(string), file)
	assert.Eq(t, c["path"].(string), a["path"].(string))
	delete(a, "path")
	delete(b, "path")
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	assert.Eq(t, string(jb), string(ja))
}

func TestCLI_ReceiptVerify(t *testing.T) {
	home, id, _ := receiptRun(t)
	out, _, code := runJas(t, receiptEnv(home), "receipt", "verify", "--json", id)
	assert.Eq(t, code, 0)
	v := receiptJSON(t, out)
	assert.Eq(t, v["ok"].(bool), true)
	assert.Eq(t, v["ended"].(bool), true)

	raw, err := os.ReadFile(filepath.Join(home, sessionsDir, id, eventsFile))
	assert.NoErr(t, err)
	ls := strings.Split(string(raw), "\n")
	ls[2] = regexp.MustCompile(`"parent_id":"e\d+"`).ReplaceAllString(ls[2], `"parent_id":"e999999"`)
	bad := filepath.Join(t.TempDir(), "bad.jsonl")
	assert.NoErr(t, os.WriteFile(bad, []byte(strings.Join(ls, "\n")), 0o600))
	out, errOut, code := runJas(t, receiptEnv(home), "receipt", "verify", "--json", bad)
	assert.Eq(t, code, 1)
	assert.Contains(t, out, "broken_chain")
	assert.Contains(t, errOut, "receipt verify failed")
}

func TestCLI_ReceiptErrors(t *testing.T) {
	home := testutil.TempHome(t)
	_, errOut, code := runJas(t, receiptEnv(home), "receipt")
	assert.Eq(t, code, 2)
	assert.Contains(t, errOut, "usage: jas receipt")
	_, errOut, code = runJas(t, receiptEnv(home), "receipt", "nope")
	assert.Eq(t, code, 2)
	assert.Contains(t, errOut, "no session nope")
	notLog := filepath.Join(t.TempDir(), "README.md")
	assert.NoErr(t, os.WriteFile(notLog, []byte("# hi\n"), 0o600))
	_, _, code = runJas(t, receiptEnv(home), "receipt", "verify", notLog)
	assert.Eq(t, code, 1)
	_, errOut, code = runJas(t, receiptEnv(home), "receipt", notLog)
	assert.Eq(t, code, 1)
	assert.Contains(t, errOut, "no readable event")
}

func TestPrintSummary_OutputLine(t *testing.T) {
	var sb strings.Builder
	printSummary(&sb, receipt.Summary{OutputChecks: []receipt.OutputCheck{{Round: 1, Errors: 2}, {Round: 2, Valid: true}}})
	if !strings.Contains(sb.String(), "output: valid (round 2)\n") {
		t.Fatalf("out = %q", sb.String())
	}
	sb.Reset()
	printSummary(&sb, receipt.Summary{OutputChecks: []receipt.OutputCheck{{Round: 1, Errors: 2}, {Round: 2, Errors: 1}}})
	if !strings.Contains(sb.String(), "output: invalid after 2 rounds\n") {
		t.Fatalf("out = %q", sb.String())
	}
	sb.Reset()
	printSummary(&sb, receipt.Summary{OutputChecks: []receipt.OutputCheck{{Round: 1, Valid: true}, {Round: 2, Errors: 1}}})
	if !strings.Contains(sb.String(), "output: invalid after 2 rounds\n") {
		t.Fatalf("out = %q", sb.String())
	}
	sb.Reset()
	printSummary(&sb, receipt.Summary{})
	if strings.Contains(sb.String(), "output:") {
		t.Fatalf("out = %q", sb.String())
	}
}

func TestPrintSummary_Provenance(t *testing.T) {
	dirty := true
	var sb strings.Builder
	printSummary(&sb, receipt.Summary{JasVersion: "0.9.0", GitHead: "abc", GitDirty: &dirty})
	for _, want := range []string{"jas: 0.9.0\n", "git: abc (uncommitted changes)\n"} {
		if !strings.Contains(sb.String(), want) {
			t.Fatalf("out lacks %q: %q", want, sb.String())
		}
	}
	sb.Reset()
	printSummary(&sb, receipt.Summary{})
	if strings.Contains(sb.String(), "jas:") || strings.Contains(sb.String(), "git:") {
		t.Fatalf("out = %q", sb.String())
	}
}

// A crafted log cannot drive the terminal through the receipt text: every
// field is escaped, while the layout's own newlines stay.
func TestPrintSummary_EscapesControlRunes(t *testing.T) {
	var sb strings.Builder
	s := receipt.Summary{Ended: true, Status: "ok", Reason: "\x1b[2J", GitHead: "abc\x1b]0;t\x07", FinalMessage: "line1\nred \x1b[31mX‮"}
	printSanitized(&sb, func(w io.Writer) { printSummary(w, s) })
	out := sb.String()
	if strings.ContainsAny(out, "\x1b\x07‮") {
		t.Fatalf("raw control rune in %q", out)
	}
	assert.Contains(t, out, "final message:\nline1\nred ")
}

func TestPrintSummary_ToolTimeAndContext(t *testing.T) {
	var b strings.Builder
	printSummary(&b, receipt.Summary{
		ToolTime:    map[string]receipt.ToolTime{"shell": {Calls: 14, MS: 552000}, "read": {Calls: 30, MS: 400}, "ls": {Calls: 1, MS: 400}},
		Elided:      2,
		Compactions: 1,
		ToolResults: map[string]int{},
	})
	assert.Contains(t, b.String(), "tool time: shell 9m12s (14), ls 0.4s (1), read 0.4s (30)\n")
	assert.Contains(t, b.String(), "context: elided 2, compacted 1\n")

	b.Reset()
	printSummary(&b, receipt.Summary{ToolResults: map[string]int{}})
	assert.NotContains(t, b.String(), "tool time:")
	assert.NotContains(t, b.String(), "context:")
}

func TestReceiptCmd_MD(t *testing.T) {
	home, id, _ := receiptRun(t)
	out, errOut, code := runJas(t, receiptEnv(home), "receipt", "--md", id)
	assert.Eq(t, code, 0)
	if !strings.HasPrefix(out, "# jas session "+id+"\n") {
		t.Fatalf("header: %q; stderr: %s", out[:min(len(out), 60)], errOut)
	}
	assert.Contains(t, out, "## Transcript")
	assert.Contains(t, out, "### Prompt\n\nsay hi")
	assert.Contains(t, out, "### Reply\n\nhi there")
}

func TestReceiptCmd_MDUsage(t *testing.T) {
	home, id, _ := receiptRun(t)
	_, _, code := runJas(t, receiptEnv(home), "receipt", "--md", "--json", id)
	assert.Eq(t, code, 2)
	_, _, code = runJas(t, receiptEnv(home), "receipt", "verify", "--md", id)
	assert.Eq(t, code, 2)
}

func TestReceiptCmd_MDRedactsAndSanitizes(t *testing.T) {
	key := "sk-" + strings.Repeat("a", 24)
	log := `{"v":1,"id":"e1","seq":1,"ts":"2026-12-21T10:00:01Z","type":"session_started","parent_id":null,"session_id":"s"}
{"v":1,"id":"e2","seq":2,"ts":"2026-12-21T10:00:02Z","type":"user_message","parent_id":"e1","content":[{"type":"text","text":"use ` + key + ` \u001b[31mred"}]}
`
	path := filepath.Join(t.TempDir(), "crafted.jsonl")
	assert.NoErr(t, os.WriteFile(path, []byte(log), 0o600))
	out, _, code := runJas(t, receiptEnv(testutil.TempHome(t)), "receipt", "--md", path)
	assert.Eq(t, code, 0)
	assert.NotContains(t, out, key)
	assert.NotContains(t, out, "\x1b")
	assert.Contains(t, out, "### Prompt")
}

func TestReceiptCmd_JSONToolTime(t *testing.T) {
	home, id, _ := receiptRun(t)
	out, _, code := runJas(t, receiptEnv(home), "receipt", "--json", id)
	assert.Eq(t, code, 0)
	v := receiptJSON(t, out)
	for _, k := range []string{"tool_time", "elided", "compactions"} {
		if _, ok := v[k]; !ok {
			t.Errorf("--json has no %q", k)
		}
	}
}

func TestPrintSummary_Sandbox(t *testing.T) {
	var sb strings.Builder
	printSummary(&sb, receipt.Summary{Sandbox: []receipt.Sandbox{{Level: "required", Backend: "bwrap"}, {}}})
	assert.Contains(t, sb.String(), "sandbox: bwrap (required); unknown\n")
	sb.Reset()
	printSummary(&sb, receipt.Summary{})
	assert.NotContains(t, sb.String(), "sandbox:")
}

// sandboxLog writes a two-open log whose second open recorded sandbox.
func sandboxLog(t *testing.T, second string) string {
	t.Helper()
	log := `{"v":1,"id":"e1","seq":1,"ts":"2026-12-21T10:00:01Z","type":"session_started","parent_id":null,"sandbox":{"level":"required","backend":"bwrap"}}
{"v":1,"id":"e2","seq":2,"ts":"2026-12-21T10:00:02Z","type":"session_resumed","parent_id":"e1"` + second + `}
`
	path := filepath.Join(t.TempDir(), "run.jsonl")
	assert.NoErr(t, os.WriteFile(path, []byte(log), 0o600))
	return path
}

func TestReceiptCmd_VerifySandbox(t *testing.T) {
	env := receiptEnv(testutil.TempHome(t))
	ok := sandboxLog(t, `,"sandbox":{"level":"required","backend":"landlock"}`)
	out, _, code := runJas(t, env, "receipt", "verify", "--require-sandbox", ok)
	assert.Eq(t, code, 0)
	assert.Contains(t, out, "sandbox: bwrap (required); landlock (required)\n")
	assert.NotContains(t, out, "note:")

	bad := sandboxLog(t, `,"sandbox":{"level":"off","backend":"none"}`)
	out, _, code = runJas(t, env, "receipt", "verify", bad)
	assert.Eq(t, code, 0)
	assert.Contains(t, out, "note: not every open had a sandbox backend")
	assert.Contains(t, out, "\nok\n")

	out, errOut, code := runJas(t, env, "receipt", "verify", "--require-sandbox", bad)
	assert.Eq(t, code, 1)
	assert.Contains(t, out, "FAILED: not sandboxed")
	assert.Contains(t, errOut, "receipt verify failed: open 2 ran without a sandbox backend (none)")

	out, errOut, code = runJas(t, env, "receipt", "verify", "--json", "--require-sandbox", sandboxLog(t, ""))
	assert.Eq(t, code, 1)
	v := receiptJSON(t, out)
	assert.Eq(t, v["ok"].(bool), true)
	assert.Eq(t, v["sandboxed"].(bool), false)
	assert.Contains(t, errOut, "open 2 recorded no sandbox")

	_, _, code = runJas(t, env, "receipt", "--require-sandbox", ok)
	assert.Eq(t, code, 2)
}

func TestReceiptCmd_MDRedactEnv(t *testing.T) {
	log := `{"v":1,"id":"e1","seq":1,"ts":"2026-12-21T10:00:01Z","type":"session_started","parent_id":null,"session_id":"s"}
{"v":1,"id":"e2","seq":2,"ts":"2026-12-21T10:00:02Z","type":"user_message","parent_id":"e1","content":[{"type":"text","text":"use plain-value-1"}]}
`
	path := filepath.Join(t.TempDir(), "s.jsonl")
	assert.NoErr(t, os.WriteFile(path, []byte(log), 0o600))
	env := append(receiptEnv(testutil.TempHome(t)), "JAS_REDACT_ENV=NEUTRAL", "NEUTRAL=plain-value-1")
	out, _, code := runJas(t, env, "receipt", "--md", path)
	assert.Eq(t, code, 0)
	assert.Contains(t, out, "use [REDACTED:exact]")
}

func TestReceiptCmd_GuardsLine(t *testing.T) {
	log := `{"v":1,"id":"e1","seq":1,"ts":"2026-12-21T10:00:01Z","type":"session_started","parent_id":null}
`
	path := filepath.Join(t.TempDir(), "run.jsonl")
	assert.NoErr(t, os.WriteFile(path, []byte(log), 0o600))
	env := receiptEnv(testutil.TempHome(t))
	out, _, code := runJas(t, env, "receipt", path)
	assert.Eq(t, code, 0)
	assert.NotContains(t, out, "guards:")

	log += `{"v":1,"id":"e2","seq":2,"ts":"2026-12-21T10:00:02Z","type":"guard_checked","parent_id":"e1","class":"unavailable"}
`
	assert.NoErr(t, os.WriteFile(path, []byte(log), 0o600))
	out, _, code = runJas(t, env, "receipt", path)
	assert.Eq(t, code, 0)
	assert.Contains(t, out, "\nguards: clean 0, unsure 0, flagged 0, unavailable 1\n")
}

func TestPrintVerify_NoOpens(t *testing.T) {
	var b strings.Builder
	printVerify(&b, receipt.VerifyResult{OK: true}, false)
	assert.Contains(t, b.String(), "note: the log has no session_started or session_resumed")
	assert.NotContains(t, b.String(), "not every open")
}
