package core

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jasonli0226/jas-agent/providers"
)

// DefaultMaxTurns is used when MaxTurns is not positive.
const DefaultMaxTurns = 50

// session_ended statuses.
const (
	endOK             = "ok"
	endContextFull    = "context_full"
	endTurnCap        = "turn_cap"
	endApprovalNeeded = "approval_needed"
	endInterrupted    = "interrupted"
	endFailed         = "failed"
	endBudget         = "budget_exceeded"
	endOutputCap      = "output_cap"
)

// finishLength is the finish_reason of a reply cut off at max_tokens.
const finishLength = "length"

// Budget-stop reasons (session_ended / turn_ended reason for exit 7).
const (
	reasonTokens  = "tokens"
	reasonTimeout = "timeout"
)

// RunConfig is everything Run needs. Log should be the same log the Executor
// writes to (wrap it with NewUILog to show events in a UI).
type RunConfig struct {
	Provider        providers.Provider
	Model           string
	Prompt          string
	System          string
	Exec            *Executor
	Log             EventLog
	UI              UI
	MaxTurns        int
	Budget          *Budget        // nil = no context budget
	SessionMeta     map[string]any // merged into session_started
	MaxOutput       int            // max_tokens per model request; 0 omits it
	ReasoningEffort string         // caps a reasoning model's thinking; "" omits it
	Tokens          *TokenPool     // nil = no token cap
	Compact         *CompactConfig // nil = compaction off (the jas run default)
	WrapUp          bool           // ask for a final answer at the turn or token cap
	LoopStop        bool           // note, then stop, a repeated call or denial streak
	TaintSticky     bool           // see SessionConfig.TaintSticky
	// Timeout is the run's wall-clock cap, the same duration the caller
	// applies to ctx. With WrapUp, the session holds back a reserve of it
	// and sends the wrap-up request once the time left drops below that
	// reserve, instead of being cut off mid-turn with no answer.
	Timeout time.Duration
	// Check, when set, runs after a successful answer (round 1) and after
	// the fix round (round 2), with that round's final reply. Failed on
	// round 1 sends Fix as one more user message on the same session, within
	// the turns left; Failed on round 2 exits ExitUnmet. Abort ends the run
	// at once, in either round. nil = no check (jas run without a check).
	Check func(ctx context.Context, round int, final string) CheckOutcome
	// CheckCmd names the check in the ExitUnmet reason.
	CheckCmd string
	// Resume continues this replayed conversation with ResumeSession; Log
	// must then be the reopened log of the same file.
	Resume *ReplayState
}

// CheckOutcome is what RunConfig.Check reports for one round.
type CheckOutcome struct {
	Fix    string // the fix-round message when Failed
	Failed bool
	Reason string // ExitUnmet reason after round 2; "" means "check failed after the fix round: "+CheckCmd
	Abort  string // non-empty: end now with ExitFailure and this reason
}

// Summary describes a finished run.
type Summary struct {
	Turns int
	Usage providers.Usage
	Final string
	// Messages is the final conversation history, for inspection.
	Messages []providers.Message
}

// Run drives one prompt through a fresh Session: session_started, one Send,
// session_ended. It returns an *ExitError for any non-zero exit code.
func Run(ctx context.Context, c RunConfig) (Summary, error) {
	sc := SessionConfig{
		Provider: c.Provider, Model: c.Model, System: c.System, Exec: c.Exec,
		Log: c.Log, UI: c.UI, MaxTurns: c.MaxTurns, Budget: c.Budget, Meta: c.SessionMeta, MaxOutput: c.MaxOutput, ReasoningEffort: c.ReasoningEffort, Tokens: c.Tokens, Compact: c.Compact, WrapUp: c.WrapUp, Timeout: c.Timeout, LoopStop: c.LoopStop, TaintSticky: c.TaintSticky,
	}
	var sess *Session
	var err error
	if c.Resume != nil {
		sess, err = ResumeSession(sc, *c.Resume)
	} else {
		sess, err = NewSession(sc)
	}
	if err != nil {
		return Summary{}, err
	}
	res, sendErr := sess.Send(ctx, c.Prompt)
	sum := Summary{Turns: res.Turns, Usage: res.Usage, Final: res.Final}
	end := outcome{status: res.Status, code: res.Code, reason: res.Reason}
	if c.Check != nil && res.Code == ExitOK && sendErr == nil {
		var fixed bool
		end, fixed, sendErr = sess.checkRounds(ctx, c, res.Final)
		if fixed {
			sum = Summary{Turns: sess.turns, Usage: sess.usage, Final: end.final}
		}
	}
	closeErr := sess.Close(end.status, end.code)
	sum.Messages = sess.Messages()
	return finish(sum, end.code, end.reason, errors.Join(sendErr, closeErr))
}

// outcome is how a run ends: session_ended's status, code and reason, and
// the fix round's final answer when there was one.
type outcome struct {
	status, reason, final string
	code                  int
}

// checkRounds runs c.Check after a successful Send: on a round-1 failure
// it sends the fix text within the turns left, then checks again. fixed
// reports that the fix round ran (its answer is end.final).
func (s *Session) checkRounds(ctx context.Context, c RunConfig, final string) (end outcome, fixed bool, err error) {
	r1 := c.Check(ctx, 1, final)
	if r1.Abort != "" {
		return s.stopWith(endFailed, ExitFailure, r1.Abort), false, nil
	}
	if !r1.Failed {
		return outcome{status: endOK}, false, nil
	}
	if ctx.Err() != nil { // --timeout or Ctrl-C cut the check off: no fix round
		return s.stopWith(s.ctxEnd(ctx)), false, s.logErr
	}
	left := s.c.MaxTurns - s.turns
	if left <= 0 {
		return s.stopWith(endTurnCap, ExitTurnCap, s.turnCapReason()), false, nil
	}
	s.c.MaxTurns = left
	res, err := s.SendPrompt(ctx, Prompt{Text: r1.Fix, Unvouched: true})
	end = outcome{status: res.Status, code: res.Code, reason: res.Reason, final: res.Final}
	if res.Code != ExitOK || err != nil {
		return end, true, err
	}
	r2 := c.Check(ctx, 2, res.Final)
	if r2.Abort != "" {
		out := s.stopWith(endFailed, ExitFailure, r2.Abort)
		out.final = res.Final
		return out, true, nil
	}
	if !r2.Failed {
		return end, true, nil
	}
	if ctx.Err() != nil { // the check was cut off by --timeout or Ctrl-C
		out := s.stopWith(s.ctxEnd(ctx))
		out.final = res.Final
		return out, true, s.logErr
	}
	reason := r2.Reason
	if reason == "" {
		reason = "check failed after the fix round: " + c.CheckCmd
	}
	out := s.stopWith(endFailed, ExitUnmet, reason)
	out.final = res.Final
	return out, true, nil
}

// stopWith ends the run outside a Send: session_ended reports reason.
func (s *Session) stopWith(status string, code int, reason string) outcome {
	s.reason = reason
	return outcome{status: status, code: code, reason: reason}
}

func textOf(m providers.Message) string {
	var b strings.Builder
	for _, blk := range m.Content {
		if blk.Type == providers.BlockText {
			b.WriteString(blk.Text)
		}
	}
	return b.String()
}

// classify maps an Executor error to a session status and exit code.
func classify(err error) (string, int) {
	var ee *ExitError
	switch {
	case errors.Is(err, context.Canceled):
		return endInterrupted, ExitInterrupted
	case errors.As(err, &ee):
		if ee.Code == ExitApprovalNeeded {
			return endApprovalNeeded, ee.Code
		}
		return endFailed, ee.Code
	default:
		return endFailed, ExitFailure
	}
}

// finish converts a non-zero code to an *ExitError. A log failure turns an
// otherwise clean run into exit 1; for other codes it is joined to the
// returned error so errors.Is finds it.
func finish(sum Summary, code int, reason string, logErr error) (Summary, error) {
	if code == ExitOK && logErr != nil {
		code, reason = ExitFailure, "event log failure"
	}
	if code == ExitOK {
		return sum, nil
	}
	ee := &ExitError{Code: code, Reason: reason}
	if logErr != nil {
		return sum, errors.Join(ee, logErr)
	}
	return sum, ee
}
