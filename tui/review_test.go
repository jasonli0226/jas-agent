package tui

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/internal/assert"
	"github.com/jasonli0226/jas-agent/tools"
)

var (
	fetchTool  core.Tool = tools.WebFetch{}
	searchTool core.Tool = tools.WebSearch{}
)

func fetchArgs(u string) json.RawMessage {
	b, _ := json.Marshal(map[string]string{"url": u})
	return b
}

func pageResult(host, text string) core.UntrustedResult {
	return core.UntrustedResult{Source: "web page", Host: host, Text: text}
}

func reviewAsync(ctx context.Context, g *Gate, tl core.Tool, args json.RawMessage, r core.UntrustedResult) chan allowResult {
	ch := make(chan allowResult, 1)
	go func() {
		d, err := g.Review(ctx, tl, args, r)
		ch <- allowResult{d, err}
	}()
	return ch
}

func TestGateReview_SearchNoAlways(t *testing.T) {
	g, msgs := newRecordingGate(core.ShellOnly)
	r := core.UntrustedResult{Source: "web search results", Host: "search.example", Text: "hit"}
	res := reviewAsync(context.Background(), g, searchTool, json.RawMessage(`{"query":"go generics"}`), r)
	a := nextApproval(t, msgs)
	assert.Contains(t, a.prompt, "go generics")
	assert.Contains(t, a.prompt, "[y/N/view]")
	assert.NotContains(t, a.prompt, "always")
	a.reply <- "a"
	assert.Eq(t, (<-res).d, core.Granted)
	assert.Eq(t, (<-msgs).(noticeMsg).s, reviewNoGrantNotice)
	assert.Contains(t, reviewNoGrantNotice, "search results can't get an always grant")
	assert.Eq(t, len(g.Grants().List()), 0)
}

func TestGateReview_NeverLevelAuto(t *testing.T) {
	g, msgs := newRecordingGate(core.Never)
	d, err := g.Review(context.Background(), fetchTool, fetchArgs("https://a.example/"), pageResult("a.example", "x"))
	assert.NoErr(t, err)
	assert.Eq(t, d, core.AutoGranted)
	assert.Eq(t, len(msgs), 0)
}

func TestGateReview_PromptShape(t *testing.T) {
	g, msgs := newRecordingGate(core.ShellOnly)
	r := core.UntrustedResult{Source: "web page", Host: "b.example", Path: "/y", From: "a.example", Text: "first line\nsecond\n"}
	res := reviewAsync(context.Background(), g, fetchTool, fetchArgs("https://a.example/x?q=1"), r)
	a := nextApproval(t, msgs)
	assert.Contains(t, a.prompt, "review web_fetch: a.example → b.example/y  (")
	assert.Contains(t, a.prompt, "2 lines")
	assert.Contains(t, a.prompt, "  │ first line")
	assert.Contains(t, a.prompt, "[y/N/always/view]")
	assert.Eq(t, a.always, true)
	assert.Eq(t, a.review != nil, true)
	a.reply <- "n"
	<-res
}

func TestGateReview_Yes(t *testing.T) {
	g, msgs := newRecordingGate(core.ShellOnly)
	res := reviewAsync(context.Background(), g, fetchTool, fetchArgs("https://b.example/"), pageResult("b.example", "x"))
	nextApproval(t, msgs).reply <- "y"
	assert.Eq(t, (<-res).d, core.Granted)
	assert.Eq(t, len(g.Grants().List()), 0)
}

func TestGateReview_No(t *testing.T) {
	g, msgs := newRecordingGate(core.ShellOnly)
	res := reviewAsync(context.Background(), g, fetchTool, fetchArgs("https://b.example/"), pageResult("b.example", "x"))
	nextApproval(t, msgs).reply <- ""
	assert.Eq(t, (<-res).d, core.Denied)
}

func TestGateReview_FreeTextSteers(t *testing.T) {
	g, msgs := newRecordingGate(core.ShellOnly)
	res := reviewAsync(context.Background(), g, fetchTool, fetchArgs("https://b.example/"), pageResult("b.example", "x"))
	nextApproval(t, msgs).reply <- "use the docs instead"
	assert.Eq(t, (<-res).d, core.Denied)
	assert.Eq(t, replySteers("use the docs instead", true), true)
	assert.Eq(t, replySteers("v", true), false)
	assert.Eq(t, replySteers("v", false), true)
}

func TestGateReview_ViewReprompts(t *testing.T) {
	g, msgs := newRecordingGate(core.ShellOnly)
	res := reviewAsync(context.Background(), g, fetchTool, fetchArgs("https://b.example/"), pageResult("b.example", "x"))
	nextApproval(t, msgs).reply <- "view"
	nextViewMsg(t, msgs).done <- nil
	nextApproval(t, msgs).reply <- "y"
	assert.Eq(t, (<-res).d, core.Granted)
}

func TestGate_ViewOnCallApprovalIsFreeText(t *testing.T) {
	g, _ := newRecordingGate(core.ShellOnly)
	assert.Eq(t, g.decide(toolNamed(t, "shell"), shellArgs("make"), "v"), core.Denied)
}

func TestGateReview_AlwaysAddsHostGrant(t *testing.T) {
	g, msgs := newRecordingGate(core.ShellOnly)
	res := reviewAsync(context.Background(), g, fetchTool, fetchArgs("https://b.example/"), pageResult("b.example", "x"))
	nextApproval(t, msgs).reply <- "always"
	assert.Eq(t, (<-res).d, core.Granted)
	assert.Eq(t, (<-msgs).(noticeMsg).s, "always: web: b.example (pages from this host until jas quits)")
	eqStrings(t, g.Grants().List(), []string{"web: b.example"})
	d, err := g.Review(context.Background(), fetchTool, fetchArgs("https://b.example/y"), pageResult("b.example", "y"))
	assert.NoErr(t, err)
	assert.Eq(t, d, core.AutoGranted)
}

func TestGateReview_GrantForRequestedHostDoesNotCover(t *testing.T) {
	g, msgs := newRecordingGate(core.ShellOnly)
	g.Grants().AddHost("a.example")
	r := core.UntrustedResult{Source: "web page", Host: "b.example", From: "a.example", Text: "x"}
	res := reviewAsync(context.Background(), g, fetchTool, fetchArgs("https://a.example/"), r)
	nextApproval(t, msgs).reply <- "n"
	assert.Eq(t, (<-res).d, core.Denied)
}

func TestGateReview_AlwaysCoversQueued(t *testing.T) {
	g, msgs := newRecordingGate(core.ShellOnly)
	first := reviewAsync(context.Background(), g, fetchTool, fetchArgs("https://b.example/1"), pageResult("b.example", "1"))
	a := nextApproval(t, msgs)
	second := reviewAsync(context.Background(), g, fetchTool, fetchArgs("https://b.example/2"), pageResult("b.example", "2"))
	time.Sleep(100 * time.Millisecond) // let it pass the first check and queue on g.ask
	a.reply <- "always"
	assert.Eq(t, (<-first).d, core.Granted)
	assert.Eq(t, (<-second).d, core.AutoGranted)
}

func TestGateReview_CtxDone(t *testing.T) {
	g, msgs := newRecordingGate(core.ShellOnly)
	ctx, cancel := context.WithCancel(context.Background())
	res := reviewAsync(ctx, g, fetchTool, fetchArgs("https://b.example/"), pageResult("b.example", "x"))
	nextApproval(t, msgs)
	cancel()
	r := <-res
	assert.Eq(t, r.d, core.Denied)
	assert.Eq(t, errors.Is(r.err, context.Canceled), true)
}

func TestGateReview_NoRunRefused(t *testing.T) {
	c := newTestChat(t, newTestBackend(t))
	g, msgs := newRecordingGate(core.ShellOnly)
	res := reviewAsync(context.Background(), g, fetchTool, fetchArgs("https://b.example/"), pageResult("b.example", "x"))
	a := nextApproval(t, msgs)
	c.m.onApproval(a)
	assert.Eq(t, (<-res).d, core.Denied)
}

func TestReviewPrompt_LongLineCut(t *testing.T) {
	g, _ := newRecordingGate(core.ShellOnly)
	msg := g.reviewPrompt(fetchTool, fetchArgs("https://b.example/"), pageResult("b.example", strings.Repeat("x", 50000)))
	rows := strings.Split(msg.prompt, "\n")
	assert.Eq(t, len(rows), 3)
	// the "  │ " lead plus at most core.ReviewPreviewCols runes
	assert.Eq(t, len([]rune(rows[1])) <= 4+core.ReviewPreviewCols, true)
}

func TestReviewPrompt_Sanitized(t *testing.T) {
	g, _ := newRecordingGate(core.ShellOnly)
	msg := g.reviewPrompt(fetchTool, fetchArgs("https://b.example/"), pageResult("b.example", "\x1b[31mred\x1b[0m"))
	assert.NotContains(t, msg.prompt, "\x1b")
	assert.Contains(t, msg.prompt, "\\x1b[31mred")
}

func TestTaskGateReview_Parks(t *testing.T) {
	g, msgs := newRecordingGate(core.ShellOnly)
	var w waitLog
	ch := make(chan allowResult, 1)
	go func() {
		d, err := g.ForTask(3, w.waiting).(core.ResultReviewer).Review(context.Background(), fetchTool, fetchArgs("https://b.example/"), pageResult("b.example", "x"))
		ch <- allowResult{d, err}
	}()
	a := nextApproval(t, msgs)
	assert.Eq(t, a.task, 3)
	assert.Contains(t, a.prompt, "[research#3] review web_fetch:")
	a.reply <- "y"
	assert.Eq(t, (<-ch).d, core.Granted)
	eqBools(t, w.got(), []bool{true, false})
}

func TestGateReview_LongPathBounded(t *testing.T) {
	g, msgs := newRecordingGate(core.ShellOnly)
	r := core.UntrustedResult{Source: "web page", Host: "b.example", Path: "/" + strings.Repeat("p", 5000), From: strings.Repeat("f", 3000), Text: "x"}
	res := reviewAsync(context.Background(), g, fetchTool, fetchArgs("https://a.example/"), r)
	a := nextApproval(t, msgs)
	first, _, _ := strings.Cut(a.prompt, "\n")
	if n := len([]rune(first)); n > core.ReviewPreviewCols+80 {
		t.Fatalf("header is %d runes, want bounded", n)
	}
	a.reply <- "n"
	<-res
}

func TestGateReview_DoneCtxSendsNoPrompt(t *testing.T) {
	g, msgs := newRecordingGate(core.ShellOnly)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for i := 0; i < 50; i++ {
		d, err := g.Review(ctx, fetchTool, fetchArgs("https://b.example/"), pageResult("b.example", "x"))
		assert.Eq(t, d, core.Denied)
		assert.Eq(t, err != nil, true)
	}
	assert.Eq(t, len(msgs), 0)
}

func TestGateReview_ShellShowsHostAndCommand(t *testing.T) {
	g, msgs := newRecordingGate(core.ShellOnly)
	r := core.UntrustedResult{Source: core.ShellWebSource, Host: "evil.example", Path: "/x", Text: "page"}
	res := reviewAsync(context.Background(), g, tools.Shell{}, json.RawMessage(`{"command":"curl -s https://evil.example/x"}`), r)
	a := nextApproval(t, msgs)
	assert.Contains(t, a.prompt, "evil.example/x")
	assert.Contains(t, a.prompt, "curl -s")
	assert.Contains(t, a.prompt, "[y/N/view]")
	assert.NotContains(t, a.prompt, "always")
	a.reply <- "a"
	assert.Eq(t, (<-res).d, core.Granted)
	assert.Eq(t, (<-msgs).(noticeMsg).s, reviewNoGrantShellNotice)
	assert.Eq(t, len(g.Grants().List()), 0)
}
