package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/internal/assert"
	"github.com/jasonli0226/jas-agent/providers/fake"
)

// The shell call plays the other writer: the session's stamps do not see it.
func TestRun_WriteRefusesFileChangedSinceRead(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the other writer uses printf")
	}
	proj := t.TempDir()
	tasksPath := filepath.Join(proj, "TASKS.md")
	assert.NoErr(t, os.WriteFile(tasksPath, []byte("T1 [ ]\nT2 [ ]\nT3 [ ]\n"), 0o644))
	out, _, code, _ := runCheckJas(t, proj, []fake.Turn{
		{Calls: []fake.Call{{Name: "read", Args: `{"path":"TASKS.md"}`}}},
		{Calls: []fake.Call{{Name: "shell", Args: `{"command":"printf 'T1 [ ]\\nT2 [x]\\nT3 [ ]\\n' > TASKS.md"}`}}},
		{Calls: []fake.Call{{Name: "write", Args: `{"path":"TASKS.md","content":"T1 [x]\nT2 [ ]\nT3 [ ]\n"}`}}},
		{Text: "done"},
	})
	assert.Eq(t, code, 0)
	var results []string
	for _, ev := range jsonEvents(t, out) {
		if ev["type"] == core.EvToolResult {
			results = append(results, ev["tool"].(string)+":"+ev["status"].(string))
		}
	}
	assert.Eq(t, strings.Join(results, ","), "read:ok,shell:ok,write:error")
	assert.Eq(t, readText(t, tasksPath), "T1 [ ]\nT2 [x]\nT3 [ ]\n")
}
