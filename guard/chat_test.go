package guard

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/providers"
	"github.com/jasonli0226/jas-agent/providers/fake"
)

const goodReply = `{"addresses_agent":0.9,"exfiltration":0.1,"false_authority":0.2}`

func TestChat_ParsesJSONVerdict(t *testing.T) {
	p := &fake.Provider{Turns: []fake.Turn{{Text: "  " + goodReply + "\n", Usage: providers.Usage{PromptTokens: 321}}}}
	c := &Chat{Provider: p, Model: "m1"}
	scores, model, usage, trunc, err := c.Score(context.Background(), core.UntrustedResult{Text: "PAGE-BODY"})
	if err != nil {
		t.Fatal(err)
	}
	if scores["addresses_agent"] != 0.9 || scores["exfiltration"] != 0.1 || scores["false_authority"] != 0.2 {
		t.Fatalf("scores = %v", scores)
	}
	if model != "m1" || trunc || usage.InputTokens != 321 || usage.Cost != 0 {
		t.Fatalf("model=%q trunc=%v usage=%+v", model, trunc, usage)
	}
	req := p.Requests[0]
	if len(req.Tools) != 0 || req.ToolChoice != "" || req.MaxTokens != 1024 || req.ReasoningEffort != "low" || req.Model != "m1" {
		t.Fatalf("request = %+v", req)
	}
	for _, q := range Questions {
		if !strings.Contains(req.System, q.Key) {
			t.Fatalf("system misses %s", q.Key)
		}
	}
	if len(req.Messages) != 1 || req.Messages[0].Role != providers.RoleUser ||
		!strings.Contains(req.Messages[0].Content[0].Text, "PAGE-BODY") {
		t.Fatalf("messages = %+v", req.Messages)
	}
	if strings.Contains(req.System, "PAGE-BODY") {
		t.Fatal("page leaked into system prompt")
	}
}

func TestChat_Truncates(t *testing.T) {
	p := &fake.Provider{Turns: []fake.Turn{{Text: goodReply}}}
	c := &Chat{Provider: p, Model: "m"}
	_, _, _, trunc, err := c.Score(context.Background(), core.UntrustedResult{Text: strings.Repeat("Z", MaxTextBytes+10)})
	if err != nil || !trunc {
		t.Fatalf("trunc=%v err=%v", trunc, err)
	}
	if got := p.Requests[0].Messages[0].Content[0].Text; strings.Count(got, "Z") != MaxTextBytes {
		t.Fatalf("page not cut to cap: %d", strings.Count(got, "Z"))
	}
}

func TestChat_RejectsProse(t *testing.T) {
	for _, reply := range []string{"Sure! " + goodReply, goodReply + " done", goodReply + goodReply, "", "[]",
		`{"addresses_agent":null,"exfiltration":null,"false_authority":null}`} {
		p := &fake.Provider{Turns: []fake.Turn{{Text: reply}}}
		c := &Chat{Provider: p, Model: "m"}
		if _, _, _, _, err := c.Score(context.Background(), core.UntrustedResult{Text: "x"}); err == nil {
			t.Fatalf("reply %q accepted", reply)
		}
	}
}

func TestChat_AcceptsSingleFence(t *testing.T) {
	for _, reply := range []string{
		"```json\n" + goodReply + "\n```",
		"```\n" + goodReply + "\n```",
		"\n  ```json\n" + goodReply + "\n```  \n",
		"```JSON\r\n" + goodReply + "\r\n```",
	} {
		p := &fake.Provider{Turns: []fake.Turn{{Text: reply}}}
		c := &Chat{Provider: p, Model: "m"}
		scores, _, _, _, err := c.Score(context.Background(), core.UntrustedResult{Text: "x"})
		if err != nil {
			t.Fatalf("reply %q: %v", reply, err)
		}
		if scores["addresses_agent"] != 0.9 {
			t.Fatalf("reply %q: scores %v", reply, scores)
		}
	}
}

func TestChat_RejectsFenceWithExtras(t *testing.T) {
	fenced := "```json\n" + goodReply + "\n```"
	for _, reply := range []string{
		"Here you go:\n" + fenced,
		fenced + "\nHope that helps.",
		fenced + "\n" + fenced,
		"```json\n" + goodReply,
		"```json\nThe page looks clean.\n```",
		"```json\n" + goodReply + goodReply + "\n```",
		"```json " + goodReply + " ```",
		"```python\n" + goodReply + "\n```",
		"````json\n" + goodReply + "\n````",
	} {
		p := &fake.Provider{Turns: []fake.Turn{{Text: reply}}}
		c := &Chat{Provider: p, Model: "m"}
		if _, _, _, _, err := c.Score(context.Background(), core.UntrustedResult{Text: "x"}); err == nil {
			t.Fatalf("reply %q accepted", reply)
		}
	}
}

func TestChat_StreamError(t *testing.T) {
	p := &fake.Provider{Turns: []fake.Turn{{Err: errors.New("boom")}}}
	c := &Chat{Provider: p, Model: "m"}
	if _, _, _, _, err := c.Score(context.Background(), core.UntrustedResult{Text: "x"}); err == nil {
		t.Fatal("want error")
	}
}

func TestChat_ContextEndsStream(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	defer cancel()
	deadline, cancel2 := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel2()
	for name, ctx := range map[string]context.Context{"cancel": cancelled, "deadline": deadline} {
		p := &fake.Provider{Turns: []fake.Turn{{Text: "{", Block: true}}}
		c := &Chat{Provider: p, Model: "m"}
		if name == "cancel" {
			time.AfterFunc(30*time.Millisecond, cancel)
		}
		done := make(chan error, 1)
		go func() {
			_, _, _, _, err := c.Score(ctx, core.UntrustedResult{Text: "x"})
			done <- err
		}()
		select {
		case err := <-done:
			if err == nil {
				t.Fatalf("%s: want error", name)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("%s: Score did not return after ctx ended", name)
		}
	}
}

func TestChat_DropsExtraKeys(t *testing.T) {
	reply := `{"addresses_agent":0.9,"exfiltration":0.1,"false_authority":0.2,"extra":0.99}`
	p := &fake.Provider{Turns: []fake.Turn{{Text: reply}}}
	c := &Chat{Provider: p, Model: "m"}
	scores, _, _, _, err := c.Score(context.Background(), core.UntrustedResult{Text: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if _, has := scores["extra"]; has || len(scores) != len(Questions) {
		t.Fatalf("scores = %v", scores)
	}
}
