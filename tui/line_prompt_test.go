package tui

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/jasonli0226/jas-agent/internal/assert"
	"github.com/jasonli0226/jas-agent/providers/fake"
)

// openTestLine opens a masked prompt whose answers land in the returned slice.
func openTestLine(c *testChat, errText string) *[]string {
	var got []string
	c.m.openLine(&linePrompt{title: "API key", masked: true, onEnter: func(v string) (tea.Cmd, string) {
		got = append(got, v)
		return nil, errText
	}})
	return &got
}

func assertNowhere(t *testing.T, c *testChat, secret string) {
	t.Helper()
	for where, text := range map[string]string{
		"view": c.view(), "scrollback": c.printedText(), "composer": c.m.input.Value(),
		"history": strings.Join(c.m.hist.items, "\n"), "screen": strings.Join(c.m.screen, "\n"),
	} {
		if strings.Contains(text, secret) {
			t.Errorf("the key shows in the %s", where)
		}
	}
}

func TestLinePrompt_MaskedNeverShown(t *testing.T) {
	c := newTestChat(t, newTestBackend(t))
	got := openTestLine(c, "")
	c.typeText("sk-typed-")
	c.update(tea.PasteMsg{Content: "SECRET\n"})
	assert.Contains(t, c.view(), "API key")
	assert.Contains(t, c.view(), strings.Repeat("•", len("sk-typed-SECRET")))
	assertNowhere(t, c, "sk-typed-")
	assertNowhere(t, c, "SECRET")
	c.key("enter")
	assert.Eq(t, strings.Join(*got, "|"), "sk-typed-SECRET")
	assert.Eq(t, c.m.line == nil, true)
	assertNowhere(t, c, "SECRET")
}

// A large paste must not reach the composer's paste store.
func TestLinePrompt_LargePasteStaysInPrompt(t *testing.T) {
	c := newTestChat(t, newTestBackend(t))
	got := openTestLine(c, "")
	c.update(tea.PasteMsg{Content: strings.Repeat("k", 5000) + "\r\n"})
	assert.Eq(t, strings.Count(c.view(), "•"), maskMax)
	c.key("enter")
	assert.Eq(t, len((*got)[0]), 5000)
	assert.Eq(t, c.m.input.Value(), "")
}

func TestLinePrompt_Keys(t *testing.T) {
	c := newTestChat(t, newTestBackend(t))
	got := openTestLine(c, "")
	c.typeText("zz")
	c.update(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	c.typeText("abc")
	c.update(tea.KeyPressMsg{Code: tea.KeyBackspace})
	c.key("up") // ignored: no history recall into the composer
	c.key("enter")
	assert.Eq(t, strings.Join(*got, "|"), "ab")
	assert.Eq(t, c.m.input.Value(), "")
	for _, k := range []string{"esc", "ctrl+c"} {
		got := openTestLine(c, "")
		c.typeText("abc")
		c.key(k)
		assert.Eq(t, len(*got), 0)
		assert.Eq(t, c.m.line == nil, true)
	}
}

func TestLinePrompt_ErrorKeepsValue(t *testing.T) {
	c := newTestChat(t, newTestBackend(t))
	got := openTestLine(c, "a key is required")
	c.typeText("ab")
	c.key("enter")
	assert.Contains(t, c.view(), "a key is required")
	c.typeText("c")
	assert.NotContains(t, c.view(), "a key is required")
	c.key("enter")
	assert.Eq(t, strings.Join(*got, "|"), "ab|abc")
}

func TestLinePrompt_QuestionWaits(t *testing.T) {
	c := newTestChat(t, newTestBackend(t))
	got := openTestLine(c, "")
	c.typeText("ab")
	reply := make(chan string, 1)
	c.update(askMsg{prompt: "trust?", reply: reply})
	assert.Eq(t, c.m.ask == nil, true)
	c.typeText("c")
	c.key("enter")
	assert.Eq(t, strings.Join(*got, "|"), "abc")
	assert.Contains(t, c.view(), "trust?")
	c.submit("y")
	assert.Eq(t, <-reply, "y")
}

func TestLinePrompt_ApprovalWaits(t *testing.T) {
	c := newTestChat(t, newTestBackend(t, fake.Turn{Text: "partial", Block: true}))
	c.submit("hi")
	c.pumpUntil(func(msg tea.Msg) bool { _, ok := msg.(textMsg); return ok })
	openTestLine(c, "")
	c.typeText("ab")
	c.update(approvalMsg{prompt: "approve shell: make?", reply: make(chan string, 1)})
	assert.Eq(t, c.m.approval == nil, true)
	c.typeText("c")
	assert.Eq(t, c.m.input.Value(), "")
	c.key("esc")
	assert.Contains(t, c.view(), "approve shell: make?")
}

// An auto-started turn would take the screen mid-key.
func TestLinePrompt_DeliveryWaits(t *testing.T) {
	for _, mode := range []string{"auto", "ask"} {
		c, b := deliverChat(t, deliveryNever) // nothing delivered at open
		b.delivery = mode
		openTestLine(c, "")
		c.typeText("ab")
		armedDelivery(c)
		c.now = c.now.Add(time.Minute)
		c.update(parkedTickMsg{})
		assert.Eq(t, c.m.running() || c.m.deliver != nil, false)
		c.key("esc")
		c.now = c.now.Add(time.Minute)
		c.update(parkedTickMsg{})
		assert.Eq(t, c.m.running() || c.m.deliver != nil || len(b.prov.Requests) > 0, true)
		if c.m.running() {
			c.pump()
		}
	}
}

func TestLinePrompt_SubagentApprovalWaits(t *testing.T) {
	c := newTestChat(t, newTestBackend(t))
	openTestLine(c, "")
	msg, _ := researcherApproval(3, "[subagent#3] approve?")
	c.update(msg)
	c.now = c.now.Add(2 * researcherPromptIdle)
	c.update(parkedTickMsg{})
	assert.Eq(t, c.m.approval == nil, true)
	c.key("esc")
	c.now = c.now.Add(2 * researcherPromptIdle)
	c.update(parkedTickMsg{})
	assert.Eq(t, c.m.approval != nil, true)
}
