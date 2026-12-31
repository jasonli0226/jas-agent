package tui

import (
	"context"
	"errors"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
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
