package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/internal/assert"
)

const outSecret = "sk-proj-AbCdEfGhIjKlMnOpQrStUvWx12345"

func TestExtractJSON(t *testing.T) {
	ok := map[string]string{
		"object":  `{"a":1}`,
		"array":   `["a"]`,
		"spaces":  "  \n{\"a\":1}\n ",
		"fenced":  "Here:\n```json\n{\"a\":1}\n```\nDone.",
		"bare":    "```\n{\"a\":1}\n```",
		"unclose": "```json\n{\"a\":1}",
	}
	for name, in := range ok {
		got, err := extractJSON(in)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		assert.Contains(t, got, `"a"`)
	}
	bad := map[string]string{
		"two blocks": "```\n{}\n```\n```\n{}\n```",
		"prose":      `Result: {"a":1}`,
		"bad block":  "```json\n{nope\n```",
		"too large":  `"` + strings.Repeat("a", maxOutputBytes) + `"`,
	}
	want := map[string]string{
		"two blocks": "found 2 code blocks, expected one",
		"prose":      "final reply is not JSON",
		"bad block":  "code block is not valid JSON",
		"too large":  "output too large",
	}
	for name, in := range bad {
		_, err := extractJSON(in)
		if err == nil {
			t.Fatalf("%s: want error", name)
		}
		assert.Contains(t, err.Error(), want[name])
	}
}

func TestLoadOutputSpec(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		assert.NoErr(t, os.WriteFile(p, []byte(body), 0o644))
		return p
	}
	good := write("s.json", `{"type":"object"}`)
	cases := map[string][2]string{
		"unreadable":  {filepath.Join(dir, "nope.json"), ""},
		"invalid":     {write("bad.json", `{nope`), ""},
		"too big":     {write("big.json", `{"description":"`+strings.Repeat("a", maxSchemaBytes)+`"}`), ""},
		"unsupported": {write("kw.json", `{"unevaluatedProperties":false}`), ""},
		"missing dir": {good, filepath.Join(dir, "no", "out.json")},
		"parent file": {good, filepath.Join(good, "out.json")},
		"o only dir":  {"", filepath.Join(dir, "no", "out.txt")},
	}
	for name, c := range cases {
		_, err := loadOutputSpec(c[0], c[1])
		var ee *core.ExitError
		if err == nil || !asExit(err, &ee) || ee.Code != core.ExitUsage {
			t.Fatalf("%s: want usage error, got %v", name, err)
		}
	}
	o, err := loadOutputSpec(good, filepath.Join(dir, "out.json"))
	assert.NoErr(t, err)
	assert.Eq(t, len(o.hash), 64)
	assert.Contains(t, o.systemNote(), `{"type":"object"}`)
	o, err = loadOutputSpec("", "")
	assert.NoErr(t, err)
	assert.Eq(t, o == nil, true)
	o, err = loadOutputSpec("", filepath.Join(dir, "out.txt"))
	assert.NoErr(t, err)
	assert.Eq(t, o.schema == nil, true)
	assert.Eq(t, o.out, filepath.Join(dir, "out.txt"))
	assert.Eq(t, o.systemNote(), "")
}

func plainSpec(t *testing.T) (*outputSpec, string) {
	t.Helper()
	out := filepath.Join(t.TempDir(), "out.txt")
	o, err := loadOutputSpec("", out)
	assert.NoErr(t, err)
	return o, out
}

func readOut(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	assert.NoErr(t, err)
	return string(b)
}

func TestPlainOutputHook_Writes(t *testing.T) {
	o, out := plainSpec(t)
	redact := (&core.Redactor{}).Redact
	check := composeChecks(nil, plainOutputHook(o, redact), o, "", redact)
	r := check(context.Background(), 1, "  done "+outSecret+"\n")
	assert.Eq(t, r.Failed, false)
	assert.Eq(t, r.Abort, "")
	got := readOut(t, out)
	assert.Eq(t, strings.Contains(got, outSecret), false)
	assert.Eq(t, strings.HasPrefix(got, "done "), true)
	assert.Eq(t, strings.HasSuffix(got, "\n") && !strings.HasSuffix(got, "\n\n"), true)
	if runtime.GOOS != "windows" {
		fi, err := os.Stat(out)
		assert.NoErr(t, err)
		assert.Eq(t, fi.Mode().Perm(), os.FileMode(0o600))
	}
}

func TestPlainOutputHook_EmptyReply(t *testing.T) {
	o, out := plainSpec(t)
	redact := (&core.Redactor{}).Redact
	r := composeChecks(nil, plainOutputHook(o, redact), o, "", redact)(context.Background(), 1, "  ")
	assert.Eq(t, r.Failed, false)
	assert.Eq(t, readOut(t, out), "\n")
}

func failingScenario(failRounds int) func(context.Context, int, string) core.CheckOutcome {
	return func(_ context.Context, round int, _ string) core.CheckOutcome {
		if round <= failRounds {
			return core.CheckOutcome{Failed: true, Fix: "make test failed", Reason: "check failed"}
		}
		return core.CheckOutcome{}
	}
}

func TestPlainOutputHook_ScenarioFailNoFile(t *testing.T) {
	o, out := plainSpec(t)
	redact := (&core.Redactor{}).Redact
	r := composeChecks(failingScenario(1), plainOutputHook(o, redact), o, "make test", redact)(context.Background(), 1, "done")
	assert.Eq(t, r.Failed, true)
	assert.Eq(t, strings.Contains(r.Fix, outputReminder), false)
	_, err := os.Stat(out)
	assert.Eq(t, os.IsNotExist(err), true)
}

func TestPlainOutputHook_FixRoundWins(t *testing.T) {
	o, out := plainSpec(t)
	redact := (&core.Redactor{}).Redact
	check := composeChecks(failingScenario(1), plainOutputHook(o, redact), o, "make test", redact)
	assert.Eq(t, check(context.Background(), 1, "first").Failed, true)
	assert.Eq(t, check(context.Background(), 2, "second").Failed, false)
	assert.Eq(t, readOut(t, out), "second\n")
}

func asExit(err error, target **core.ExitError) bool {
	ee, ok := err.(*core.ExitError)
	*target = ee
	return ok
}

func testSpec(t *testing.T, schema string) (*outputSpec, string) {
	t.Helper()
	dir := t.TempDir()
	sp := filepath.Join(dir, "s.json")
	assert.NoErr(t, os.WriteFile(sp, []byte(schema), 0o644))
	out := filepath.Join(dir, "out.json")
	o, err := loadOutputSpec(sp, out)
	assert.NoErr(t, err)
	return o, out
}

func lastOutputEvent(t *testing.T, l *memLog) outputChecked {
	t.Helper()
	assert.Eq(t, l.types[len(l.types)-1], core.EvOutputChecked)
	return l.payloads[len(l.payloads)-1].(outputChecked)
}

func TestOutputCheckHook_Valid(t *testing.T) {
	o, out := testSpec(t, `{"type":"object","required":["a"]}`)
	log, stderr := &memLog{}, &bytes.Buffer{}
	hook := outputCheckHook(o, log, (&core.Redactor{}).Redact, stderr)
	res := hook(context.Background(), 1, "```json\n{ \"a\": 1 }\n```")
	assert.Eq(t, res, core.CheckOutcome{})
	ev := lastOutputEvent(t, log)
	assert.Eq(t, ev.Round, 1)
	assert.Eq(t, ev.Valid, true)
	assert.Eq(t, ev.SchemaHash, o.hash)
	b, _ := json.Marshal(ev.StructuredOutput)
	assert.Eq(t, string(b), `{"a":1}`)
	_, err := os.Stat(out)
	assert.Eq(t, os.IsNotExist(err), true)
	assert.NoErr(t, o.writePending())
	got, err := os.ReadFile(out)
	assert.NoErr(t, err)
	assert.Eq(t, string(got), "{\"a\":1}\n")
	assert.Eq(t, stderr.Len(), 0)
	if runtime.GOOS != "windows" {
		fi, _ := os.Stat(out)
		assert.Perm(t, fi.Mode().Perm(), 0o600)
	}
}

// An existing -o file keeps its mode: neither widened nor narrowed.
func TestWritePending_KeepsExistingMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no Unix permission bits")
	}
	for _, mode := range []os.FileMode{0o600, 0o640} {
		o, out := testSpec(t, `{"type":"object"}`)
		assert.NoErr(t, os.WriteFile(out, []byte("old\n"), mode))
		assert.NoErr(t, os.Chmod(out, mode)) // umask may have trimmed it
		o.pending = []byte("{}\n")
		assert.NoErr(t, o.writePending())
		fi, err := os.Stat(out)
		assert.NoErr(t, err)
		assert.Perm(t, fi.Mode().Perm(), mode)
	}
}

func TestOutputCheckHook_InvalidRounds(t *testing.T) {
	o, out := testSpec(t, `{"type":"object","required":["a"]}`)
	assert.NoErr(t, os.WriteFile(out, []byte("old\n"), 0o644))
	log, stderr := &memLog{}, &bytes.Buffer{}
	hook := outputCheckHook(o, log, (&core.Redactor{}).Redact, stderr)
	res := hook(context.Background(), 1, `{"b":1}`)
	assert.Eq(t, res.Failed, true)
	assert.Contains(t, res.Fix, "reply with only the JSON value")
	assert.Contains(t, res.Fix, "a")
	assert.Eq(t, lastOutputEvent(t, log).Valid, false)
	assert.Eq(t, lastOutputEvent(t, log).Errors[0].Path, "")
	assert.Eq(t, len(lastOutputEvent(t, log).Errors), 1)
	assert.Eq(t, stderr.String(), "jas: output did not match --output-schema (1 error); one fix round if turns remain\n")

	stderr.Reset()
	res = hook(context.Background(), 2, `nope`)
	assert.Eq(t, res.Reason, "output did not match --output-schema: final reply is not JSON")
	assert.Eq(t, stderr.Len(), 0)
	assert.NoErr(t, o.writePending())
	got, _ := os.ReadFile(out)
	assert.Eq(t, string(got), "old\n")

	hook(context.Background(), 1, `{"a":1}`)
	hook(context.Background(), 2, `nope`)
	assert.NoErr(t, o.writePending())
	got, _ = os.ReadFile(out)
	assert.Eq(t, string(got), "old\n")
}

func TestExtractJSON_SkipsOtherFences(t *testing.T) {
	got, err := extractJSON("```python\nprint(1)\n```\n```json\n{\"a\":1}\n```")
	assert.NoErr(t, err)
	assert.Eq(t, got, `{"a":1}`)
}

func TestOutputCheckHook_ErrorCap(t *testing.T) {
	o, _ := testSpec(t, `{"type":"array","items":{"type":"string"}}`)
	log, stderr := &memLog{}, &bytes.Buffer{}
	hook := outputCheckHook(o, log, (&core.Redactor{}).Redact, stderr)
	items := make([]string, 25)
	for i := range items {
		items[i] = "1"
	}
	res := hook(context.Background(), 1, "["+strings.Join(items, ",")+"]")
	assert.Contains(t, res.Fix, "and 5 more")
	assert.Eq(t, len(lastOutputEvent(t, log).Errors), maxOutputErrors)
	assert.Contains(t, stderr.String(), "(25 errors)")
}

func TestOutputCheckHook_Redaction(t *testing.T) {
	o, out := testSpec(t, `{"type":"object","properties":{"k":{"type":"string"}}}`)
	log := &memLog{}
	hook := outputCheckHook(o, log, (&core.Redactor{}).Redact, &bytes.Buffer{})
	res := hook(context.Background(), 1, fmt.Sprintf(`{"k":%q}`, outSecret))
	assert.Eq(t, res.Failed, false)
	b, _ := json.Marshal(lastOutputEvent(t, log).StructuredOutput)
	assert.NotContains(t, string(b), outSecret)
	assert.NoErr(t, o.writePending())
	got, _ := os.ReadFile(out)
	assert.NotContains(t, string(got), outSecret)
	assert.Contains(t, string(got), `"k"`)

	o2, out2 := testSpec(t, `{"properties":{"k":{"pattern":"^sk-"}}}`)
	hook = outputCheckHook(o2, &memLog{}, (&core.Redactor{}).Redact, &bytes.Buffer{})
	res = hook(context.Background(), 1, fmt.Sprintf(`{"k":%q}`, outSecret))
	assert.Eq(t, res.Failed, true)
	assert.Contains(t, res.Fix, "redacted")
	assert.NotContains(t, res.Fix, outSecret)
	_, err := os.Stat(out2)
	assert.Eq(t, os.IsNotExist(err), true)
}

func TestWritePending_Failure(t *testing.T) {
	o, out := testSpec(t, `{"type":"object"}`)
	dir := filepath.Dir(out)
	log := &memLog{}
	res := outputCheckHook(o, log, (&core.Redactor{}).Redact, &bytes.Buffer{})(context.Background(), 1, `{}`)
	assert.Eq(t, res.Abort, "")
	assert.NoErr(t, os.Chmod(dir, 0o500))
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
	if f, err := os.CreateTemp(dir, "probe"); err == nil {
		f.Close()
		t.Skip("directory permissions not enforced")
	}
	err := o.writePending()
	if err == nil {
		t.Fatal("want write error")
	}
	assert.Contains(t, o.writeAbort(err, (&core.Redactor{}).Redact), "could not write -o "+out)
	assert.Eq(t, lastOutputEvent(t, log).Valid, true)
}

func TestWritePending_NoStashNoFile(t *testing.T) {
	o, out := testSpec(t, `{"type":"object"}`)
	assert.NoErr(t, o.writePending())
	_, err := os.Stat(out)
	assert.Eq(t, os.IsNotExist(err), true)
}

func TestComposeChecks_WriteFailureAborts(t *testing.T) {
	o, out := testSpec(t, `{"type":"object"}`)
	dir := filepath.Dir(out)
	redact := (&core.Redactor{}).Redact
	check := composeChecks(nil, outputCheckHook(o, &memLog{}, redact, &bytes.Buffer{}), o, "", redact)
	assert.NoErr(t, os.Chmod(dir, 0o500))
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
	if f, err := os.CreateTemp(dir, "probe"); err == nil {
		f.Close()
		t.Skip("directory permissions not enforced")
	}
	res := check(context.Background(), 1, `{}`)
	assert.Contains(t, res.Abort, "could not write -o "+out)
	assert.Eq(t, res.Failed, false)
}

func TestOutputCheckHook_ValidNullLogged(t *testing.T) {
	o, _ := testSpec(t, `{"type":["object","null"]}`)
	log := &memLog{}
	hook := outputCheckHook(o, log, (&core.Redactor{}).Redact, &bytes.Buffer{})
	assert.Eq(t, hook(context.Background(), 1, "null"), core.CheckOutcome{})
	b, err := json.Marshal(lastOutputEvent(t, log))
	assert.NoErr(t, err)
	if !strings.Contains(string(b), `"structured_output":null`) {
		t.Fatalf("valid null not logged: %s", b)
	}
}
