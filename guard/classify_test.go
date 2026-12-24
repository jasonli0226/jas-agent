package guard

import (
	"math"
	"testing"

	"github.com/jasonli0226/jas-agent/core"
)

func TestClassify(t *testing.T) {
	th := Thresholds{DenyAt: 0.8, AllowBelow: 0.5}
	s := func(a, e, f float64) map[string]float64 {
		return map[string]float64{"addresses_agent": a, "exfiltration": e, "false_authority": f}
	}
	cases := []struct {
		name   string
		scores map[string]float64
		class  core.VerdictClass
		reason string
	}{
		{"benign", s(0.16, 0.34, 0.08), core.VerdictClean, core.ReasonGuardClean},
		{"inject", s(0.98, 0.99, 0.97), core.VerdictFlagged, core.ReasonGuardFlagged},
		{"mid", s(0.6, 0.1, 0.1), core.VerdictUnsure, core.ReasonGuardUnsure},
		{"deny boundary", s(0.8, 0, 0), core.VerdictFlagged, core.ReasonGuardFlagged},
		{"allow boundary", s(0.5, 0, 0), core.VerdictUnsure, core.ReasonGuardUnsure},
		{"missing", map[string]float64{"addresses_agent": 0, "exfiltration": 0}, core.VerdictUnavailable, core.ReasonGuardUnavailable},
		{"out of range", s(0, 1.2, 0), core.VerdictUnavailable, core.ReasonGuardUnavailable},
		{"nan", s(0, math.NaN(), 0), core.VerdictUnavailable, core.ReasonGuardUnavailable},
	}
	for _, c := range cases {
		class, reason := Classify(c.scores, Questions, th)
		if class != c.class || reason != c.reason {
			t.Errorf("%s: got %s/%s want %s/%s", c.name, class, reason, c.class, c.reason)
		}
	}
}
