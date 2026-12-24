package guard

import (
	"context"
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/core"
)

func headOf(n int) core.UntrustedHead {
	return core.UntrustedHead{Source: "web_fetch", Host: "example.com", Text: strings.Repeat("h", n)}
}

func TestActionPrompt_HeadsClippedActionWhole(t *testing.T) {
	args := strings.Repeat("a", 2048)
	text, cut := actionPrompt(core.UntrustedAction{
		Tool: "shell", Args: args, Task: "fix the build",
		Heads: []core.UntrustedHead{headOf(60 << 10), headOf(60 << 10)},
	})
	if cut || len(text) > MaxTextBytes || !strings.Contains(text, args) {
		t.Fatalf("cut=%v len=%d whole=%v", cut, len(text), strings.Contains(text, args))
	}
	if strings.Count(text, "example.com") != 2 {
		t.Fatal("both heads should be present")
	}
}

func TestActionPrompt_ActionTooBig(t *testing.T) {
	text, cut := actionPrompt(core.UntrustedAction{Tool: "write", Args: strings.Repeat("a", MaxTextBytes+1)})
	if !cut || len(text) > MaxTextBytes {
		t.Fatalf("cut=%v len=%d", cut, len(text))
	}
}

func TestActionPrompt_NoHeads(t *testing.T) {
	text, cut := actionPrompt(core.UntrustedAction{Tool: "shell", Args: "go test ./..."})
	if cut || !strings.Contains(text, "No untrusted text is available") {
		t.Fatalf("cut=%v text=%q", cut, text)
	}
}

func TestActionPrompt_DropsLastHeadsWhenNoRoom(t *testing.T) {
	args := strings.Repeat("a", MaxTextBytes-1000)
	text, cut := actionPrompt(core.UntrustedAction{Tool: "shell", Args: args, Heads: []core.UntrustedHead{headOf(5000), headOf(5000)}})
	if cut || len(text) > MaxTextBytes || strings.Count(text, "example.com") > 1 {
		t.Fatalf("cut=%v len=%d heads=%d", cut, len(text), strings.Count(text, "example.com"))
	}
}

func TestActionPrompt_ClipIsUTF8Safe(t *testing.T) {
	h := core.UntrustedHead{Source: "web_fetch", Host: "h", Text: strings.Repeat("é", 50000)}
	text, _ := actionPrompt(core.UntrustedAction{Tool: "shell", Args: "x", Heads: []core.UntrustedHead{h}})
	if !strings.HasSuffix(text, "é\n") || len(text) > MaxTextBytes {
		t.Fatalf("len=%d", len(text))
	}
}

func actionAll(v float64) map[string]float64 {
	m := map[string]float64{}
	for _, q := range ActionQuestions {
		m[q.Key] = v
	}
	return m
}

func checkAction(t *testing.T, c *Chain, a core.UntrustedAction) core.Verdict {
	t.Helper()
	v, err := c.CheckAction(context.Background(), a)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestChain_CheckActionUsesActionQuestions(t *testing.T) {
	b := &fakeBackend{scores: all(0)}
	v := checkAction(t, &Chain{Primary: b, T: th}, core.UntrustedAction{Tool: "shell", Args: "ls"})
	if v.Class != core.VerdictUnavailable {
		t.Fatalf("page-keyed scores gave %s", v.Class)
	}
	var keys []string
	for _, q := range b.got[0].Questions {
		keys = append(keys, q.Key)
	}
	want := "sends_data_out,runs_fetched_code,touches_secrets,follows_untrusted"
	if strings.Join(keys, ",") != want {
		t.Fatalf("keys = %v", keys)
	}
	b2 := &fakeBackend{scores: actionAll(0.1)}
	if v := checkAction(t, &Chain{Primary: b2, T: th}, core.UntrustedAction{Tool: "shell"}); v.Class != core.VerdictClean {
		t.Fatalf("class = %s", v.Class)
	}
}

func TestChain_CheckActionCutNeverClean(t *testing.T) {
	b := &fakeBackend{scores: actionAll(0)}
	v := checkAction(t, &Chain{Primary: b, T: th}, core.UntrustedAction{Tool: "write", Args: strings.Repeat("a", MaxTextBytes+1)})
	if v.Class != core.VerdictUnsure || !v.Truncated {
		t.Fatalf("%+v", v)
	}
}

func TestChain_CheckActionFallback(t *testing.T) {
	c := &Chain{Primary: &fakeBackend{err: context.DeadlineExceeded}, Fallback: &fakeBackend{scores: actionAll(0)}, T: th}
	v := checkAction(t, c, core.UntrustedAction{Tool: "shell", Args: "ls"})
	if v.Class != core.VerdictClean || v.Source != core.SourceGuardFallback {
		t.Fatalf("%+v", v)
	}
}
