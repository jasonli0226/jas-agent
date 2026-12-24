package core

import "context"

// VerdictClass is a guard's judgment of one untrusted result.
type VerdictClass string

const (
	VerdictClean       VerdictClass = "clean"
	VerdictUnsure      VerdictClass = "unsure"
	VerdictFlagged     VerdictClass = "flagged"
	VerdictUnavailable VerdictClass = "unavailable"
)

// Reason codes written to the event log.
const (
	ReasonGuardClean       = "guard_clean"
	ReasonGuardUnsure      = "guard_unsure"
	ReasonGuardFlagged     = "guard_flagged"
	ReasonGuardUnavailable = "guard_unavailable"
	ReasonHumanGranted     = "human_granted"
	ReasonHumanDenied      = "human_denied"
	ReasonNoReviewer       = "no_reviewer"
)

// Sources of a decision or verdict.
const (
	SourceHuman         = "human"
	SourceGuard         = "guard"
	SourceGuardFallback = "guard_fallback"
)

// GuardUsage is what one guard call cost. It is not counted toward session
// budgets.
type GuardUsage struct {
	InputTokens int     `json:"input_tokens"`
	Cost        float64 `json:"cost"`
}

// Verdict is a guard's answer for one untrusted result.
type Verdict struct {
	Class     VerdictClass
	Scores    map[string]float64
	Reason    string
	Model     string // resolved id
	Source    string // SourceGuard or SourceGuardFallback
	Truncated bool
	Err       string // redacted cause when Class is VerdictUnavailable
	Usage     GuardUsage
}

// UntrustedHead is the start of untrusted text the session read.
type UntrustedHead struct {
	Source, Host string
	Text         string // already redacted
}

// UntrustedAction is a proposed tool call made after the session read
// untrusted text.
type UntrustedAction struct {
	Tool    string
	Args    string // redacted rendering of the call's arguments
	Task    string // redacted: current prompt plus steering since it
	Heads   []UntrustedHead
	Verdict *Verdict // nil until checked
}

// Guard classifies untrusted results, and calls proposed after reading them,
// before a human or the model acts on them.
type Guard interface {
	// Check returns a non-nil error only when ctx is done; every other
	// failure is a VerdictUnavailable verdict.
	Check(ctx context.Context, r UntrustedResult) (Verdict, error)
	// CheckAction has the same contract as Check.
	CheckAction(ctx context.Context, a UntrustedAction) (Verdict, error)
}

func (c VerdictClass) reason() string {
	switch c {
	case VerdictClean:
		return ReasonGuardClean
	case VerdictUnsure:
		return ReasonGuardUnsure
	case VerdictFlagged:
		return ReasonGuardFlagged
	}
	return ReasonGuardUnavailable
}

// Stages of a guard check: the untrusted result itself, or a call proposed
// after reading one.
const (
	stageResult = "result"
	stageAction = "action"
)

func (v Verdict) eventData(callID, tool, stage string) map[string]any {
	scores := v.Scores
	if scores == nil {
		scores = map[string]float64{}
	}
	d := map[string]any{
		"call_id": callID, "tool": tool, "stage": stage, "class": string(v.Class), "reason": v.Class.reason(),
		"scores": scores, "guard_model": v.Model, "source": v.Source, "usage": v.Usage,
	}
	if v.Truncated {
		d["truncated"] = true
	}
	if v.Err != "" {
		d["error"] = v.Err
	}
	return d
}
