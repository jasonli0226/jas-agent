package tui

import (
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

const pickerRows = 10 // most rows a picker shows at once

// pickItem is one picker entry: label is shown and filtered on, value is
// what choosing it returns, and desc is an optional dim note after the label.
type pickItem struct {
	label, value, desc string
	hint               string // shown under the rows while highlighted; desc stays on the row
	filterOnly         bool   // shown only while the filter is non-empty
	always             bool   // shown under any filter: first without one, else after the matches
}

// picker is a filterable list shown in place of the input box. Typing filters
// by case-insensitive substring, labels starting with the filter first; Up
// and Down move, Enter chooses, Esc cancels.
type picker struct {
	title      string
	mark       string // drawn before every label, not filtered on
	items      []pickItem
	filter     string
	cursor     int                  // index into visible()
	canDefault bool                 // Ctrl+S also offers the choice as a default
	onDefault  func(string) tea.Cmd // what Ctrl+S runs on the highlighted value
	only       string               // label prefix every shown item has; "" shows all
	pending    int                  // lists still loading
	empty      string               // shown with no filter and no items; "" is "no matches"
	hint       bool                 // show the selected item's desc on a line under the rows
}

type pickResult int

const (
	pickOpen pickResult = iota
	pickChosen
	pickCancelled
	pickSetDefault // Ctrl+S on a canDefault picker: choose and store as default
)

// visible returns the items matching the filter, prefix matches first.
func (p *picker) visible() []pickItem {
	f := strings.ToLower(p.filter)
	var prefix, inner, always []pickItem
	for _, it := range p.items {
		if it.always {
			always = append(always, it)
			continue
		}
		if !strings.HasPrefix(it.label, p.only) {
			continue
		}
		if it.filterOnly && f == "" {
			continue
		}
		switch l := strings.ToLower(it.label); {
		case strings.HasPrefix(l, f):
			prefix = append(prefix, it)
		case strings.Contains(l, f):
			inner = append(inner, it)
		}
	}
	if f == "" {
		return slices.Concat(always, prefix, inner)
	}
	return slices.Concat(prefix, inner, always)
}

// awaits reports whether provider's list can add rows this picker shows.
func (p *picker) awaits(provider string) bool {
	return p.only == "" || p.only == provider+"/"
}

// add merges items the picker does not have yet and re-sorts it by label,
// keeping the filter and the highlighted item: results arrive while the owner
// is typing or about to press Enter.
func (p *picker) add(items []pickItem) {
	highlighted, had := "", false
	if vis := p.visible(); p.cursor < len(vis) {
		highlighted, had = vis[p.cursor].value, true
	}
	seen := make(map[string]bool, len(p.items)+len(items))
	merged := make([]pickItem, 0, len(p.items)+len(items))
	for _, it := range slices.Concat(p.items, items) {
		if !seen[it.value] {
			seen[it.value] = true
			merged = append(merged, it)
		}
	}
	slices.SortStableFunc(merged, func(a, b pickItem) int { return strings.Compare(a.label, b.label) })
	p.items = merged
	if had {
		p.cursor = max(slices.IndexFunc(p.visible(), func(it pickItem) bool { return it.value == highlighted }), 0)
	}
}

// key handles a key press; with pickChosen the value is the chosen item's,
// with pickSetDefault (Ctrl+S) it is the highlighted item's, to also store
// as a default.
func (p *picker) key(msg tea.KeyPressMsg) (pickResult, string) {
	switch msg.String() {
	case "enter":
		if vis := p.visible(); p.cursor < len(vis) {
			return pickChosen, vis[p.cursor].value
		}
	case "ctrl+s":
		if vis := p.visible(); p.canDefault && p.cursor < len(vis) {
			return pickSetDefault, vis[p.cursor].value
		}
	case "esc", "ctrl+c":
		return pickCancelled, ""
	case "up":
		p.cursor = max(p.cursor-1, 0)
	case "down":
		p.cursor = max(min(p.cursor+1, len(p.visible())-1), 0)
	case "backspace":
		if r := []rune(p.filter); len(r) > 0 {
			p.filter, p.cursor = string(r[:len(r)-1]), 0
		}
	default:
		if msg.Text != "" {
			p.filter, p.cursor = p.filter+msg.Text, 0
		}
	}
	return pickOpen, ""
}

// view renders the title with the filter, then the rows.
func (p *picker) view(width int) string {
	title := boldStyle.Render(ansi.Truncate(p.title+": "+p.filter, width, "…"))
	if len(p.visible()) == 0 {
		msg := "no matches"
		switch {
		case p.pending > 0:
			msg = "loading models…"
		case p.filter == "" && p.empty != "":
			msg = p.empty
		}
		return title + "\n" + dimStyle.Render("  "+msg)
	}
	view := title + "\n" + p.rows(width)
	if p.canDefault {
		view += "\n" + dimStyle.Render("  Ctrl+S set as default")
	}
	return view
}

// rows renders up to pickerRows matching items, scrolled so the cursor stays
// in sight, with descriptions aligned in a dim column and a footer counting
// the items scrolled out.
func (p *picker) rows(width int) string {
	vis := p.visible()
	pad := 0
	for _, it := range vis {
		pad = max(pad, ansi.StringWidth(it.label))
	}
	var lines []string
	start := max(p.cursor-pickerRows+1, 0)
	for i := start; i < len(vis) && i < start+pickerRows; i++ {
		lead, st := "  ", lipgloss.NewStyle()
		if i == p.cursor {
			lead, st = "› ", boldStyle
		}
		row := st.Render(lead + p.mark + vis[i].label)
		if d := vis[i].desc; d != "" && !p.hint {
			row += strings.Repeat(" ", pad-ansi.StringWidth(vis[i].label)+2) + dimStyle.Render(d)
		}
		lines = append(lines, ansi.Truncate(row, width, "…"))
	}
	if f := pickerFooter(start, len(vis)-min(start+pickerRows, len(vis))); f != "" {
		lines = append(lines, dimStyle.Render(f))
	}
	if p.cursor < len(vis) {
		if h := vis[p.cursor].hint; h != "" {
			lines = append(lines, dimStyle.Render("  "+h))
		} else if p.hint && vis[p.cursor].desc != "" {
			lines = append(lines, dimStyle.Render("  "+vis[p.cursor].desc))
		}
	}
	return strings.Join(lines, "\n")
}

// pickerFooter counts the items out of sight above and below the visible
// rows, in the tool previews' "… +N lines" style; "" when all show.
func pickerFooter(above, below int) string {
	switch {
	case above > 0 && below > 0:
		return fmt.Sprintf("  … %d above, +%d more", above, below)
	case above > 0:
		return fmt.Sprintf("  … %d above", above)
	case below > 0:
		return fmt.Sprintf("  … +%d more", below)
	}
	return ""
}
