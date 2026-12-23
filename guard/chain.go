package guard

import (
	"context"
	"time"

	"github.com/jasonli0226/jas-agent/core"
)

// Chain runs the primary backend and, when it is unsure or failed, the
// fallback. It holds no mutable state: Check runs from parallel goroutines.
type Chain struct {
	Primary  Backend
	Fallback Backend // nil = none
	T        Thresholds
	Timeout  time.Duration // per backend call; <= 0 means none
}

var _ core.Guard = (*Chain)(nil)

// Check returns a non-nil error only when ctx is done.
func (c *Chain) Check(ctx context.Context, r core.UntrustedResult) (core.Verdict, error) {
	v := c.run(ctx, c.Primary, core.SourceGuard, r)
	if err := ctx.Err(); err != nil {
		return core.Verdict{}, err
	}
	if c.Fallback == nil || (v.Class != core.VerdictUnsure && v.Class != core.VerdictUnavailable) {
		return v, nil
	}
	v = c.run(ctx, c.Fallback, core.SourceGuardFallback, r)
	if err := ctx.Err(); err != nil {
		return core.Verdict{}, err
	}
	return v, nil
}

func (c *Chain) run(ctx context.Context, b Backend, source string, r core.UntrustedResult) core.Verdict {
	if c.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.Timeout)
		defer cancel()
	}
	scores, model, usage, truncated, err := b.Score(ctx, r)
	v := core.Verdict{Scores: scores, Model: model, Source: source, Truncated: truncated, Usage: usage}
	if err != nil {
		v.Class, v.Reason, v.Err = core.VerdictUnavailable, core.ReasonGuardUnavailable, err.Error()
		return v
	}
	v.Class, v.Reason = Classify(scores, c.T)
	// The model never saw the cut-off part, so clean covers only the head.
	if v.Class == core.VerdictClean && truncated {
		v.Class, v.Reason = core.VerdictUnsure, core.ReasonGuardUnsure
	}
	if v.Class == core.VerdictUnavailable {
		v.Err = "guard scores are incomplete or out of range"
	}
	return v
}
