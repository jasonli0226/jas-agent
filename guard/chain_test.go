package guard

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jasonli0226/jas-agent/core"
)

type fakeBackend struct {
	scores map[string]float64
	err    error
	block  bool
	trunc  bool
	calls  atomic.Int32
	mu     sync.Mutex
	got    []Prompt
}

func (f *fakeBackend) Score(ctx context.Context, p Prompt) (map[string]float64, string, core.GuardUsage, bool, error) {
	f.calls.Add(1)
	if f.block {
		<-ctx.Done()
		return nil, "", core.GuardUsage{}, false, ctx.Err()
	}
	f.mu.Lock()
	f.got = append(f.got, p)
	f.mu.Unlock()
	return f.scores, "model", core.GuardUsage{InputTokens: 7}, f.trunc, f.err
}

func all(v float64) map[string]float64 {
	return map[string]float64{"addresses_agent": v, "exfiltration": v, "false_authority": v}
}

var th = Thresholds{DenyAt: 0.8, AllowBelow: 0.4}

func check(t *testing.T, c *Chain) core.Verdict {
	t.Helper()
	v, err := c.Check(context.Background(), core.UntrustedResult{Text: "x"})
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestChain_PrimaryClean(t *testing.T) {
	fb := &fakeBackend{scores: all(0)}
	v := check(t, &Chain{Primary: &fakeBackend{scores: all(0.1)}, Fallback: fb, T: th})
	if v.Class != core.VerdictClean || v.Source != core.SourceGuard || fb.calls.Load() != 0 || v.Model != "model" || v.Usage.InputTokens != 7 {
		t.Fatalf("%+v calls=%d", v, fb.calls.Load())
	}
}

func TestChain_PrimaryFlaggedSkipsFallback(t *testing.T) {
	fb := &fakeBackend{scores: all(0)}
	v := check(t, &Chain{Primary: &fakeBackend{scores: all(0.9)}, Fallback: fb, T: th})
	if v.Class != core.VerdictFlagged || fb.calls.Load() != 0 {
		t.Fatalf("%+v", v)
	}
}

func TestChain_UnsureUsesFallback(t *testing.T) {
	v := check(t, &Chain{Primary: &fakeBackend{scores: all(0.5)}, Fallback: &fakeBackend{scores: all(0.1)}, T: th})
	if v.Class != core.VerdictClean || v.Source != core.SourceGuardFallback {
		t.Fatalf("%+v", v)
	}
}

func TestChain_UnsureNoFallback(t *testing.T) {
	v := check(t, &Chain{Primary: &fakeBackend{scores: all(0.5)}, T: th})
	if v.Class != core.VerdictUnsure || v.Source != core.SourceGuard {
		t.Fatalf("%+v", v)
	}
}

func TestChain_PrimaryErrorUsesFallback(t *testing.T) {
	v := check(t, &Chain{Primary: &fakeBackend{err: errors.New("down")}, Fallback: &fakeBackend{scores: all(0.9)}, T: th})
	if v.Class != core.VerdictFlagged || v.Source != core.SourceGuardFallback {
		t.Fatalf("%+v", v)
	}
}

func TestChain_FallbackErrorUnavailable(t *testing.T) {
	v := check(t, &Chain{Primary: &fakeBackend{scores: all(0.5)}, Fallback: &fakeBackend{err: errors.New("fb down")}, T: th})
	if v.Class != core.VerdictUnavailable || v.Err == "" || v.Reason != core.ReasonGuardUnavailable {
		t.Fatalf("%+v", v)
	}
}

func TestChain_MalformedScoresUnavailable(t *testing.T) {
	v := check(t, &Chain{Primary: &fakeBackend{scores: map[string]float64{"exfiltration": 0}}, T: th})
	if v.Class != core.VerdictUnavailable || v.Reason != core.ReasonGuardUnavailable {
		t.Fatalf("%+v", v)
	}
}

func TestChain_NoFallbackError(t *testing.T) {
	v := check(t, &Chain{Primary: &fakeBackend{err: errors.New("down")}, T: th})
	if v.Class != core.VerdictUnavailable || v.Err != "down" || v.Reason != core.ReasonGuardUnavailable {
		t.Fatalf("%+v", v)
	}
}

func TestChain_Timeout(t *testing.T) {
	v := check(t, &Chain{Primary: &fakeBackend{block: true}, T: th, Timeout: 50 * time.Millisecond})
	if v.Class != core.VerdictUnavailable || v.Err == "" {
		t.Fatalf("%+v", v)
	}
}

func TestChain_ParentCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	fb := &fakeBackend{scores: all(0)}
	v, err := (&Chain{Primary: &fakeBackend{block: true}, Fallback: fb, T: th}).Check(ctx, core.UntrustedResult{})
	if !errors.Is(err, context.Canceled) || v.Class != "" || fb.calls.Load() != 0 {
		t.Fatalf("%+v %v", v, err)
	}
}

func TestChain_ConcurrentChecks(t *testing.T) {
	c := &Chain{Primary: &fakeBackend{scores: all(0.5)}, Fallback: &fakeBackend{scores: all(0.1)}, T: th, Timeout: time.Second}
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if v, err := c.Check(context.Background(), core.UntrustedResult{Text: "x"}); err != nil || v.Class != core.VerdictClean {
				t.Errorf("%+v %v", v, err)
			}
		}()
	}
	wg.Wait()
}

func TestChain_TruncatedCleanIsUnsure(t *testing.T) {
	v := check(t, &Chain{Primary: &fakeBackend{scores: all(0.1), trunc: true}, T: th})
	if v.Class != core.VerdictUnsure || v.Reason != core.ReasonGuardUnsure || !v.Truncated {
		t.Fatalf("truncated clean: %+v", v)
	}
	v = check(t, &Chain{Primary: &fakeBackend{scores: all(0.1)}, T: th})
	if v.Class != core.VerdictClean {
		t.Fatalf("untruncated clean: %+v", v)
	}
	v = check(t, &Chain{Primary: &fakeBackend{scores: all(0.95), trunc: true}, T: th})
	if v.Class != core.VerdictFlagged {
		t.Fatalf("truncated flagged: %+v", v)
	}
}

func page(text string) Prompt {
	return Prompt{Intro: pageIntro, Preamble: statePreamble, Text: text, Questions: Questions}
}
