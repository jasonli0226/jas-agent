package main

import (
	"os"
	"testing"

	"github.com/jasonli0226/jas-agent/sandbox"
	"github.com/jasonli0226/jas-agent/settings"
)

// TestMain clears the preset key variables: they outrank JAS_API_KEY, so a
// developer's shell (OPENROUTER_API_KEY, say) would otherwise change which
// key, and whether any key, the tests see. It first lets the test binary
// act as the Landlock helper, which re-executes the running binary.
func TestMain(m *testing.M) {
	sandbox.MaybeRunHelper()
	for _, n := range settings.PresetNames() {
		if p, _ := settings.LookupPreset(n); p.KeyEnv != "" {
			os.Unsetenv(p.KeyEnv)
		}
	}
	os.Exit(m.Run())
}
