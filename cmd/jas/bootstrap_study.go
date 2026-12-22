package main

import (
	"context"
	"errors"
	"os"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/scenario"
	"github.com/jasonli0226/jas-agent/settings"
)

// studyResult is what a study left: the refined draft when Used, otherwise
// the stage-1 draft and the fallback reason.
type studyResult struct {
	Draft       scenario.Draft
	Agents      *scenario.AgentsDraft
	Notes       []string
	Used        bool
	Reason      string
	Tokens      int
	ProviderErr string // redacted
}

// bootstrapSetup builds the run's env and returns the fallback reason, or ""
// when the study runs. Only a run that will call the model goes through
// prepare: it alone may show the trust prompt or the untrusted warning.
func bootstrapSetup(ctx context.Context, ba bootstrapArgs, root string) (*env, string, error) {
	flags := map[string]string{}
	probe, err := probeNoModel(ctx, flags, root)
	if err != nil {
		return nil, "", err
	}
	reason := decideStudy(ba, probe)
	if reason == "" && !keyResolves(probe) {
		reason = fallbackNoModel
	}
	if reason != "" {
		e, err := prepareNoModel(ctx, flags, root)
		return e, reason, err
	}
	e, err := prepareTrust(ctx, flags, ba.trust, ba.json)
	if err == nil {
		return e, "", nil
	}
	if ctx.Err() != nil {
		return nil, "", errInterrupted()
	}
	// The probe sees only the global and profile layers; a key or setting the
	// trusted project config adds can still fail here.
	e, nerr := prepareNoModel(ctx, flags, root)
	if nerr != nil {
		return nil, "", nerr
	}
	e.warn("bootstrap: model setup failed, drafting without the model: " + err.Error())
	return e, fallbackNoModel, nil
}

// keyResolves reports whether a full setup would find the key: a keyless
// probe leaves e.key empty both for a keyless provider and for an auth.json
// entry naming an unset variable.
func keyResolves(e *env) bool {
	_, _, err := settings.ResolveKey(e.cfg.Provider, os.Getenv, e.auth)
	return err == nil
}

// runStudy runs the read-only study session refining base. Every ending
// but an interrupt is a studyResult; an interrupt is an exit 130 error.
func runStudy(ctx context.Context, e *env, base scenario.Result, ba bootstrapArgs, log *bootstrapLog) (studyResult, error) {
	runCtx, cancel := context.WithTimeout(ctx, ba.timeout)
	defer cancel()
	var ui core.UI = core.NewQuietUI()
	if !ba.json && e.interactive { // progress on the terminal only
		ui = core.NewPrinter(os.Stderr, false)
	}
	ui = core.NewRedactingUI(ui, e.red.Redact)
	events := core.NewUILog(log.events, ui)

	policy := core.ExecPolicy{Root: e.root, Deny: sessionDenyPatterns(e.home, e.staleDenies), MaxOutput: e.cfg.MaxToolOutput, RedactSkip: e.cfg.RedactSkipPaths, Stamps: core.NewFileStamps()}
	study := scenario.NewStudy(base, policy)
	exec := &core.Executor{
		Reg: core.NewRegistry(study.Tools()...), Policy: policy,
		Log: events, Filter: e.red.Filter, Redact: e.red.Redact, Done: study.Done,
	}
	pool := rootPool("bootstrap", ba.maxTokens, e.cfg)
	_, err := core.Run(runCtx, core.RunConfig{
		Provider: e.provider, Model: e.cfg.Model,
		System: core.BuildSystem(scenario.StudySystem(), e.pc.instructions, e.today), Prompt: study.Kickoff(),
		Exec: exec, Log: events, UI: ui, MaxTurns: bootstrapMaxTurns, Budget: e.budget(e.cfg.Model),
		SessionMeta: log.meta(e), MaxOutput: e.cfg.MaxOutputTokens, ReasoningEffort: e.cfg.ReasoningEffort, Tokens: pool,
	})
	return studyOutcome(ctx, runCtx, err, study, pool.Used(), e.red.Redact, e.cfg.Model)
}

// studyOutcome maps how core.Run ended to a studyResult. ctx is the
// command's context: once it is cancelled the run is an interrupt, even when
// an accepted submit had already ended the turn ok.
func studyOutcome(ctx, runCtx context.Context, err error, study *scenario.Study, tokens int, redact func(string) string, model string) (studyResult, error) {
	var ee *core.ExitError
	errors.As(err, &ee)
	if ctx.Err() != nil || (ee != nil && ee.Code == core.ExitInterrupted) {
		return studyResult{}, errInterrupted()
	}
	d, agents, notes, accepted, submits := study.Outcome()
	r := studyResult{Draft: d, Tokens: tokens}
	if accepted {
		r.Draft.RefinedBy = model
		r.Agents, r.Notes, r.Used = agents, notes, true
		return r, nil
	}
	switch {
	case submits >= scenario.MaxSubmits:
		r.Reason = fallbackInvalid
	case err == nil:
		r.Reason = fallbackNoAnswer
	case ee != nil && ee.Code == core.ExitBudget && errors.Is(runCtx.Err(), context.DeadlineExceeded):
		r.Reason = fallbackTimeout
	case ee != nil && (ee.Code == core.ExitBudget || ee.Code == core.ExitContextFull || ee.Code == core.ExitOutputCap):
		r.Reason = fallbackBudget
	case ee != nil && ee.Code == core.ExitTurnCap:
		r.Reason = fallbackTurnCap
	default:
		r.Reason, r.ProviderErr = fallbackProvider, redact(err.Error())
	}
	return r, nil
}
