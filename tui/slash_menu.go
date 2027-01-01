package tui

import (
	"maps"
	"slices"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
)

const helpText = `commands
  /help                  this list
  /new                   start a fresh conversation with skills and context reloaded; clears the screen and scrollback (model, thinking, approval level and grants are kept)
  /model [name]          switch model; bare /model opens a picker
  /provider [name]       add a provider or change its key, then pick one of its models
  /name [title]          name this session (shown in /resume); bare /name shows it
  /resume                continue a recent session in this project (grants and level reset)
  /compact [focus]       summarize older messages to free context; focus steers the summary
  /reload                reload AGENTS.md, skills and project context into this session
  /profile [name]        switch profile (skills, AGENTS.md, settings); /profile new <name> creates one
  /memory                show memory dirs and index size
  /check                 run the scenario check (.jas/scenario.yaml check:)
  /bg <prompt>           start a background read-only subagent (reports back)
  /bg ! <command>        run a shell command as a background task (also /tasks)
  /tasks [n | steer n <text> | stop n]
                         list tasks/subagents, show live activity or output, steer or stop one
  /settings              open settings picker (enums get a value picker)
  /settings <key> [val]  show or set a setting (default write: global;
                         --global, --in-profile (the active profile), --project or --local picks the file)
  /settings unset <key>  remove a setting from global (or --in-profile/--project/--local)
  /session               session file, tokens used, context use
  /thinking              show or hide thinking
  /approve [level]       approval level: never | shell | mutating
  /allowed               list and remove always grants
  /copy                  copy the last reply to the clipboard
  /skill:<name> [text]   run a skill
  /quit                  save the session and quit
an always grant on a shell command covers any arguments to the first two words
  (always on "go test ./core" also allows "go test ./...");
  shells, interpreters, sudo/env/xargs-style wrappers, find and rm never get one
keys
  Enter send or steer · Alt+Enter, Shift+Enter or Ctrl+J newline · Esc stop the run
  Up/Down recall earlier input (from the first or last line of the input)
  Ctrl-L clear the screen (keep session)
  Ctrl-Q while a reply runs: queue a follow-up, sent when the run ends
  Alt-Up pull queued messages back into the input
  Ctrl-O expand or collapse the latest tool output
  Ctrl-T open or close the inline tasks & subagents inspector (↑↓ select · Enter inspect · Tab switch · s steer · x stop)
  Ctrl-C clear the input; on an empty box stop a running ! command, else twice quits
  !cmd run a shell command; its output goes with your next message · !!cmd keeps it local
  in the / menu: Up/Down move · Tab or Enter complete · Esc hide
  in a picker: type to filter · Up/Down move · Enter choose · Esc or Ctrl+C cancel
  in the /model and /profile pickers: Ctrl+S also sets the default for new sessions
full manual: docs/manual.md in the jas repo, or ask jas ("how do I …?")`

// commandNames returns every command and skill:<name> entry, sorted.
func (m *Model) commandNames() []string {
	names := slices.Collect(maps.Keys(commands))
	for _, s := range m.b.SkillNames() {
		names = append(names, "skill:"+m.clean(s)) // redacted, then sanitized, like every shown text
	}
	slices.Sort(names)
	return names
}

// commandDesc is the short note the / menu shows beside each command.
var commandDesc = map[string]string{
	"help":     "list commands and keys",
	"quit":     "save the session and quit",
	"new":      "start a fresh conversation",
	"model":    "switch model",
	"provider": "add a provider or change its key",
	"name":     "name this session",
	"thinking": "show or hide thinking",
	"approve":  "set the approval level",
	"allowed":  "list and remove always grants",
	"session":  "session file, tokens and context use",
	"cost":     "token breakdown: cached, cache write, reasoning",
	"copy":     "copy the last reply",
	"resume":   "continue a recent session",
	"compact":  "summarize older messages",
	"reload":   "reload AGENTS.md and skills",
	"profile":  "switch profile",
	"settings": "open settings picker",
	"memory":   "show memory dirs and index size",
	"check":    "run the project check",
	"bg":       "start a background subagent or shell job",
	"tasks":    "list, show, steer or stop tasks",
}

// slashMenu is the / menu for the input: open while the input is a / name
// with no argument yet, unless Esc dismissed it at this exact text. Its
// cursor survives only while the input stays the same.
func (m *Model) slashMenu() *picker {
	v := m.input.Value()
	if !strings.HasPrefix(v, "/") || strings.IndexFunc(v, unicode.IsSpace) >= 0 ||
		m.approval != nil || m.picker != nil || m.line != nil || v == m.slashHidden {
		return nil
	}
	var items []pickItem
	for _, n := range m.commandNames() {
		desc, ok := commandDesc[n]
		if !ok {
			desc = "run a skill"
		}
		items = append(items, pickItem{label: n, value: n, desc: desc})
	}
	p := &picker{mark: "/", items: items, filter: v[1:], hint: true}
	if m.slashFor == v {
		p.cursor = min(m.slashCursor, len(p.visible())-1)
	}
	return p
}

// onSlashKey handles the keys the open / menu owns and reports whether it
// took the key. Enter on a full command name submits it as typed; on a
// partial one it completes the highlighted name, as Tab does.
func (m *Model) onSlashKey(menu *picker, msg tea.KeyPressMsg) bool {
	v := m.input.Value()
	vis := menu.visible()
	switch msg.String() {
	case "up", "down":
		menu.key(msg)
		m.slashFor, m.slashCursor = v, menu.cursor
		return true
	case "esc":
		m.slashHidden = v
		return true
	case "enter":
		if slices.Contains(m.commandNames(), strings.TrimPrefix(v, "/")) {
			return false
		}
		fallthrough
	case "tab":
		if len(vis) == 0 {
			return msg.String() == "tab"
		}
		m.input.SetValue("/" + vis[menu.cursor].value + " ")
		return true
	}
	return false
}
