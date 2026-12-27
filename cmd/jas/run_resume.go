package main

import (
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/providers"
	"github.com/jasonli0226/jas-agent/receipt"
)

const resumeNudge = "Continue the task from where it stopped. If a tool call shows as interrupted or cancelled, inspect the current state before retrying it."

// runKind marks a jas run log on session_started; only such logs resume
// headlessly, since a chat log can hold ! output and task results that
// jas run has no way to deliver.
const runKind = "run"

const latestRef = "latest"

// resumed is a jas run session reopened for --resume.
type resumed struct {
	path  string
	log   core.EventLog // held from before the replay, so no other jas appends in between
	st    core.ReplayState
	drift map[string]any // session_resumed's drift object, nil when nothing changed
}

// openResume reopens and replays the session ref names, refusing any
// continuation that would not be the same job in the same place. Every
// refusal is a usage error, before a provider call.
func (e *env) openResume(ra runArgs, tee io.Writer) (*resumed, error) {
	path, err := e.resolveResume(ra.resume)
	if err != nil {
		return nil, usageErr("--resume: %v", err)
	}
	id := filepath.Base(filepath.Dir(path))
	log, err := core.OpenEventLog(path, tee, e.red.Redact)
	if errors.Is(err, core.ErrSessionLocked) {
		return nil, usageErr("session %s is open in another jas process", id)
	}
	if err != nil {
		return nil, usageErr("--resume: %v", err)
	}
	r, err := e.checkResume(ra, id, path)
	if err != nil {
		return nil, errors.Join(err, log.Close())
	}
	r.log = log
	return r, nil
}

// resolveResume turns a --resume ref into a log path. latest is this
// project's newest jas run log rather than receipt's newest log of any
// kind: a chat left open or another project's run is usually newer.
func (e *env) resolveResume(ref string) (string, error) {
	if ref != latestRef {
		return receipt.Resolve(e.home, ref)
	}
	dir := filepath.Join(e.home, sessionsDir)
	infos, err := core.ListSessions(dir, e.root, 0)
	if err != nil {
		return "", err
	}
	for _, i := range infos {
		if i.Kind == runKind && i.Side == "" {
			return i.Path, nil
		}
	}
	return "", fmt.Errorf("no jas run session for %s under %s", e.root, dir)
}

func (e *env) checkResume(ra runArgs, id, path string) (*resumed, error) {
	st, err := core.Replay(path)
	if err != nil {
		return nil, usageErr("session %s: %v", id, err)
	}
	switch {
	case st.Side != "":
		return nil, usageErr("session %s is a jas %s session and cannot be resumed", id, st.Side)
	case st.Kind != runKind:
		return nil, usageErr("session %s is not a jas run session; reopen it in the chat with jas --continue or /resume", id)
	case st.Root == "" || canonPath(st.Root) != canonPath(e.root):
		return nil, usageErr("session %s belongs to %s; run jas from that directory", id, st.Root)
	}
	var scenHash string
	if e.scenario != nil {
		scenHash = e.scenario.Hash
	}
	drift := resumeDrift(st, e.profHash, scenHash)
	if drift != nil && !ra.allowDrift {
		for _, k := range []struct{ key, name string }{{"profile_hash", "profile"}, {"scenario_hash", "scenario"}} {
			if d, ok := drift[k.key].(map[string]any); ok {
				return nil, usageErr("session %s was recorded with a different %s (%s → %s); pass --allow-drift to continue anyway",
					id, k.name, orNone(d["from"].(string)), orNone(d["to"].(string)))
			}
		}
	}
	return &resumed{path: path, st: st, drift: drift}, nil
}

// resumeDrift is the session_resumed drift object for the hashes that
// differ from the recorded ones, or nil.
func resumeDrift(st core.ReplayState, profHash, scenHash string) map[string]any {
	drift := map[string]any{}
	if st.ProfileHash != profHash {
		drift["profile_hash"] = map[string]any{"from": st.ProfileHash, "to": profHash}
	}
	if st.ScenarioHash != scenHash {
		drift["scenario_hash"] = map[string]any{"from": st.ScenarioHash, "to": scenHash}
	}
	if len(drift) == 0 {
		return nil
	}
	return drift
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}

// canonPath resolves symlinks and makes p absolute, so the same directory
// compares equal however it was reached.
func canonPath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		p = r
	}
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	return filepath.Clean(p)
}

// resumeModel is the model a resumed run continues on: an explicit --model
// wins, else the recorded one when it ran on the same endpoint.
func (e *env) resumeModel(ra runArgs, st core.ReplayState) string {
	if _, ok := ra.flags["model"]; ok {
		return e.cfg.Model
	}
	model, notice := core.ResumeModel(st, e.cfg.BaseURL, e.cfg.Model)
	if notice != "" {
		e.warn(notice)
	}
	return model
}

// resumeTitle is the session record's title for a resumed run. A task-less
// resume of an unnamed run falls back to the run's original task, which is
// what its first record was titled with.
func resumeTitle(st core.ReplayState, prompt string) string {
	if st.Title != "" {
		return st.Title
	}
	if prompt != "" {
		return prompt
	}
	for _, m := range st.Messages {
		if m.Role != providers.RoleUser {
			continue
		}
		var parts []string
		for _, b := range m.Content {
			if b.Type == providers.BlockText {
				parts = append(parts, b.Text)
			}
		}
		return strings.Join(strings.Fields(strings.Join(parts, " ")), " ")
	}
	return ""
}
