package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/jasonli0226/jas-agent/internal/assert"
)

func pickKey(p *picker, k string) (pickResult, string) {
	switch k {
	case "enter":
		return p.key(tea.KeyPressMsg{Code: tea.KeyEnter})
	case "esc":
		return p.key(tea.KeyPressMsg{Code: tea.KeyEscape})
	case "up":
		return p.key(tea.KeyPressMsg{Code: tea.KeyUp})
	case "down":
		return p.key(tea.KeyPressMsg{Code: tea.KeyDown})
	case "backspace":
		return p.key(tea.KeyPressMsg{Code: tea.KeyBackspace})
	case "ctrl+s":
		return p.key(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	}
	var res pickResult
	var v string
	for _, r := range k {
		res, v = p.key(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	return res, v
}

func TestPicker_FilterAndChoose(t *testing.T) {
	p := &picker{title: "pick", items: []pickItem{{label: "a-one", value: "1"}, {label: "b-two", value: "2"}}}
	res, _ := pickKey(p, "TWO")
	assert.Eq(t, res, pickOpen)
	assert.Eq(t, len(p.visible()), 1)
	res, v := pickKey(p, "enter")
	assert.Eq(t, res, pickChosen)
	assert.Eq(t, v, "2")
}

func TestPicker_FilterOnlyItemsHiddenUntilTyping(t *testing.T) {
	p := &picker{title: "pick", items: []pickItem{{label: "a", value: "a"}, {label: "b", value: "b", filterOnly: true}}}
	assert.Eq(t, len(p.visible()), 1)
	assert.Eq(t, p.visible()[0].value, "a")
	pickKey(p, "b")
	assert.Eq(t, len(p.visible()), 1)
	assert.Eq(t, p.visible()[0].value, "b")
	pickKey(p, "backspace")
	assert.Eq(t, len(p.visible()), 1)
	assert.Eq(t, p.visible()[0].value, "a")
}

func TestPicker_MoveBackspaceAndCancel(t *testing.T) {
	p := &picker{title: "pick", items: []pickItem{{label: "a-one", value: "1"}, {label: "b-two", value: "2"}}}
	pickKey(p, "up") // clamps at the top
	pickKey(p, "down")
	pickKey(p, "down") // clamps at the bottom
	assert.Eq(t, p.cursor, 1)
	pickKey(p, "zz")
	assert.Eq(t, len(p.visible()), 0)
	res, _ := pickKey(p, "enter") // nothing to choose
	assert.Eq(t, res, pickOpen)
	pickKey(p, "backspace")
	pickKey(p, "backspace")
	assert.Eq(t, p.filter, "")
	assert.Eq(t, len(p.visible()), 2)
	res, _ = pickKey(p, "esc")
	assert.Eq(t, res, pickCancelled)
}

func TestPicker_CtrlSSetsDefaultWhenEnabled(t *testing.T) {
	p := &picker{title: "model", items: []pickItem{{label: "m", value: "m"}, {label: "m2", value: "m2"}}, canDefault: true}
	pickKey(p, "down")
	res, v := pickKey(p, "ctrl+s")
	assert.Eq(t, res, pickSetDefault)
	assert.Eq(t, v, "m2")
	assert.Contains(t, ansi.Strip(p.view(80)), "Ctrl+S set as default")

	plain := &picker{title: "pick", items: []pickItem{{label: "m", value: "m"}}}
	res, _ = pickKey(plain, "ctrl+s")
	assert.Eq(t, res, pickOpen)
	assert.NotContains(t, ansi.Strip(plain.view(80)), "Ctrl+S")
}

func TestPicker_HintShowsSelectedDescUnderRows(t *testing.T) {
	p := &picker{title: "commands", hint: true, items: []pickItem{
		{label: "a-one", value: "1", desc: "first command"},
		{label: "b-two", value: "2", desc: "second command"},
	}}
	view := ansi.Strip(p.view(80))
	lines := strings.Split(view, "\n")
	assert.NotContains(t, lines[1], "first command") // rows show names only
	assert.NotContains(t, lines[1], "second command")
	assert.Eq(t, len(lines), 4) // title + 2 rows + the selected desc

	pickKey(p, "down")
	assert.Contains(t, ansi.Strip(p.view(80)), "second command")

	plain := &picker{title: "pick", items: []pickItem{{label: "m", value: "m", desc: "a desc"}}}
	assert.NotContains(t, ansi.Strip(plain.view(80)), "\na desc") // beside-label column unchanged
}

func TestPicker_ViewShowsTenRowsAroundCursor(t *testing.T) {
	var items []pickItem
	for i := range 15 {
		items = append(items, pickItem{label: fmt.Sprintf("item %02d", i), value: fmt.Sprint(i)})
	}
	p := &picker{title: "pick", items: items}
	for range 12 {
		pickKey(p, "down")
	}
	lines := strings.Split(ansi.Strip(p.view(80)), "\n")
	assert.Eq(t, len(lines), 12) // title + 10 rows + footer
	assert.Contains(t, lines[len(lines)-2], "› item 12")
	assert.Eq(t, lines[len(lines)-1], "  … 3 above, +2 more")
	assert.NotContains(t, strings.Join(lines, "\n"), "item 02")

	p = &picker{title: "pick", items: items}
	assert.Contains(t, ansi.Strip(p.view(80)), "  … +5 more")
	p = &picker{title: "pick", items: items[:10]}
	assert.NotContains(t, ansi.Strip(p.view(80)), "more")
}

func TestPicker_AddKeepsFilterAndHighlight(t *testing.T) {
	p := &picker{items: []pickItem{{label: "b", value: "b"}, {label: "d", value: "d"}}, cursor: 1}
	p.add([]pickItem{{label: "d", value: "d"}, {label: "c", value: "c"}, {label: "a", value: "a"}})
	var got []string
	for _, it := range p.visible() {
		got = append(got, it.value)
	}
	assert.Eq(t, strings.Join(got, ","), "a,b,c,d")
	assert.Eq(t, p.visible()[p.cursor].value, "d")

	p = &picker{items: []pickItem{{label: "xb", value: "xb"}, {label: "q", value: "q"}}, filter: "x"}
	p.add([]pickItem{{label: "xa", value: "xa"}})
	assert.Eq(t, p.filter, "x")
	assert.Eq(t, len(p.visible()), 2)
	assert.Eq(t, p.visible()[p.cursor].value, "xb")
}
