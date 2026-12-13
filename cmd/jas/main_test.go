package main

import (
	"os"
	"testing"

	"github.com/jasonli0226/jas-agent/settings"
)

// TestMain clears the preset key variables: they outrank JAS_API_KEY, so a
// developer's shell (OPENROUTER_API_KEY, say) would otherwise change which
// key, and whether any key, the tests see.
func TestMain(m *testing.M) {
	for _, n := range settings.PresetNames() {
		if p, _ := settings.LookupPreset(n); p.KeyEnv != "" {
			os.Unsetenv(p.KeyEnv)
		}
	}
	os.Exit(m.Run())
}
