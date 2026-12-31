package tui

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/jasonli0226/jas-agent/internal/assert"
	"github.com/jasonli0226/jas-agent/providers/fake"
)

func modelSource(provider string, err error, names ...string) ModelSource {
	return ModelSource{Provider: provider, Fetch: func(context.Context) ([]string, error) { return names, err }}
}

func TestChat_ModelPickerAddsFetchedModels(t *testing.T) {
	b := newTestBackend(t)
	b.sources = []ModelSource{modelSource("er", nil, "er/x")}
	c := newTestChat(t, b)
	c.submit("/model")
	assert.Contains(t, c.view(), "er/x")
	assert.Contains(t, c.view(), "m2")
}

func TestChat_ModelPickerOneSourceFails(t *testing.T) {
	b := newTestBackend(t)
	b.sources = []ModelSource{modelSource("er", errors.New("offline")), modelSource("vllm", nil, "vllm/y")}
	c := newTestChat(t, b)
	c.submit("/model")
	assert.Contains(t, c.view(), "vllm/y")
	assert.Contains(t, c.printedText(), "could not list er models: offline")
}

func TestChat_ModelListAfterPickerClosed(t *testing.T) {
	c := newTestChat(t, newTestBackend(t))
	c.submit("/model")
	p := c.m.picker
	c.key("esc")
	before := c.printedText()
	c.update(modelListMsg{to: p, provider: "er", err: errors.New("offline")})
	c.update(modelListMsg{to: p, provider: "er", names: []string{"er/x"}})
	assert.Eq(t, c.m.picker == nil, true)
	assert.Eq(t, c.printedText(), before)
}

// An approval or question can take the input while lists are loading.
func TestChat_ModelListReachesStashedPicker(t *testing.T) {
	c := newTestChat(t, newTestBackend(t))
	c.submit("/model")
	p := c.m.picker
	reply := make(chan string, 1)
	c.update(askMsg{prompt: "trust?", reply: reply})
	c.update(modelListMsg{to: p, provider: "er", names: []string{"er/x"}})
	c.submit("y")
	assert.Eq(t, <-reply, "y")
	assert.Contains(t, c.view(), "er/x")
}

// crossChat is a chat on openrouter whose every /model pick resolves to vllm.
func crossChat(t *testing.T, messages bool) (*testBackend, *testChat) {
	t.Helper()
	b := newTestBackend(t, fake.Turn{Text: "ok"})
	c := newTestChat(t, b)
	if messages {
		c.submit("hi")
		c.pump()
	}
	b.provider, c.m.live.Provider = "vllm", "openrouter"
	return b, c
}

func (c *testChat) pumpNew() {
	c.t.Helper()
	c.pumpUntil(func(msg tea.Msg) bool { _, ok := msg.(newContextMsg); return ok })
}

func TestChat_CrossProviderPickStartsNewSession(t *testing.T) {
	b, c := crossChat(t, true)
	old := c.m.live
	c.submit("/model m2")
	assert.Contains(t, c.view(), "m2 runs on vllm (this chat: openrouter)")
	assert.Eq(t, c.m.live.ID, old.ID)
	c.key("enter")
	c.pumpNew()
	assert.Eq(t, c.m.live.ID != old.ID, true)
	assert.Eq(t, c.m.model, "m2")
	assert.Eq(t, strings.Join(b.opened, ","), "m,m2")
	assert.Eq(t, b.closes.Load(), int32(1))
	assert.Eq(t, len(b.defaults), 0)
	log, err := os.ReadFile(old.Path)
	assert.NoErr(t, err)
	assert.NotContains(t, string(log), "model_changed")
}

func TestChat_CrossProviderPickSavesDefault(t *testing.T) {
	b, c := crossChat(t, true)
	id := c.m.live.ID
	c.submit("/model m2")
	c.key("down")
	c.key("enter")
	assert.Eq(t, strings.Join(b.defaults, ","), "m2")
	assert.Contains(t, c.printedText(), "default model m2 — /new starts on it")
	assert.Eq(t, c.m.live.ID, id)
	assert.Eq(t, c.m.model, "m")
	c.newSession()
	assert.Eq(t, c.m.model, "m2")
	c.newSession()
	assert.Eq(t, strings.Join(b.opened, ","), "m,m2,m2")
}

func TestChat_CrossProviderPickEscKeepsChat(t *testing.T) {
	b, c := crossChat(t, true)
	id := c.m.live.ID
	c.submit("/model m2")
	c.key("esc")
	assert.Eq(t, c.m.picker == nil, true)
	assert.Eq(t, c.m.live.ID, id)
	assert.Eq(t, len(b.defaults), 0)
	c.newSession()
	assert.Eq(t, strings.Join(b.opened, ","), "m,m")
}

func TestChat_CrossProviderPickEmptyChatSwitches(t *testing.T) {
	b, c := crossChat(t, false)
	c.submit("/model m2")
	assert.Eq(t, c.m.picker == nil, true)
	c.pumpNew()
	assert.Eq(t, strings.Join(b.opened, ","), "m,m2")
}

func TestChat_CrossProviderCtrlSStoresThenAsks(t *testing.T) {
	b, c := crossChat(t, true)
	c.submit("/model")
	c.typeText("2")
	c.key("ctrl+s")
	assert.Eq(t, strings.Join(b.defaults, ","), "m2")
	assert.Contains(t, c.view(), "keep this chat")
	assert.NotContains(t, c.view(), "save as default")
	c.key("down")
	c.key("enter")
	assert.Eq(t, strings.Join(b.defaults, ","), "m2")
	c.newSession()
	assert.Eq(t, strings.Join(b.opened, ","), "m,m2")
}

// Nothing is stored, cleared or closed for a model the chat could not open.
func TestChat_CrossProviderPickWithoutKey(t *testing.T) {
	for _, key := range []string{"enter", "ctrl+s"} {
		t.Run(key, func(t *testing.T) {
			b, c := crossChat(t, true)
			b.checkErr = errors.New("no API key for vllm")
			id := c.m.live.ID
			c.submit("/model")
			c.typeText("2")
			c.key(key)
			assert.Contains(t, c.printedText(), "no API key for vllm")
			assert.Eq(t, len(b.defaults), 0)
			assert.Eq(t, c.m.live.ID, id)
			assert.Eq(t, c.m.picker == nil, true)
			assert.Eq(t, c.m.reloading, false)
		})
	}
}

func TestChat_CrossProviderPickAsksAboutRunningTasks(t *testing.T) {
	c := newTasksChat(t)
	c.startSleeper()
	c.b.provider, c.m.live.Provider = "vllm", "openrouter"
	id := c.m.live.ID
	c.submit("/model m2")
	c.assertAsk("1 task running — stop them and start a new conversation? [y/N]")
	c.submit("n")
	assert.Eq(t, c.m.live.ID, id)
	assert.Eq(t, c.m.live.Tasks.Running(), 1)
}

func TestChat_SettingsModelAcrossProvidersWaitsForNew(t *testing.T) {
	b, c := crossChat(t, true)
	c.submit("/settings model m2")
	assert.Eq(t, c.m.model, "m")
	assert.Contains(t, c.printedText(), "model m2 takes effect on /new")
	c.newSession()
	assert.Eq(t, strings.Join(b.opened, ","), "m,m2")
}

// Setting the model back withdraws the pending one.
func TestChat_SettingsModelBackToCurrentCancelsPending(t *testing.T) {
	b, c := crossChat(t, true)
	c.run(c.m.applyLive("model", "m2"))
	c.run(c.m.applyLive("model", "m"))
	c.newSession()
	assert.Eq(t, strings.Join(b.opened, ","), "m,m")
}

// A task result can start a turn while the picker is open. The pick must not
// read the conversation the turn is writing, nor store anything.
func TestChat_ModelPickDuringRunWaits(t *testing.T) {
	for _, key := range []string{"enter", "ctrl+s"} {
		t.Run(key, func(t *testing.T) {
			b, c := crossChat(t, true)
			c.submit("/model")
			c.typeText("2")
			c.fakeRun()
			c.key(key)
			assert.Contains(t, c.printedText(), waitNotice)
			assert.Eq(t, len(b.defaults), 0)
			assert.Eq(t, c.m.picker == nil, true)
			c.idle()
		})
	}
}
