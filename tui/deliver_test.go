package tui

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/internal/assert"
	"github.com/jasonli0226/jas-agent/providers/fake"
	"github.com/jasonli0226/jas-agent/tasks"
)

// requestUser is the text of a request's last user message.
func requestUser(t *testing.T, b *testBackend, i int) string {
	t.Helper()
	reqs := b.prov.Requests
	if i >= len(reqs) {
		t.Fatalf("request %d of %d", i, len(reqs))
	}
	var sb strings.Builder
	for _, blk := range reqs[i].Messages[len(reqs[i].Messages)-1].Content {
		sb.WriteString(blk.Text)
	}
	return sb.String()
}

// finishWhileIdle starts a task that ends while the chat is idle: the
// manager holds its result and the finish event has been processed,
// arming delivery. It returns the task's id. It pumps the finish event
// through the bridge.
func finishWhileIdle(c *testChat) int {
	task, err := c.m.live.Tasks.StartShell("echo hi", 0, "owner")
	if err != nil {
		c.t.Fatalf("start task: %v", err)
	}
	id := task.ID
	c.pumpUntil(func(tea.Msg) bool {
		return strings.Contains(c.printedText(), fmt.Sprintf("shell#%d done", id))
	})
	return id
}

// deliverChat is a chat with one held result (task #1, text r1) and mode.
func deliverChat(t *testing.T, mode string) (*testChat, *testBackend) {
	t.Helper()
	b := newTestBackend(t, fake.Turn{Text: "ok"}, fake.Turn{Text: "ok"})
	b.tasks = true
	b.delivery = mode
	b.pending = []core.PendingTask{{ID: 1, Text: heldTaskText}}
	c := newTestChat(t, b)
	return c, b
}

// armedDelivery arms delivery for the held results by simulating the
// session-open re-arm (the resume path).
func armedDelivery(c *testChat) {
	c.run(c.m.armDeliveryHeld())
}

func TestDelivery_AskOpensWhenIdle(t *testing.T) {
	c, b := deliverChat(t, "ask")
	armedDelivery(c)
	if c.m.deliver == nil {
		t.Fatal("delivery prompt did not open on an idle chat")
	}
	assert.Contains(t, ansi.Strip(c.m.prompt()), "task #1 finished — send results to the agent? [y/N/view]")

	c.submit("y")
	c.pump()
	assert.Eq(t, len(b.prov.Requests), 1)
	text := requestUser(t, b, 0)
	assert.Contains(t, text, "[background task #1 finished")
	assert.Contains(t, text, tasks.UntrustedNote)
	del := taskEvents(t, c.m.live.Path, core.EvTaskDelivered)
	assert.Eq(t, len(del), 1)
	assert.Eq(t, del[0]["via"], any("message"))
}

func TestDelivery_AskNKeepsHeld(t *testing.T) {
	c, b := deliverChat(t, "ask")
	armedDelivery(c)
	c.idle()
	c.submit("n")
	assert.Eq(t, len(b.prov.Requests), 0)
	assert.Eq(t, len(taskEvents(t, c.m.live.Path, core.EvTaskDelivered)), 0)
	assert.Eq(t, len(c.m.live.Tasks.Held()), 1)

	// The held result still rides the next plain message.
	c.submit("hello")
	c.pump()
	assert.Contains(t, requestUser(t, b, 0), "[background task #1 finished")
	assert.Contains(t, requestUser(t, b, 0), "hello")
}

func TestDelivery_AskNOfferReArmsWhileIdle(t *testing.T) {
	// Answering n dismisses the offer but re-arms delivery for the still
	// held results: the next idle moment offers them again rather than
	// leaving them unsent until the next finish or run.
	c, b := deliverChat(t, "ask")
	armedDelivery(c)
	c.idle()
	c.submit("n")
	assert.Eq(t, len(b.prov.Requests), 0)
	assert.Eq(t, len(c.m.live.Tasks.Held()), 1)
	if c.m.deliver != nil {
		t.Fatal("the offer itself must close on n")
	}
	assert.Eq(t, len(c.m.deliveryPending), 1) // parked behind the typing wait
	c.now = c.now.Add(time.Minute)
	c.update(parkedTickMsg{})
	if c.m.deliver == nil {
		t.Fatal("declined results are not re-offered once the owner is idle")
	}
}

func TestDelivery_AskNeverStealsDraft(t *testing.T) {
	c, _ := deliverChat(t, "ask")
	c.typeText("half a thought")
	armedDelivery(c)
	c.update(parkedTickMsg{})
	assert.Eq(t, c.m.input.Value(), "half a thought")
	for range len("half a thought") {
		c.key("backspace")
	}
	c.idle()
	if c.m.deliver == nil {
		t.Fatal("prompt did not open after the draft cleared")
	}
}

func TestDelivery_PlainMessageResolvesPrompt(t *testing.T) {
	// Parked offer: a draft in the box keeps it from opening (the resume
	// arm would have opened it on an idle chat).
	c, b := deliverChat(t, "ask")
	c.m.dismissDelivery() // close the offer the resume arm opened
	c.typeText("hello")
	finishWhileIdle(c)
	assert.Eq(t, c.m.deliver == nil, true) // parked behind the draft
	assert.Eq(t, len(c.m.deliveryPending), 1)

	c.key("enter") // the draft resolves the offer; the results ride it
	c.pump()
	assert.Eq(t, len(c.m.deliveryPending), 0)
	text := requestUser(t, b, 0)
	assert.Contains(t, text, "[background task #1 finished") // the offered result
	assert.Contains(t, text, "hello")
	// Both held results rode the message (the take-all prepend), once each.
	assert.Eq(t, len(taskEvents(t, c.m.live.Path, core.EvTaskDelivered)), 2)
}

func TestDelivery_AutoStartsTurnAfterIdle(t *testing.T) {
	// The resume arm fires as soon as the session opens idle: the held
	// result goes to the agent with no prompt.
	c, b := deliverChat(t, "auto")
	c.pump()
	assert.Eq(t, len(b.prov.Requests), 1)
	assert.Contains(t, requestUser(t, b, 0), "[background task #1 finished")
	assert.Contains(t, requestUser(t, b, 0), tasks.UntrustedNote)
	assert.Eq(t, len(taskEvents(t, c.m.live.Path, core.EvTaskDelivered)), 1)
	assert.NotContains(t, c.view(), "[y/N/view]")
}

func TestDelivery_AutoDraftHolds(t *testing.T) {
	// A fresh finish while a draft is in the box parks the auto run until
	// the draft clears; the resume arm's run is pumped away first.
	c, _ := deliverChat(t, "auto")
	c.pump()
	c.typeText("half a thought")
	finishWhileIdle(c)
	assert.Eq(t, c.m.running(), false)
	c.now = c.now.Add(time.Minute)
	c.update(parkedTickMsg{})
	assert.Eq(t, c.m.running(), false) // no run while the draft holds
	assert.Eq(t, c.m.input.Value(), "half a thought")
}

func TestDelivery_Never(t *testing.T) {
	c, b := deliverChat(t, "never")
	armedDelivery(c)
	c.idle()
	c.update(parkedTickMsg{})
	assert.Eq(t, len(b.prov.Requests), 0)
	assert.Eq(t, len(c.m.live.Tasks.Held()), 1)
	assert.NotContains(t, c.view(), "[y/N/view]")
}

func TestDelivery_MultipleResultsOnePrompt(t *testing.T) {
	b := newTestBackend(t, fake.Turn{Text: "ok"})
	b.tasks = true
	b.delivery = "ask"
	b.pending = []core.PendingTask{{ID: 1, Text: "r1"}, {ID: 3, Text: "r3"}}
	c := newTestChat(t, b)
	if c.m.deliver == nil {
		t.Fatal("no delivery offer")
	}
	assert.Contains(t, ansi.Strip(c.m.prompt()), "tasks #1, #3 finished")
	c.submit("y")
	c.pump()
	text := requestUser(t, b, 0)
	assert.Contains(t, text, "r1")
	assert.Contains(t, text, "r3")
	del := taskEvents(t, c.m.live.Path, core.EvTaskDelivered)
	assert.Eq(t, len(del), 2)
	assert.Eq(t, len(c.m.live.Tasks.Held()), 0)
}

func TestDelivery_FreeTextAnswerRunsAsMessage(t *testing.T) {
	// Not y and not n: the typed text is a plain message; the offer's
	// results ride it in front.
	c, b := deliverChat(t, "ask")
	armedDelivery(c)
	c.submit("please summarize the results")
	c.pump()
	assert.Eq(t, len(b.prov.Requests), 1)
	text := requestUser(t, b, 0)
	assert.Contains(t, text, "[background task #1 finished")
	assert.Contains(t, text, "please summarize the results")
	assert.Eq(t, len(taskEvents(t, c.m.live.Path, core.EvTaskDelivered)), 1)
}

func TestDelivery_CancelledTurnDoesNotRehold(t *testing.T) {
	c, _ := deliverChat(t, "ask")
	armedDelivery(c)
	c.idle()
	c.submit("y")
	c.key("esc")
	c.pumpUntil(func(tea.Msg) bool { return !c.m.running() })
	assert.Eq(t, len(c.m.deliveryPending), 0)
	assert.Eq(t, len(c.m.live.Tasks.Held()), 0) // delivered stays delivered
	assert.Eq(t, len(taskEvents(t, c.m.live.Path, core.EvTaskDelivered)), 1)
}

func TestDelivery_NewResultWhilePromptOpenStaysHeld(t *testing.T) {
	// The fake pending id stays clear of the ids the manager hands out.
	c, _ := openOffer(t, core.PendingTask{ID: 5, Text: "r5"})
	// A second result finishes while the prompt is open: not in its snapshot.
	_, err := c.m.live.Tasks.StartShell("echo two", 0, "owner")
	assert.NoErr(t, err)
	c.pumpUntil(func(tea.Msg) bool { return len(c.m.live.Tasks.Held()) == 2 })
	// answer y: only id 5 goes; the second result arms a fresh prompt.
	c.submit("y")
	c.pump()
	held := c.m.live.Tasks.Held()
	assert.Eq(t, len(held), 1)
	assert.Eq(t, held[0].ID, 1)
}

func TestDelivery_UntrustedFraming(t *testing.T) {
	c, b := deliverChat(t, "ask")
	armedDelivery(c)
	c.idle()
	c.submit("y")
	c.pump()
	assert.Contains(t, requestUser(t, b, 0), tasks.UntrustedNote)
}

func TestDelivery_SessionSwitchResolvesOffer(t *testing.T) {
	// A parked delivery offer (or an armed auto run) belongs to its
	// session: switching with /new must resolve it, not fire it against
	// the new session's manager.
	b := newTestBackend(t, fake.Turn{Text: "ok"}, fake.Turn{Text: "ok"})
	b.tasks = true
	b.delivery = "ask"
	b.pending = []core.PendingTask{{ID: 1, Text: heldTaskText}}
	c := newTestChat(t, b)
	armedDelivery(c)
	c.idle()
	if c.m.deliver == nil {
		t.Fatal("no delivery offer")
	}
	// Decline while typing recently, so the re-arm stays parked behind the
	// idle wait rather than re-opening: the offer is closed but armed.
	c.submit("n")
	assert.Eq(t, len(c.m.deliveryPending), 1)
	b.pending = nil // the fresh session starts with nothing held
	c.newSession()
	assert.Eq(t, c.m.deliver == nil, true)
	assert.Eq(t, len(c.m.deliveryPending), 0)
	assert.Eq(t, len(b.prov.Requests), 0)
}

// openedView is a viewer request the chat posted, with the file's content
// read while the view still holds it.
type openedView struct {
	msg  viewPageMsg
	text string
}

// startDeliveryView answers the open offer with v. The view command blocks
// until the viewer exits, so it runs on its own goroutine as under the
// program; the viewer request it posts is captured instead of executed.
func startDeliveryView(c *testChat) openedView {
	c.t.Helper()
	c.typeText("v")
	_, cmd := c.m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		c.t.Fatal("v at the offer returned no command")
	}
	go func() {
		if msg := cmd(); msg != nil {
			c.msgs <- msg
		}
	}()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case msg := <-c.msgs:
			if v, ok := msg.(viewPageMsg); ok {
				b, err := os.ReadFile(v.path)
				assert.NoErr(c.t, err)
				return openedView{msg: v, text: string(b)}
			}
			c.update(msg)
		case <-timeout:
			c.t.Fatal("no viewer request")
		}
	}
}

// finishDeliveryView reports the viewer's exit and pumps until the view
// command is done.
func finishDeliveryView(c *testChat, v openedView, err error) {
	c.t.Helper()
	v.msg.done <- err
	c.pumpUntil(func(msg tea.Msg) bool { _, ok := msg.(deliveryViewedMsg); return ok })
}

// assertNoViewer fails if a viewer request is posted; other posted
// messages (log events) are fed to the model.
func assertNoViewer(t *testing.T, c *testChat) {
	t.Helper()
	for {
		select {
		case msg := <-c.msgs:
			if _, ok := msg.(viewPageMsg); ok {
				t.Fatal("a viewer was opened")
			}
			c.update(msg)
		case <-time.After(50 * time.Millisecond):
			return
		}
	}
}

// openOffer is an ask-mode chat with its offer open for pending.
func openOffer(t *testing.T, pending ...core.PendingTask) (*testChat, *testBackend) {
	t.Helper()
	b := newTestBackend(t, fake.Turn{Text: "ok"})
	b.tasks = true
	b.delivery = "ask"
	b.pending = pending
	c := newTestChat(t, b)
	armedDelivery(c)
	c.idle()
	if c.m.deliver == nil {
		t.Fatal("no delivery offer")
	}
	return c, b
}

func TestDeliveryViewText_FiltersAndOrders(t *testing.T) {
	held := []core.PendingTask{{ID: 1, Text: "r1"}, {ID: 3, Text: "r3"}, {ID: 4, Text: "r4"}}
	assert.Eq(t, deliveryViewText(held, []int{3, 1}), "r1\n\nr3")
	assert.Eq(t, deliveryViewText(held, []int{9}), "")
}

func TestDelivery_ViewOpensResultsAndKeepsOffer(t *testing.T) {
	c, b := openOffer(t, core.PendingTask{ID: 1, Text: heldTaskText})
	assert.Contains(t, ansi.Strip(c.m.prompt()), "[y/N/view]")
	v := startDeliveryView(c)
	assert.Contains(t, v.text, "[background task #1 finished")
	finishDeliveryView(c, v, nil)
	if c.m.deliver == nil {
		t.Fatal("offer closed by a view")
	}
	assert.Eq(t, len(b.prov.Requests), 0)
	assert.Eq(t, len(c.m.live.Tasks.Held()), 1)
	assert.Eq(t, len(taskEvents(t, c.m.live.Path, core.EvTaskDelivered)), 0)
}

func TestDelivery_YesAfterViewDelivers(t *testing.T) {
	c, b := openOffer(t, core.PendingTask{ID: 1, Text: heldTaskText})
	finishDeliveryView(c, startDeliveryView(c), nil)
	c.submit("y")
	c.pump()
	assert.Eq(t, len(b.prov.Requests), 1)
	assert.Contains(t, requestUser(t, b, 0), "[background task #1 finished")
}

func TestDelivery_ViewTwoTasks(t *testing.T) {
	c, _ := openOffer(t, core.PendingTask{ID: 1, Text: "r1"}, core.PendingTask{ID: 3, Text: "r3"})
	v := startDeliveryView(c)
	assert.Contains(t, v.text, "r1")
	assert.Contains(t, v.text, "r3")
	finishDeliveryView(c, v, nil)
}

func TestDelivery_ViewSkipsResultAfterOffer(t *testing.T) {
	// The fake pending id stays clear of the ids the manager hands out.
	c, _ := openOffer(t, core.PendingTask{ID: 5, Text: "r5"})
	_, err := c.m.live.Tasks.StartShell("echo two", 0, "owner")
	assert.NoErr(t, err)
	c.pumpUntil(func(tea.Msg) bool { return len(c.m.live.Tasks.Held()) == 2 })
	v := startDeliveryView(c)
	assert.Contains(t, v.text, "r5")
	assert.NotContains(t, v.text, "echo two")
	finishDeliveryView(c, v, nil)
}

func TestDelivery_ViewNothingLeft(t *testing.T) {
	c, _ := openOffer(t, core.PendingTask{ID: 1, Text: heldTaskText})
	c.m.live.Tasks.Deliver("inject")
	c.submit("v")
	assert.Contains(t, c.printedText(), "nothing left to view: the results were already sent")
	assertNoViewer(t, c)
	if c.m.deliver == nil {
		t.Fatal("offer closed")
	}
}

func TestDelivery_ViewEditorErrorKeepsOffer(t *testing.T) {
	c, _ := openOffer(t, core.PendingTask{ID: 1, Text: heldTaskText})
	finishDeliveryView(c, startDeliveryView(c), errors.New("boom"))
	assert.Contains(t, c.printedText(), "could not open editor: boom")
	if c.m.deliver == nil {
		t.Fatal("offer closed by a viewer error")
	}
}

func TestDelivery_SecondViewWhileOpenIgnored(t *testing.T) {
	c, _ := openOffer(t, core.PendingTask{ID: 1, Text: heldTaskText})
	v := startDeliveryView(c)
	c.submit("v")
	assertNoViewer(t, c)
	finishDeliveryView(c, v, nil)
}

func TestDelivery_ViewedAfterSwitchDoesNotReopen(t *testing.T) {
	c, _ := openOffer(t, core.PendingTask{ID: 1, Text: heldTaskText})
	v := startDeliveryView(c)
	c.m.resolveDelivery()
	finishDeliveryView(c, v, nil)
	assert.Eq(t, c.m.deliver == nil, true)
	assert.Eq(t, c.m.deliverViewing, false)
}

func TestDelivery_EscAfterViewDismisses(t *testing.T) {
	c, _ := openOffer(t, core.PendingTask{ID: 1, Text: heldTaskText})
	finishDeliveryView(c, startDeliveryView(c), nil)
	c.key("esc")
	assert.Eq(t, c.m.deliver == nil, true)
	assert.Eq(t, len(c.m.live.Tasks.Held()), 1)
}
