package settings

import (
	"slices"
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
)

func TestKeys_Metadata(t *testing.T) {
	var basic, live []string
	for _, k := range Keys {
		if GroupTitle(k.Group) == "" {
			t.Errorf("%s: unknown group %q", k.Name, k.Group)
		}
		if k.Summary == "" || len(k.Summary) > 80 || strings.HasSuffix(k.Summary, ".") {
			t.Errorf("%s: summary %q must be 1-80 chars with no trailing period", k.Name, k.Summary)
		}
		if k.Basic {
			basic = append(basic, k.Name)
		}
		if k.Live {
			live = append(live, k.Name)
		}
	}
	assert.Eq(t, strings.Join(LiveKeys(), ","), strings.Join(live, ",")) // Keys order
	slices.Sort(basic)
	assert.Eq(t, strings.Join(basic, ","), "approve,model,profile,provider,reasoning_effort,sandbox,web_tools")
	slices.Sort(live)
	assert.Eq(t, strings.Join(live, ","), "approve,auto_continue_tasks,hints,model,scenario_check")
}
