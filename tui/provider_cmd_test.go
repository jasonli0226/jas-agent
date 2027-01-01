package tui

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/jasonli0226/jas-agent/internal/assert"
	"github.com/jasonli0226/jas-agent/providers/fake"
)

const testKey = "sk-typed-SECRET"

func providerChat(t *testing.T) (*testChat, *testBackend) {
	t.Helper()
	b := newTestBackend(t)
	b.providers = []ProviderLine{
		{Name: "anthropic", URL: "https://api.anthropic.com", KeyState: "no key", AskKey: true, NeedKey: true},
		{Name: "deepseek", URL: "https://api.deepseek.com", KeyState: "$DEEPSEEK_API_KEY", AskKey: true, KeepKey: true, NeedKey: true},
		{Name: "eastrouter", URL: "https://api.eastrouter.com/v1", KeyState: "key stored", AskKey: true, KeepKey: true},
		{Name: "groq", URL: "https://api.groq.com/openai/v1", KeyState: "no key", AskKey: true, NeedKey: true},
		{Name: "ollama", URL: "http://localhost:11434/v1", KeyState: "no key needed", KeepKey: true},
		{Name: "vllm", URL: "http://localhost:8000/v1", KeyState: "no key", AskKey: true, KeepKey: true},
	}
	return newTestChat(t, b), b
}

func TestProvider_PickerSearch(t *testing.T) {
	c, _ := providerChat(t)
	c.submit("/provider")
	assert.Contains(t, c.view(), "groq")
	c.typeText("east")
	v := c.view()
	for _, want := range []string{"eastrouter", "https://api.eastrouter.com/v1", "key stored", "+ add custom endpoint"} {
		assert.Contains(t, v, want)
	}
	assert.NotContains(t, v, "groq")
	c.key("enter")
	assert.Contains(t, c.view(), "API key for eastrouter at https://api.eastrouter.com/v1\nEnter keeps the stored key")
}

// The presets alone overflow the picker: the custom row must not be below the
// fold, nor take Enter from a search match.
func TestProvider_CustomRowInSight(t *testing.T) {
	c, b := providerChat(t)
	for i := range 2 * pickerRows {
		b.providers = append(b.providers, ProviderLine{Name: fmt.Sprintf("x%d", i), URL: "https://x/v1"})
	}
	c.submit("/provider")
	assert.Contains(t, c.view(), "+ add custom endpoint")
	c.typeText("groq")
	c.key("enter")
	assert.Contains(t, c.view(), "API key for groq")
}

func TestProvider_EnterTable(t *testing.T) {
	for name, title := range map[string]string{
		"eastrouter": "Enter keeps the stored key",
		"deepseek":   "Enter keeps $DEEPSEEK_API_KEY",
		"vllm":       "Enter for none",
	} {
		c, b := providerChat(t)
		c.submit("/provider " + name)
		assert.Contains(t, c.view(), title)
		c.key("enter")
		assert.Eq(t, len(b.saved), 1)
		assert.Eq(t, b.saved[0], ProviderSetup{Name: name})
		assert.Contains(t, c.view(), "model · "+name)
	}
	c, b := providerChat(t)
	c.submit("/provider groq")
	c.key("enter")
	assert.Contains(t, c.view(), "a key is required")
	assert.Eq(t, len(b.saved), 0)

	c, b = providerChat(t)
	c.submit("/provider ollama") // no key prompt at all
	assert.Eq(t, len(b.saved), 1)
	assert.Contains(t, c.view(), "model · ollama")
}

func TestProvider_TypedKeySaved(t *testing.T) {
	c, b := providerChat(t)
	c.submit("/provider groq")
	c.typeText(testKey)
	c.key("enter")
	assert.Eq(t, b.saved[0], ProviderSetup{Name: "groq", Key: testKey})
	assert.Contains(t, c.printedText(), "provider groq saved")
	assertNowhere(t, c, testKey)
}

func TestProvider_EscWritesNothing(t *testing.T) {
	for _, steps := range [][]string{{}, {"er2"}, {"er2", "https://er2.example/v1"}} {
		c, b := providerChat(t)
		c.submit("/provider")
		c.typeText("custom")
		c.key("enter")
		for _, s := range steps {
			c.submit(s)
		}
		assert.Eq(t, c.m.line != nil, true)
		c.key("esc")
		assert.Eq(t, c.m.line == nil && c.m.picker == nil, true)
		assert.Eq(t, len(b.saved), 0)
	}
}

func TestProvider_CustomFlow(t *testing.T) {
	c, b := providerChat(t)
	c.submit("/provider")
	c.typeText("zzz") // the custom row stays under any filter
	c.key("enter")
	c.submit("er2")
	b.newProvErr = errors.New("http is only allowed for localhost")
	c.submit("http://er2.example/v1")
	assert.Contains(t, c.view(), "http is only allowed for localhost")
	assert.Eq(t, c.m.line != nil && !c.m.line.masked, true)
	b.newProvErr = nil
	c.update(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	c.key("enter")
	assert.Contains(t, c.view(), "a base URL is required")
	c.submit("https://er2.example/v1")
	assert.Contains(t, c.view(), "API key for er2 at https://er2.example/v1")
	c.submit("k")
	assert.Eq(t, b.saved[0], ProviderSetup{Name: "er2", URL: "https://er2.example/v1", Key: "k"})
}

func TestProvider_ShadowWarningAsksFirst(t *testing.T) {
	c, b := providerChat(t)
	b.provWarning = "deepseek/<model> goes to providers.deepseek"
	c.submit("/provider deepseek")
	assert.Contains(t, c.printedText(), b.provWarning)
	assert.Eq(t, c.m.line == nil, true)
	c.typeText("cancel")
	c.key("enter")
	assert.Eq(t, c.m.line == nil && len(b.saved) == 0, true)

	c.submit("/provider deepseek")
	c.key("enter")
	assert.Contains(t, c.view(), "API key for deepseek")
}

func TestProvider_KeyOnCommandLineRefused(t *testing.T) {
	c, b := providerChat(t)
	c.submit("/provider groq " + testKey)
	assert.Contains(t, c.printedText(), "type the key at the prompt")
	assert.Eq(t, len(b.saved), 0)
	assertNowhere(t, c, testKey)
}

func TestProvider_UnknownName(t *testing.T) {
	c, _ := providerChat(t)
	c.submit("/provider eastruter")
	assert.Contains(t, c.printedText(), "unknown provider — did you mean eastrouter?")
}

func TestProvider_SaveErrorKeepsPrompt(t *testing.T) {
	c, b := providerChat(t)
	b.saveErr = errors.New("disk full")
	c.submit("/provider groq")
	c.submit(testKey)
	assert.Contains(t, c.view(), "disk full")
	b.saveErr = nil
	c.key("enter")
	assert.Eq(t, b.saved[0].Key, testKey)
}

func TestProvider_LiveChatNotice(t *testing.T) {
	const note = "this chat keeps its old key until /new"
	for _, tc := range []struct {
		live, key string
		want      bool
	}{{"groq", testKey, true}, {"openrouter", testKey, false}, {"groq", "", false}} {
		c, b := providerChat(t)
		b.providers[3].KeepKey = true
		c.m.live.Provider = tc.live
		c.submit("/provider groq")
		c.submit(tc.key)
		assert.Eq(t, strings.Contains(c.printedText(), note), tc.want)
	}
}

// Adding deepseek turns a bare OpenRouter id "deepseek/x" into a reference to
// the new provider; this chat and the next /new must stay where they were.
func TestProvider_KeepsLiveModelProvider(t *testing.T) {
	c, b := providerChat(t)
	b.provider = "openrouter"
	b.onSave = func() { b.provider = "deepseek" }
	c.m.model, c.m.nextModel = "deepseek/x", "deepseek/y"
	c.submit("/provider deepseek")
	c.key("enter")
	assert.Eq(t, c.m.model, "openrouter/deepseek/x")
	assert.Eq(t, c.m.nextModel, "openrouter/deepseek/y")
}

func TestProvider_ModelPickerOnlyThatProvider(t *testing.T) {
	c, b := providerChat(t)
	b.models = []string{"openrouter/deepseek/a"}
	b.sources = []ModelSource{modelSource("deepseek", nil, "deepseek/b"), modelSource("openrouter", nil, "openrouter/deepseek/c")}
	c.m.openModelPicker("deepseek") // the fetches have not run
	assert.Contains(t, c.view(), "loading models…")
	assert.NotContains(t, c.view(), "openrouter/")
	c.key("esc")

	c.submit("/provider deepseek")
	c.key("enter")
	assert.Contains(t, c.view(), "deepseek/b")
	assert.NotContains(t, c.view(), "openrouter/")
}

func TestProvider_ModelPickerNothingListed(t *testing.T) {
	c, b := providerChat(t)
	b.sources = []ModelSource{modelSource("vllm", errors.New("offline"))}
	for _, name := range []string{"deepseek", "vllm"} {
		c.submit("/provider " + name)
		c.key("enter")
		assert.Contains(t, c.view(), "no models listed; Esc, then /model "+name+"/<id>")
		c.key("esc")
	}
}

func TestProvider_WaitsForRun(t *testing.T) {
	b := newTestBackend(t, fake.Turn{Text: "partial", Block: true})
	c := newTestChat(t, b)
	c.submit("hi")
	c.pumpUntil(func(msg tea.Msg) bool { _, ok := msg.(textMsg); return ok })
	c.submit("/provider")
	assert.Contains(t, c.printedText(), waitNotice)
	assert.Eq(t, c.m.picker == nil, true)
}

// A run can start while the prompt is open; the typed key is not lost.
func TestProvider_SaveWaitsForRun(t *testing.T) {
	c, b := providerChat(t)
	c.submit("/provider groq")
	c.m.reloading = true
	c.submit(testKey)
	assert.Contains(t, c.view(), waitNotice)
	assert.Eq(t, len(b.saved), 0)
	c.m.reloading = false
	c.key("enter")
	assert.Eq(t, b.saved[0].Key, testKey)
}

// JAS_API_KEY may be another vendor's, so Enter alone must not send it on.
func TestProvider_SharedKeyAsksFirst(t *testing.T) {
	c, b := providerChat(t)
	b.providers[5].SharedKey = true
	c.submit("/provider vllm")
	assert.NotContains(t, c.view(), "Enter for none")
	c.key("enter")
	assert.Eq(t, len(b.saved), 0)
	assert.Contains(t, c.view(), "send JAS_API_KEY to http://localhost:8000/v1")
	c.key("enter") // the safe answer comes first
	assert.Eq(t, len(b.saved), 0)
	assert.Contains(t, c.view(), "API key for vllm")
	c.key("enter")
	c.typeText("send")
	c.key("enter")
	assert.Eq(t, b.saved[0], ProviderSetup{Name: "vllm"})
}

func TestProvider_PastedKeyAsNameNotKept(t *testing.T) {
	for _, line := range []string{"/provider " + testKey, "/providers groq " + testKey} {
		c, _ := providerChat(t)
		c.submit(line)
		c.key("ctrl+c")
		assertNowhere(t, c, testKey)
	}
	c, _ := providerChat(t)
	c.submit("/provider groq")
	assert.Eq(t, strings.Join(c.m.hist.items, ""), "/provider groq")
}

// An auto-started turn can begin while a picker is open. Its approval would
// wait behind the key prompt, and the save would wait for the turn.
func TestProvider_PickerWaitsForRun(t *testing.T) {
	for _, warning := range []string{"", "reroutes"} {
		c, b := providerChat(t)
		b.provWarning = warning
		if warning == "" {
			c.submit("/provider")
		} else {
			c.submit("/provider deepseek")
		}
		c.m.reloading = true
		c.typeText("deepseek")
		c.key("enter")
		assert.Contains(t, c.printedText(), waitNotice)
		assert.Eq(t, c.m.line == nil, true)
		c.m.reloading = false
	}
}
