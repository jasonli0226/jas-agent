package main

import (
	"time"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/scenario"
	"github.com/jasonli0226/jas-agent/settings"
)

const (
	bootstrapMaxTokens = 200_000
	bootstrapTimeout   = 10 * time.Minute
	bootstrapMaxTurns  = 30

	agentsNone = "none"
)

// Fallback reasons: why the stage-1 draft was used instead of a study.
const (
	fallbackNoLLM    = "no_llm"
	fallbackDryRun   = "dry_run"
	fallbackNoModel  = "no_model"
	fallbackBudget   = "budget"
	fallbackTimeout  = "timeout"
	fallbackTurnCap  = "turn_cap"
	fallbackNoAnswer = "no_answer"
	fallbackInvalid  = "invalid_answer"
	fallbackProvider = "provider_error"
)

// bootstrapLog is the run's own session log. A log that cannot be opened
// does not stop the run: events then go to a no-op log.
type bootstrapLog struct {
	events core.EventLog
	root   string
}

// openBootstrapLog opens ~/.jas/sessions/<id>/events.jsonl. The id is ""
// when the log could not be opened, and for a dry run, which promises to
// write nothing.
func openBootstrapLog(e *env, root string, dryRun bool) (*bootstrapLog, string) {
	if dryRun {
		return &bootstrapLog{events: nopEventLog{}, root: root}, ""
	}
	id := core.NewSessionID(time.Now().UTC())
	l, err := core.OpenEventLog(dreamLogPath(e.home, id), nil, e.red.Redact)
	if err != nil {
		e.warn("bootstrap: session log not written: " + err.Error())
		return &bootstrapLog{events: nopEventLog{}, root: root}, ""
	}
	return &bootstrapLog{events: l, root: root}, id
}

// meta is session_started's meta. The bootstrap key keeps the session out
// of listing and resume.
func (l *bootstrapLog) meta(e *env) map[string]any {
	meta := e.sessionMeta(e.cfg.Model)
	meta["bootstrap"] = map[string]any{"root": l.root}
	return meta
}

// noStudy logs the session of a run that calls no model: started, then
// ended ok.
func (l *bootstrapLog) noStudy(e *env) error {
	s, err := core.NewSession(core.SessionConfig{Model: e.cfg.Model, Log: l.events, Meta: l.meta(e)})
	if err != nil {
		return err
	}
	return s.Close("ok", core.ExitOK)
}

// result appends bootstrap_result, the log's last event.
func (l *bootstrapLog) result(data map[string]any) error {
	return l.events.AppendSync(core.EvBootstrapResult, data)
}

func (l *bootstrapLog) close() error { return l.events.Close() }

type nopEventLog struct{}

func (nopEventLog) Append(string, any) error             { return nil }
func (nopEventLog) AppendID(string, any) (string, error) { return "", nil }
func (nopEventLog) AppendSync(string, any) error         { return nil }
func (nopEventLog) Sync() error                          { return nil }
func (nopEventLog) Close() error                         { return nil }

// modelUsable reports whether a model, its endpoint and, for a provider
// that needs one, a key resolved.
func modelUsable(e *env) bool {
	return e.cfg.Model != "" && e.cfg.BaseURL != "" && (e.key != "" || !settings.KeyRequired(e.cfg.Provider))
}

// decideStudy is the fallback reason for a run that skips the study, or ""
// for one that studies.
func decideStudy(ba bootstrapArgs, e *env) string {
	switch {
	case ba.noLLM:
		return fallbackNoLLM
	case ba.dryRun:
		return fallbackDryRun
	case !modelUsable(e):
		return fallbackNoModel
	}
	return ""
}

func bootstrapResultEvent(rep bootstrapReport, d scenario.Draft, agentsOutcome string) map[string]any {
	fields := []string{}
	for _, k := range bootstrapFieldOrder {
		if _, ok := rep.Fields[k]; ok {
			fields = append(fields, k)
		}
	}
	return map[string]any{
		"types": pickNames(rep.Types), "stacks": pickNames(rep.Stacks), "fields": fields,
		"path": rep.Path, "wrote_draft_file": rep.WroteDraftFile, "dry_run": rep.DryRun,
		"llm_used": rep.LLMUsed, "fallback_reason": rep.FallbackReason,
		"model_added": modelAddedCount(d), "agents_md": agentsOutcome,
	}
}

func pickNames(ps []evidenced) []string {
	out := make([]string, 0, len(ps))
	for _, p := range ps {
		out = append(out, p.Name)
	}
	return out
}

// modelAddedCount is the number of values the draft renders with a
// "# model:" comment.
func modelAddedCount(d scenario.Draft) int {
	n := 0
	count := func(model bool) {
		if model {
			n++
		}
	}
	for _, p := range d.Types {
		count(p.Model)
	}
	for _, p := range d.Stacks {
		count(p.Model)
	}
	if d.Check.Value != "" {
		count(d.Check.Model)
	}
	for _, x := range d.EditCheck {
		count(x.Model)
	}
	for _, x := range d.Protect {
		count(x.Model)
	}
	for _, x := range d.Generated {
		count(x.Model)
	}
	for _, x := range d.Tools {
		count(x.Model)
	}
	return n
}
