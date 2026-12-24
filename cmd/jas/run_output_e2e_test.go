package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
	"github.com/jasonli0226/jas-agent/internal/testutil"
	"github.com/jasonli0226/jas-agent/providers/fake"
)

const okSchema = `{"type":"object","properties":{"ok":{"type":"boolean"}},"required":["ok"],"additionalProperties":false}`

// outputProject is a project dir with schema.json and, when scen is not "",
// a scenario; it returns the dir and the schema path.
func outputProject(t *testing.T, scen string) (string, string) {
	t.Helper()
	proj := t.TempDir()
	if scen != "" {
		writeScenario(t, proj, scen)
	}
	schema := filepath.Join(t.TempDir(), "schema.json")
	assert.NoErr(t, os.WriteFile(schema, []byte(okSchema), 0o644))
	return proj, schema
}

func outputEvents(t *testing.T, out string) []map[string]any {
	t.Helper()
	var evs []map[string]any
	for _, ev := range jsonEvents(t, out) {
		if ev["type"] == "output_checked" {
			evs = append(evs, ev)
		}
	}
	return evs
}

func outFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		return "<missing>"
	}
	return string(b)
}

func TestRunOutput_ValidRound1(t *testing.T) {
	proj, schema := outputProject(t, "")
	o := filepath.Join(proj, "out.json")
	out, _, code, _ := runCheckJas(t, proj, []fake.Turn{{Text: `{"ok": true}`}}, "--output-schema", schema, "-o", o)
	assert.Eq(t, code, 0)
	assert.Eq(t, outFile(t, o), "{\"ok\":true}\n")
	assert.Eq(t, len(outputEvents(t, out)), 1)
}

func TestRunOutput_RepairPasses(t *testing.T) {
	proj, schema := outputProject(t, "")
	o := filepath.Join(proj, "out.json")
	out, _, code, bodies := runCheckJas(t, proj, []fake.Turn{{Text: "sure"}, {Text: `{"ok":true}`}}, "--output-schema", schema, "--output", o)
	assert.Eq(t, code, 0)
	assert.Eq(t, len(outputEvents(t, out)), 2)
	assert.Eq(t, len(bodies()), 2)
	assert.Contains(t, string(bodies()[1]), "did not match the --output-schema")
	assert.Eq(t, outFile(t, o), "{\"ok\":true}\n")
}

func TestRunOutput_Exit6(t *testing.T) {
	proj, schema := outputProject(t, "")
	o := filepath.Join(proj, "out.json")
	_, errOut, code, _ := runCheckJas(t, proj, []fake.Turn{{Text: "sure"}, {Text: "still no"}}, "--output-schema", schema, "-o", o)
	assert.Eq(t, code, 6)
	assert.Eq(t, outFile(t, o), "<missing>")
	assert.Contains(t, errOut, "output did not match --output-schema:")
}

func TestRunOutput_ExistingFileUntouched(t *testing.T) {
	proj, schema := outputProject(t, "")
	o := filepath.Join(proj, "out.json")
	assert.NoErr(t, os.WriteFile(o, []byte("old"), 0o644))
	_, _, code, _ := runCheckJas(t, proj, []fake.Turn{{Text: "a"}, {Text: "b"}}, "--output-schema", schema, "-o", o)
	assert.Eq(t, code, 6)
	assert.Eq(t, outFile(t, o), "old")
}

func TestRunOutput_ReadOnlyRepairs(t *testing.T) {
	proj, schema := outputProject(t, "")
	o := filepath.Join(proj, "out.json")
	_, _, code, _ := runCheckJas(t, proj, []fake.Turn{{Text: "sure"}, {Text: `{"ok":false}`}}, "--read-only", "--output-schema", schema, "-o", o)
	assert.Eq(t, code, 0)
	assert.Eq(t, outFile(t, o), "{\"ok\":false}\n")
}

func TestRunOutput_NoCheckKeepsSchema(t *testing.T) {
	proj, schema := outputProject(t, checkScenario)
	out, _, code, bodies := runCheckJas(t, proj, []fake.Turn{writeX, {Text: "sure"}, {Text: `{"ok":true}`}}, "--no-check", "--output-schema", schema)
	assert.Eq(t, code, 0)
	evs := outputEvents(t, out)
	assert.Eq(t, len(evs), 2)
	assert.Eq(t, evs[1]["round"], any(2.0))
	assert.Eq(t, evs[1]["valid"], any(true))
	assert.Eq(t, len(bodies()), 3)
	assert.Eq(t, len(checkRuns(t, out)), 0)
}

func TestRunOutput_WithScenarioOneFixRound(t *testing.T) {
	proj, schema := outputProject(t, checkScenario)
	o := filepath.Join(proj, "out.json")
	out, _, code, bodies := runCheckJas(t, proj, []fake.Turn{writeX, {Text: "sure"}, writeOK, {Text: `{"ok":true}`}}, "--output-schema", schema, "-o", o)
	assert.Eq(t, code, 0)
	assert.Eq(t, len(bodies()), 4)
	fix := string(bodies()[2])
	assert.Contains(t, fix, "check failed: test -f ok")
	assert.Contains(t, fix, "did not match the --output-schema")
	assert.Eq(t, len(checkRuns(t, out)), 2)
	assert.Eq(t, outFile(t, o), "{\"ok\":true}\n")
}

func TestRunOutput_ScenarioFailsNoFile(t *testing.T) {
	proj, schema := outputProject(t, checkScenario)
	o := filepath.Join(proj, "out.json")
	_, errOut, code, _ := runCheckJas(t, proj, []fake.Turn{writeX, {Text: `{"ok":true}`}, {Text: `{"ok":true}`}}, "--output-schema", schema, "-o", o)
	assert.Eq(t, code, 6)
	assert.Eq(t, outFile(t, o), "<missing>")
	assert.Contains(t, errOut, "check failed after the fix round: test -f ok")
	assert.Eq(t, strings.Contains(errOut, "--output-schema:"), false)
}

func TestRunOutput_ScenarioOnlyFixKeepsJSONReminder(t *testing.T) {
	proj, schema := outputProject(t, checkScenario)
	o := filepath.Join(proj, "out.json")
	_, _, code, bodies := runCheckJas(t, proj, []fake.Turn{writeX, {Text: `{"ok":true}`}, writeOK, {Text: `{"ok":true}`}}, "--output-schema", schema, "-o", o)
	assert.Eq(t, code, 0)
	fix := string(bodies()[2])
	assert.Contains(t, fix, "check failed: test -f ok")
	assert.Eq(t, strings.Contains(fix, "did not match the --output-schema"), false)
	assert.Contains(t, fix, "end with only the JSON value that matches the --output-schema")
	assert.Eq(t, outFile(t, o), "{\"ok\":true}\n")
}

func TestRunOutput_ScenarioFixedJSONStillBad(t *testing.T) {
	proj, schema := outputProject(t, checkScenario)
	o := filepath.Join(proj, "out.json")
	_, errOut, code, _ := runCheckJas(t, proj, []fake.Turn{writeX, {Text: "sure"}, writeOK, {Text: "nope"}}, "--output-schema", schema, "-o", o)
	assert.Eq(t, code, 6)
	assert.Contains(t, errOut, "output did not match --output-schema:")
	assert.Eq(t, strings.Contains(errOut, "check failed after the fix round"), false)
	assert.Eq(t, outFile(t, o), "<missing>")
}

func TestRunOutput_NoChangeScenarioNotRunRound2(t *testing.T) {
	proj, schema := outputProject(t, checkScenario)
	out, _, code, _ := runCheckJas(t, proj, []fake.Turn{{Text: "sure"}, {Text: `{"ok":true}`}}, "--output-schema", schema)
	assert.Eq(t, code, 0)
	assert.Eq(t, len(checkRuns(t, out)), 0)
	assert.Eq(t, len(outputEvents(t, out)), 2)
}

func TestRunOutput_TurnCapBeforeRepair(t *testing.T) {
	proj, schema := outputProject(t, "")
	o := filepath.Join(proj, "out.json")
	out, _, code, _ := runCheckJas(t, proj, []fake.Turn{{Text: "sure"}, {Text: `{"ok":true}`}}, "--max-turns", "1", "--output-schema", schema, "-o", o)
	assert.Eq(t, code, 4)
	assert.Eq(t, outFile(t, o), "<missing>")
	evs := outputEvents(t, out)
	assert.Eq(t, len(evs), 1)
	assert.Eq(t, evs[0]["valid"], any(false))
}

func TestRunOutput_WrapUpAtCap(t *testing.T) {
	proj, schema := outputProject(t, "")
	o := filepath.Join(proj, "out.json")
	out, _, code, _ := runCheckJas(t, proj, []fake.Turn{writeX, writeX}, "--max-turns", "1", "--wrap-up", "--output-schema", schema, "-o", o)
	assert.Eq(t, code, 4)
	assert.Eq(t, len(outputEvents(t, out)), 0)
	assert.Eq(t, outFile(t, o), "<missing>")
}

func TestRunOutput_BadSchemaNoLog(t *testing.T) {
	proj, _ := outputProject(t, "")
	bad := filepath.Join(t.TempDir(), "bad.json")
	assert.NoErr(t, os.WriteFile(bad, []byte("{"), 0o644))
	home := t.TempDir()
	url, _ := testutil.FakeOpenAI(t, []fake.Turn{{Text: "x"}})
	_, _, code := runJasIn(t, proj, jasEnv(home, url), "run", "--trust-project", "--output-schema", bad, "q")
	assert.Eq(t, code, 2)
	_, err := os.Stat(filepath.Join(home, sessionsDir))
	assert.Eq(t, err != nil, true)
}

func TestRunOutput_OWithoutSchema(t *testing.T) {
	proj, _ := outputProject(t, "")
	o := filepath.Join(proj, "o.txt")
	out, _, code, bodies := runCheckJas(t, proj, []fake.Turn{{Text: "  all done\n"}}, "-o", o)
	assert.Eq(t, code, 0)
	assert.Eq(t, outFile(t, o), "all done\n")
	assert.Eq(t, len(outputEvents(t, out)), 0)
	assert.Eq(t, strings.Contains(string(bodies()[0]), "JSON Schema"), false)
}

func TestRunOutput_SystemPromptHasSchema(t *testing.T) {
	proj, schema := outputProject(t, "")
	_, _, _, bodies := runCheckJas(t, proj, []fake.Turn{{Text: `{"ok":true}`}}, "--output-schema", schema)
	assert.Contains(t, string(bodies()[0]), `\"required\":[\"ok\"]`)
}
