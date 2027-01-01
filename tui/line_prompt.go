package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

const maskMax = 32 // most dots a masked value draws

// linePrompt is a question answered on one line in place of the input box.
// Its value lives only here: an API key must never reach the composer, the
// input history or a notice. While it is open no other prompt takes the
// input, so a key typed without echo cannot end up in an approval.
type linePrompt struct {
	title  string
	hint   string // a dim line under the title
	masked bool
	value  []rune
	err    string // shown until the next key
	// onEnter gets the trimmed value. With an errText the prompt stays open,
	// value kept; else it is closed and next runs.
	onEnter func(value string) (next tea.Cmd, errText string)
}

func (m *Model) openLine(p *linePrompt) { m.line = p }

// onLineKey feeds a key to the open line prompt.
func (m *Model) onLineKey(msg tea.KeyPressMsg) tea.Cmd {
	p := m.line
	p.err = ""
	switch msg.String() {
	case "enter":
		return m.submitLine()
	case "esc", "ctrl+c":
		p.wipe()
		m.line = nil
		return m.openPrompts()
	case "ctrl+u":
		p.wipe()
	case "backspace":
		if n := len(p.value); n > 0 {
			p.value = p.value[:n-1]
		}
	default:
		p.value = append(p.value, []rune(msg.Text)...)
	}
	return nil
}

func (m *Model) submitLine() tea.Cmd {
	p := m.line
	m.line = nil // onEnter may open the next prompt
	next, errText := p.onEnter(strings.TrimSpace(string(p.value)))
	if errText != "" {
		p.err = errText
		m.line = p
		return next
	}
	p.wipe()
	return tea.Batch(next, m.openPrompts())
}

// paste appends pasted text without the line break a copied key often has.
func (p *linePrompt) paste(s string) {
	p.err = ""
	p.value = append(p.value, []rune(strings.TrimSpace(s))...)
}

func (p *linePrompt) wipe() {
	clear(p.value)
	p.value = nil
}

func (m *Model) lineView() string {
	p := m.line
	shown := string(p.value)
	if p.masked {
		shown = strings.Repeat("•", min(len(p.value), maskMax))
	} else {
		// Show the end being typed when the line is too long.
		shown = ansi.TruncateLeft(m.clean(shown), max(ansi.StringWidth(shown)-m.width+4, 0), "…")
	}
	view := boldStyle.Render(ansi.Wrap(m.clean(p.title), m.width, ""))
	if p.hint != "" {
		view += "\n" + dimStyle.Render(m.clean(p.hint))
	}
	view += "\n› " + shown + "▏"
	if p.err != "" {
		view += "\n" + errStyle.Render(ansi.Wrap(m.clean(p.err), m.width, ""))
	}
	return view
}
