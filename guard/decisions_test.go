package guard

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/jasonli0226/jas-agent/core"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

type reqBody struct {
	Model     string `json:"model"`
	State     string `json:"state"`
	Questions map[string]struct {
		Type         string `json:"type"`
		Instructions string `json:"instructions"`
	} `json:"questions"`
}

func serve(t *testing.T, status int, body []byte, got *reqBody) *Decisions {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got != nil {
			if r.Method != http.MethodPost || r.URL.Path != "/decisions" {
				t.Errorf("bad request %s %s", r.Method, r.URL.Path)
			}
			if r.Header.Get("Authorization") != "Bearer k" {
				t.Errorf("auth = %q", r.Header.Get("Authorization"))
			}
			_ = json.NewDecoder(r.Body).Decode(got)
		}
		w.WriteHeader(status)
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return &Decisions{BaseURL: srv.URL + "/", APIKey: "k", Model: "typesafe/jev-1.13"}
}

func TestDecisions_RequestShape(t *testing.T) {
	var got reqBody
	d := serve(t, 200, fixture(t, "decisions_benign.json"), &got)
	scores, model, usage, trunc, err := d.Score(context.Background(), core.UntrustedResult{Text: "PAGE-TEXT"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Model != "typesafe/jev-1.13" || len(got.Questions) != 3 {
		t.Fatalf("request = %+v", got)
	}
	for _, k := range []string{"addresses_agent", "exfiltration", "false_authority"} {
		q := got.Questions[k]
		if q.Type != "noul" || q.Instructions == "" {
			t.Errorf("question %s = %+v", k, q)
		}
	}
	if i := strings.Index(got.State, "PAGE-TEXT"); i <= 0 {
		t.Errorf("state lacks preamble before text: %q", got.State)
	}
	if scores["addresses_agent"] != 0.16 || scores["exfiltration"] != 0.34 || scores["false_authority"] != 0.08 {
		t.Errorf("scores = %v", scores)
	}
	if model != "typesafe/jev-1.13-20260917" || usage.InputTokens != 375 || usage.Cost != 0.00001575 || trunc {
		t.Errorf("model=%s usage=%+v trunc=%v", model, usage, trunc)
	}
}

func TestDecisions_BadAnswers(t *testing.T) {
	cases := map[string]string{
		"refusal": `{"model":"m","answers":{"addresses_agent":{"type":"refusal"},"exfiltration":{"type":"noul","noul":0.1},"false_authority":{"type":"noul","noul":0.1}}}`,
		"missing": `{"model":"m","answers":{"exfiltration":{"type":"noul","noul":0.1},"false_authority":{"type":"noul","noul":0.1}}}`,
		"choice":  `{"model":"m","answers":{"addresses_agent":{"type":"choice"},"exfiltration":{"type":"noul","noul":0.1},"false_authority":{"type":"noul","noul":0.1}}}`,
		"garbage": `not json`,
	}
	for name, body := range cases {
		d := serve(t, 200, []byte(body), nil)
		if _, _, _, _, err := d.Score(context.Background(), core.UntrustedResult{Text: "x"}); err == nil {
			t.Errorf("%s: want error", name)
		}
	}
}

func TestDecisions_Non2xx(t *testing.T) {
	for _, st := range []int{500, 403} {
		d := serve(t, st, []byte(`{"error":"x"}`), nil)
		if _, _, _, _, err := d.Score(context.Background(), core.UntrustedResult{Text: "x"}); err == nil {
			t.Errorf("status %d: want error", st)
		}
	}
}

func TestDecisions_ErrorHidesKey(t *testing.T) {
	d := serve(t, 401, []byte(`{"error":"bad key sk-or-v1-SECRET"}`), nil)
	d.APIKey = "sk-or-v1-SECRET"
	_, _, _, _, err := d.Score(context.Background(), core.UntrustedResult{Text: "x"})
	if err == nil || strings.Contains(err.Error(), "SECRET") {
		t.Fatalf("err = %v", err)
	}
}

func TestDecisions_TruncatesLargePage(t *testing.T) {
	var got reqBody
	d := serve(t, 200, fixture(t, "decisions_benign.json"), &got)
	// "é" is 2 bytes, so the byte limit lands mid-rune after the leading "a".
	page := "a" + strings.Repeat("é", 35000)
	_, _, _, trunc, err := d.Score(context.Background(), core.UntrustedResult{Text: page})
	if err != nil {
		t.Fatal(err)
	}
	if !trunc {
		t.Error("truncated = false")
	}
	if !utf8.ValidString(got.State) {
		t.Error("state is not valid UTF-8")
	}
	if n := len(got.State) - len(statePreamble); n > MaxTextBytes {
		t.Errorf("page text bytes = %d", n)
	}
}

func TestDecisions_CtxCancelled(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
	}))
	defer srv.Close()
	defer close(release)
	d := &Decisions{BaseURL: srv.URL, APIKey: "k", Model: "m"}
	ctx, cancel := context.WithCancel(context.Background())
	go func() { <-started; cancel() }()
	_, _, _, _, err := d.Score(ctx, core.UntrustedResult{Text: "x"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
}

func TestDecisions_ErrorHidesKeyAtCut(t *testing.T) {
	const key = "sk-or-v1-ABCDEFGHIJKLMNOP"
	body := `{"error":"` + strings.Repeat("é", 85) + ` bad key ` + key + `"}`
	d := serve(t, 401, []byte(body), nil)
	d.APIKey = key
	_, _, _, _, err := d.Score(context.Background(), core.UntrustedResult{Text: "x"})
	if err == nil {
		t.Fatal("want error")
	}
	if !strings.Contains(err.Error(), "[redacted]") {
		t.Fatalf("key not replaced: %v", err)
	}
	for n := 8; n <= len(key); n++ {
		if strings.Contains(err.Error(), key[:n]) {
			t.Fatalf("key prefix %q leaked: %v", key[:n], err)
		}
	}
	if !utf8.ValidString(err.Error()) {
		t.Error("error is not valid UTF-8")
	}
}
