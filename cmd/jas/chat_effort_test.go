package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/internal/assert"
	"github.com/jasonli0226/jas-agent/providers"
	"github.com/jasonli0226/jas-agent/tui"
)

// noticeUI records the chat notices a UI is shown.
type noticeUI struct {
	mu      sync.Mutex
	notices []string
}

func (*noticeUI) Text(string)      {}
func (*noticeUI) Reasoning(string) {}
func (u *noticeUI) Event(typ string, data any) {
	if typ != tui.EvNotice {
		return
	}
	m, _ := data.(map[string]any)
	text, _ := m["text"].(string)
	u.mu.Lock()
	defer u.mu.Unlock()
	u.notices = append(u.notices, text)
}

func (u *noticeUI) all() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]string(nil), u.notices...)
}

func containsAny(list []string, sub string) bool {
	for _, s := range list {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

// A remembered effort refusal is a notice on the new session, not a
// silent drop (#352).
func TestChatSession_NoticesRememberedEffortRefusal(t *testing.T) {
	e := testEnv(t)
	e.cfg.ReasoningEffort = "off"
	b := &chatBackend{e: e}
	live, err := b.NewSession("m", core.NewQuietUI(), core.AllowAll{})
	assert.NoErr(t, err)
	assert.Eq(t, containsAny(live.Notices, "reasoning_effort"), false)
	assert.NoErr(t, live.Close("ok", 0))

	assert.NoErr(t, recordReject(e.home, providers.RejectEffort, e.cfg.BaseURL, "m", "off", "Reasoning is mandatory", time.Now()))
	live, err = b.NewSession("m", core.NewQuietUI(), core.AllowAll{})
	assert.NoErr(t, err)
	t.Cleanup(func() { _ = live.Close("ok", 0) })
	assert.Eq(t, containsAny(live.Notices, `model m refused reasoning_effort "off"`), true)
	assert.Eq(t, b.EffortNotice("m") != "", true)
	assert.Eq(t, b.EffortNotice("other"), "")
}

func TestChatSession_ResumeNoticesRememberedEffortRefusal(t *testing.T) {
	e := testEnv(t)
	e.cfg.ReasoningEffort = "off"
	b := &chatBackend{e: e}
	live, err := b.NewSession("m", core.NewQuietUI(), core.AllowAll{})
	assert.NoErr(t, err)
	assert.NoErr(t, live.Close("ok", 0))
	assert.NoErr(t, recordReject(e.home, providers.RejectEffort, e.cfg.BaseURL, "m", "off", "mandatory", time.Now()))
	resumed, notices, err := b.Resume(live.Path, core.NewQuietUI(), core.AllowAll{})
	assert.NoErr(t, err)
	t.Cleanup(func() { _ = resumed.Close("ok", 0) })
	assert.Eq(t, containsAny(notices, `refused reasoning_effort "off"`), true)
}

// A refusal mid-session reaches the chat as a notice event on the UI
// instead of a stderr write that would tear the inline screen.
func TestChatProvider_LiveEffortRefusalIsNotice(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusBadRequest)
			w.Write([]byte(`{"error":{"message":"reasoning_effort: Invalid option"}}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"))
	}))
	defer srv.Close()
	b := &chatBackend{e: testEnv(t)}
	ui := &noticeUI{}
	p, err := b.provider("custom", srv.URL, ui)
	assert.NoErr(t, err)
	out, errc := p.Stream(context.Background(), providers.Request{Model: "m", ReasoningEffort: "low"})
	for range out {
	}
	assert.NoErr(t, <-errc)
	got := ui.all()
	assert.Eq(t, len(got), 1)
	assert.Contains(t, got[0], `model m refused reasoning_effort "low"`)
}
