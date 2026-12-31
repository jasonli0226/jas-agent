package core

import (
	"context"
	"encoding/json"
)

// ActionReviewer is an optional Gate extension, asked about a guarded call
// that would run unasked after the session read untrusted content. It is
// called for every verdict, clean included; a.Verdict is set. Unavailable
// runs the call only when the verdict is clean.
type ActionReviewer interface {
	ReviewAction(ctx context.Context, t Tool, args json.RawMessage, a UntrustedAction) (Decision, error)
}

func guardedTool(name string) bool {
	switch name {
	case "shell", TaskShellTool, "project", "write", "edit", "web_fetch", "web_search", TaskResearchTool, SubagentTool:
		return true
	}
	return false
}

// actionEligible reports whether s must be scored before it runs. The caller
// checks that the call would run unasked.
func (r *run) actionEligible(s *slot) bool {
	return r.e.GuardActions && r.e.Guard != nil && r.tainted && guardedTool(s.call.Name)
}

// checkAction scores s with the guard and offers it to the gate's
// ActionReviewer. It returns false when s is settled (denied, cancelled or
// failed); the caller then reports it without running it. With no human
// answer only a clean verdict runs: failing open would let an injection act
// exactly when nobody can look at it. A denial never stops the turn.
func (r *run) checkAction(ctx context.Context, s *slot) bool {
	a := UntrustedAction{
		Tool: s.call.Name, Args: r.e.redact(actionArgs(s.call.Name, s.call.Input)),
		Task: r.task, Heads: r.heads,
	}
	v, err := r.e.Guard.CheckAction(ctx, a)
	if err != nil {
		s.settle(Result{Output: cancelledOutput, IsError: true}, statusCancelled)
		return false
	}
	a.Verdict = &v
	r.noteLogErr(r.e.Log.Append(EvGuardChecked, v.eventData(s.call.ToolUseID, s.call.Name, stageAction)))
	d := Unavailable
	if rv, ok := r.e.Gate.(ActionReviewer); ok {
		if d, err = rv.ReviewAction(ctx, s.tool, s.call.Input, a); err != nil {
			if ctx.Err() != nil {
				s.settle(Result{Output: cancelledOutput, IsError: true}, statusCancelled)
			} else {
				s.settle(Result{Output: "approval failed: " + err.Error(), IsError: true}, statusError)
			}
			return false
		}
	}
	switch {
	case d == AutoGranted:
		return true
	case d == Granted:
		r.logApproval(s, stageAction, d, SourceHuman, ReasonHumanGranted)
		return true
	case d == Denied:
		r.logApproval(s, stageAction, d, SourceHuman, ReasonHumanDenied)
		s.settle(Result{Output: "denied: the user did not approve this call", IsError: true}, statusDenied)
		return false
	case v.Class == VerdictClean:
		return true
	}
	r.e.guardDenials.Add(1)
	r.logApproval(s, stageAction, Denied, SourceGuard, ReasonNoReviewer)
	s.settle(Result{Output: "denied: the guard rated this call " + string(v.Class) + " and no one could review it", IsError: true}, statusDenied)
	return false
}

// actionArgs renders a call's arguments for the guard, unredacted. Arguments
// that do not parse are shown raw rather than skipping the check. Write and
// edit content goes whole: the guard prompt marks a call too big to send as
// cut, which is never clean, while a quiet head would hide the tail.
func actionArgs(tool string, args json.RawMessage) string {
	var a struct {
		Command    string `json:"command"`
		Path       string `json:"path"`
		Content    string `json:"content"`
		NewString  string `json:"new_string"`
		URL        string `json:"url"`
		Query      string `json:"query"`
		Prompt     string `json:"prompt"`
		Mode       string `json:"mode"`
		Profile    string `json:"profile"`
		Background *bool  `json:"background"`
	}
	if json.Unmarshal(args, &a) != nil {
		return string(args)
	}
	switch tool {
	case "shell":
		return a.Command
	case "write":
		return "path: " + a.Path + "\ncontent:\n" + a.Content
	case "edit":
		return "path: " + a.Path + "\nreplacement:\n" + a.NewString
	case "web_fetch":
		return a.URL
	case "web_search":
		return a.Query
	case TaskResearchTool:
		return a.Prompt
	case SubagentTool:
		mode := a.Mode
		if mode == "" {
			mode = "read_only"
		}
		bg := "false"
		if a.Background != nil && *a.Background {
			bg = "true"
		}
		out := "mode: " + mode + "\nbackground: " + bg
		if a.Profile != "" {
			out += "\nprofile: " + a.Profile
		}
		return out + "\nprompt:\n" + a.Prompt
	}
	return string(args)
}
