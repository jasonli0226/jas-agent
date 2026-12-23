package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
	"github.com/jasonli0226/jas-agent/internal/testutil"
	"github.com/jasonli0226/jas-agent/providers/fake"
)

// A run with no terminal and no guard does not ask about a fetched page: the
// result carries the untrusted label and no approval event is emitted (#346).
func TestRun_WebResultLabeledNoPrompt(t *testing.T) {
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("hello from the page"))
	}))
	defer page.Close()
	// web_fetch refuses loopback, so the page server answers as a proxy for
	// a public address (#444).
	args, err := json.Marshal(map[string]string{"url": "http://203.0.113.10/"})
	assert.NoErr(t, err)
	url, _ := testutil.FakeOpenAI(t, []fake.Turn{
		{Calls: []fake.Call{{Name: "web_fetch", Args: string(args)}}},
		{Text: "done"},
	})
	out, errOut, code := runJas(t, []string{"JAS_MODEL=m", "JAS_BASE_URL=" + url, "JAS_API_KEY=k", "JAS_WEB_TOOLS=true", "HTTP_PROXY=" + page.URL},
		"run", "--json", "--approve", "mutating", "fetch it")
	assert.Eq(t, code, 0)
	var sawResult bool
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("bad line %q (stderr %q)", l, errOut)
		}
		assert.Eq(t, m["type"] == "approval", false)
		if m["type"] == "tool_result" {
			sawResult = true
			o, _ := m["output"].(string)
			assert.Eq(t, strings.HasPrefix(o, "[untrusted web page from 203.0.113.10"), true)
			assert.Contains(t, o, "hello from the page")
		}
	}
	if !sawResult {
		t.Fatalf("no tool_result event\n%s", out)
	}
}
