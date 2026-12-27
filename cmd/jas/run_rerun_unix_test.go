//go:build unix

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/internal/assert"
	"github.com/jasonli0226/jas-agent/providers/fake"
)

// The first run appends to ran.txt and then hangs until --timeout stops it.
const migrate = `echo x >> ran.txt; [ -f go ] || sleep 30`

func migrateTurn() fake.Turn {
	return fake.Turn{Calls: []fake.Call{{Name: "shell", Args: `{"command":"` + migrate + `"}`}}}
}

func (r resumeRig) migrations(t *testing.T) int {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(r.proj, "ran.txt"))
	assert.NoErr(t, err)
	return strings.Count(string(b), "x")
}

func TestCLI_RerunOfTimedOutCommand(t *testing.T) {
	r := newResumeRig(t)
	out, _, code, _ := r.run(t, []fake.Turn{migrateTurn()}, nil, "--timeout", "2s", "q")
	assert.Eq(t, code, core.ExitBudget)
	path := r.logPath(sessionID(t, out))
	assert.Eq(t, r.migrations(t), 1)
	assert.NoErr(t, os.WriteFile(filepath.Join(r.proj, "go"), nil, 0o600))

	rerun := []fake.Turn{migrateTurn(), {Text: "done"}}
	for range 2 { // a denied rerun is still protected on the next resume
		_, _, code, bodies := r.run(t, rerun, nil, "--resume", "latest")
		assert.Eq(t, code, 0)
		assert.Eq(t, r.migrations(t), 1)
		assert.Contains(t, string(bodies()[0]), "may have partly run")
		assert.Contains(t, string(bodies()[1]), "may still be running")
	}

	_, _, code, _ = r.run(t, rerun, nil, "--approve=shell", "--resume", "latest")
	assert.Eq(t, code, core.ExitApprovalNeeded)
	assert.Eq(t, r.migrations(t), 1)

	_, _, code, _ = r.run(t, rerun, nil, "--allow-rerun", "--resume", "latest")
	assert.Eq(t, code, 0)
	assert.Eq(t, r.migrations(t), 2)

	var got []string
	for _, e := range fileEvents(t, path) {
		if e["type"] == core.EvApproval {
			assert.Eq(t, e["reason"], any(core.ReasonRerunInterrupted))
			src, _ := e["source"].(string)
			got = append(got, e["decision"].(string)+"/"+src)
		}
	}
	assert.Eq(t, strings.Join(got, " "), "denied/policy denied/policy unavailable/ granted/flag")
}
