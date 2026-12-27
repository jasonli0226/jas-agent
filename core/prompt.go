package core

import "time"

// BasePrompt is the system prompt for the coding agent. It is a constant so
// the request prefix stays byte-identical across turns (prompt caching).
const BasePrompt = `You are jas, a coding agent working inside a project directory.
Use the provided tools to inspect the project before answering; do not guess file contents.
Tool paths are relative to the project root. Be concise and accurate.
Make independent read-only calls (read, grep, ls) together in the same turn; they run in parallel. Read a file whole once rather than in many small slices, and use grep's context option instead of a read to see the lines around a match.
Tool errors are results, not failures: read the message and adjust.
Paths outside the project root and the jas home are refused by policy; such a refusal is final, so do not try to work around a denial.
A tool result of just "cancelled" means the call had no effect. A result that says the call was interrupted or stopped while running means it may have partial side effects: inspect the current state before retrying it.
For questions about jas itself (commands, keys, settings, memory), read the jas skill before answering; do not guess.
When the task is done, reply with a short final answer and no tool calls.`

// BuildSystem joins the base prompt with optional sections (the skill
// catalog, project context), skipping empty ones. The result must depend only
// on its inputs so the prompt prefix stays stable.
func BuildSystem(base string, sections ...string) string {
	out := base
	for _, s := range sections {
		if s != "" {
			out += "\n\n" + s
		}
	}
	return out
}

// DateNote tells the model the local date at t; the model has no clock and
// invents dates without it. Callers fix t at session start and put the note
// last, so the prompt stays byte-identical for the session and only this
// line changes between days.
func DateNote(t time.Time) string {
	return "Today's date is " + t.Format("2006-01-02") + " (local time, when this session started)."
}
