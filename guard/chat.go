package guard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/providers"
)

const (
	chatMaxTokens = 1024
	chatEffort    = "low"
)

// Chat scores with an ordinary chat model that answers one JSON object.
type Chat struct {
	Provider providers.Provider
	Model    string
}

var _ Backend = (*Chat)(nil)

func chatSystem(p Prompt) string {
	var b strings.Builder
	b.WriteString(p.Intro)
	b.WriteString("Reply with exactly one JSON object and nothing else, " +
		"mapping each key below to a probability in [0, 1] that the answer is yes.\n")
	for _, q := range p.Questions {
		fmt.Fprintf(&b, "- %s: %s\n", q.Key, q.Instructions)
	}
	return b.String()
}

// Score asks the model one score per question. The text is sent only as a
// user message, never in the system prompt.
func (c *Chat) Score(ctx context.Context, p Prompt) (map[string]float64, string, core.GuardUsage, bool, error) {
	text, truncated := cutUTF8(p.Text, MaxTextBytes)
	req := providers.Request{
		Model:           c.Model,
		System:          chatSystem(p),
		MaxTokens:       chatMaxTokens,
		ReasoningEffort: chatEffort,
		Messages: []providers.Message{{
			Role:    providers.RoleUser,
			Content: []providers.ContentBlock{{Type: providers.BlockText, Text: p.Preamble + text}},
		}},
	}
	events, errc := c.Provider.Stream(ctx, req)
	var reply strings.Builder
	var usage core.GuardUsage
	for ev := range events {
		reply.WriteString(ev.Text)
		if ev.Usage != nil {
			usage.InputTokens = ev.Usage.PromptTokens
		}
	}
	if err := <-errc; err != nil {
		return nil, "", core.GuardUsage{}, false, err
	}
	scores, err := parseChatReply(reply.String(), p.Questions)
	if err != nil {
		return nil, "", core.GuardUsage{}, false, err
	}
	return scores, c.Model, usage, truncated, nil
}

func parseChatReply(s string, qs []Question) (map[string]float64, error) {
	raw := unfence(bytes.TrimSpace([]byte(s)))
	if len(raw) == 0 || raw[0] != '{' {
		return nil, errors.New("guard chat reply is not a JSON object")
	}
	// Pointers: a JSON null decodes to a nil, never to a 0 that reads as clean.
	var parsed map[string]*float64
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("guard chat reply parse: %w", err)
	}
	scores := make(map[string]float64, len(qs))
	for _, q := range qs {
		if v := parsed[q.Key]; v != nil {
			scores[q.Key] = *v
		}
	}
	for k, v := range parsed {
		if v == nil {
			return nil, fmt.Errorf("guard chat reply: %q is null", k)
		}
	}
	return scores, nil
}

const fence = "```"

// unfence returns the inside of a reply that is exactly one ``` or ```json
// fence, and any other reply unchanged for the strict parse to judge. Text
// outside the fence, a second fence or another tag leaves it unchanged, so
// it is still rejected.
func unfence(raw []byte) []byte {
	s := string(raw)
	if !strings.HasPrefix(s, fence) || !strings.HasSuffix(s, "\n"+fence) {
		return raw
	}
	open, body, ok := strings.Cut(s, "\n")
	if !ok {
		return raw
	}
	if tag := strings.TrimSpace(strings.TrimPrefix(open, fence)); tag != "" && !strings.EqualFold(tag, "json") {
		return raw
	}
	body = strings.TrimSuffix(body, fence)
	if strings.Contains(body, fence) {
		return raw
	}
	return bytes.TrimSpace([]byte(body))
}
