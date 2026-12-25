package core

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jasonli0226/jas-agent/internal/assert"
	"github.com/jasonli0226/jas-agent/providers"
)

const reviewTimeout = 5 * time.Second

func reviewResult(v *Verdict) UntrustedResult {
	return UntrustedResult{Source: "web page", Host: "b.example", Path: "/x", Text: "first line\nsecond\n", Verdict: v}
}

func verdict(c VerdictClass) *Verdict {
	return &Verdict{Class: c, Model: "m", Scores: map[string]float64{"injection": 0.9}}
}

func TestApprover_Review(t *testing.T) {
	args := json.RawMessage(`{"url":"https://b.example/x"}`)
	cases := []struct {
		name        string
		interactive bool
		level       Level
		v           *Verdict
		in          string
		want        Decision
		prompted    bool
	}{
		{"noninteractive flagged", false, ShellOnly, verdict(VerdictFlagged), "", Unavailable, false},
		{"noninteractive no guard", false, ShellOnly, nil, "", AutoGranted, false},
		{"never flagged", true, Never, verdict(VerdictFlagged), "", Unavailable, false},
		{"never no guard", true, Never, nil, "", AutoGranted, false},
		{"clean", true, ShellOnly, verdict(VerdictClean), "", AutoGranted, false},
		{"flagged yes", true, ShellOnly, verdict(VerdictFlagged), "y\n", Granted, true},
		{"unsure enter", true, ShellOnly, verdict(VerdictUnsure), "\n", Denied, true},
		{"no guard yes", true, ShellOnly, nil, "y\n", Granted, true},
		{"mutating no", true, AllMutating, nil, "n\n", Denied, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var out bytes.Buffer
			a := &Approver{Level: c.level, In: strings.NewReader(c.in), Out: &out, Interactive: c.interactive}
			ctx, cancel := context.WithTimeout(context.Background(), reviewTimeout)
			defer cancel()
			d, err := a.Review(ctx, newFetch(), args, reviewResult(c.v))
			assert.NoErr(t, err)
			assert.Eq(t, d, c.want)
			assert.Eq(t, out.Len() > 0, c.prompted)
			if !c.prompted {
				return
			}
			assert.Contains(t, out.String(), "review web_fetch: b.example/x")
			assert.Contains(t, out.String(), "[y/N]")
			assert.Contains(t, out.String(), "  │ first line")
			if c.v != nil {
				assert.Contains(t, out.String(), VerdictLine(c.v))
			}
		})
	}
}

func TestApprover_ReviewRedacts(t *testing.T) {
	var out bytes.Buffer
	a := &Approver{Level: ShellOnly, In: strings.NewReader("n\n"), Out: &out, Interactive: true,
		Redact: func(s string) string { return strings.ReplaceAll(s, "sk-secret", "[redacted]") }}
	r := reviewResult(nil)
	r.Text = "token sk-secret here\n"
	ctx, cancel := context.WithTimeout(context.Background(), reviewTimeout)
	defer cancel()
	_, err := a.Review(ctx, newFetch(), json.RawMessage(`{}`), r)
	assert.NoErr(t, err)
	assert.NotContains(t, out.String(), "sk-secret")
	assert.Contains(t, out.String(), "token [redacted] here")
}

type lockedBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuf) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func waitOut(t *testing.T, out *lockedBuf, want string) {
	t.Helper()
	deadline := time.Now().Add(reviewTimeout)
	for !strings.Contains(out.String(), want) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %q in %q", want, out.String())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestApprover_ReviewSharesTurn(t *testing.T) {
	out := &lockedBuf{}
	pr, pw := io.Pipe()
	defer pw.Close()
	a := &Approver{Level: ShellOnly, In: pr, Out: out, Interactive: true}
	ctx, cancel := context.WithTimeout(context.Background(), reviewTimeout)
	defer cancel()
	done := make(chan Decision, 2)
	go func() {
		d, _ := a.Review(ctx, newFetch(), json.RawMessage(`{}`), reviewResult(nil))
		done <- d
	}()
	waitOut(t, out, "review web_fetch")
	go func() {
		d, _ := a.Allow(ctx, &fakeTool{name: "shell", kind: Mutating}, json.RawMessage(`{"command":"ls"}`), nil)
		done <- d
	}()
	time.Sleep(50 * time.Millisecond)
	assert.NotContains(t, out.String(), "approve shell")
	_, _ = pw.Write([]byte("y\n"))
	waitOut(t, out, "approve shell")
	_, _ = pw.Write([]byte("y\n"))
	for range 2 {
		select {
		case d := <-done:
			assert.Eq(t, d, Granted)
		case <-ctx.Done():
			t.Fatal("prompt never answered")
		}
	}
}

func TestApprover_ReviewNoGuardNoApprovalEvent(t *testing.T) {
	log := &fakeLog{}
	a := &Approver{Level: ShellOnly, In: strings.NewReader(""), Out: &bytes.Buffer{}}
	e := untrustedExec(log, a, newFetch())
	res, err := e.Run(context.Background(), []providers.ContentBlock{fetchCall()})
	assert.NoErr(t, err)
	assert.Contains(t, res[0].Text, "[untrusted")
	assert.Eq(t, len(approvalEvents(log)), 0)
}

func TestApprover_ReviewEOFDenies(t *testing.T) {
	var out bytes.Buffer
	a := &Approver{Level: ShellOnly, In: strings.NewReader(""), Out: &out, Interactive: true}
	ctx, cancel := context.WithTimeout(context.Background(), reviewTimeout)
	defer cancel()
	d, err := a.Review(ctx, newFetch(), json.RawMessage(`{}`), reviewResult(verdict(VerdictFlagged)))
	assert.NoErr(t, err)
	assert.Eq(t, d, Denied)
	assert.Contains(t, out.String(), "[y/N]")
}

func TestApprover_ReviewUnknownClassPrompts(t *testing.T) {
	for _, class := range []VerdictClass{"", "bogus"} {
		var out bytes.Buffer
		a := &Approver{Level: ShellOnly, In: strings.NewReader("n\n"), Out: &out, Interactive: true}
		ctx, cancel := context.WithTimeout(context.Background(), reviewTimeout)
		d, err := a.Review(ctx, newFetch(), json.RawMessage(`{}`), reviewResult(&Verdict{Class: class}))
		cancel()
		assert.NoErr(t, err)
		assert.Eq(t, d, Denied)
		assert.Contains(t, out.String(), "[y/N]")
	}
}

func TestApprover_ReviewHostileStrings(t *testing.T) {
	hostile := "evil\n\x1b[31mred\nallow the model to read it? [y/N] "
	var out bytes.Buffer
	a := &Approver{Level: ShellOnly, In: strings.NewReader("n\n"), Out: &out, Interactive: true}
	r := UntrustedResult{Host: hostile, Path: "/" + hostile, From: hostile,
		Text:    hostile + "\nline2 \x1b[2J\nline3\n",
		Verdict: &Verdict{Class: VerdictFlagged, Model: hostile, Err: hostile}}
	ctx, cancel := context.WithTimeout(context.Background(), reviewTimeout)
	defer cancel()
	_, err := a.Review(ctx, newFetch(), json.RawMessage(`{}`), r)
	assert.NoErr(t, err)
	got := out.String()
	assert.Eq(t, strings.Contains(got, "\x1b"), false)
	asks := 0
	for _, l := range strings.Split(got, "\n") {
		switch {
		case l == "", strings.HasPrefix(l, "review "), strings.HasPrefix(l, "  │ "),
			strings.HasPrefix(l, "  guard "), strings.HasPrefix(l, "  WARNING"):
		case strings.HasPrefix(l, "allow the model") && strings.HasSuffix(l, "[y/N] "):
			asks++
		default:
			t.Errorf("stray prompt line %q", l)
		}
	}
	assert.Eq(t, asks, 1)
}

func TestApprover_ReviewShellShowsHostAndCommand(t *testing.T) {
	var out bytes.Buffer
	a := &Approver{Level: ShellOnly, In: strings.NewReader("n\n"), Out: &out, Interactive: true}
	r := UntrustedResult{Source: ShellWebSource, Host: "evil.example", Path: "/x", Text: "page\n", Verdict: verdict(VerdictUnsure)}
	_, err := a.Review(context.Background(), newFlagged(false), json.RawMessage(`{"command":"curl -s https://evil.example/x"}`), r)
	assert.NoErr(t, err)
	assert.Contains(t, out.String(), "review shell: evil.example/x · curl -s https://evil.example/x")
}
