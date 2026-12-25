package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
)

var finishedLog = filepath.Join("..", "..", "receipt", "testdata", "spans", "finished.jsonl")

type otlpRequest struct {
	path, auth, contentType, body string
}

// otlpServer answers every request with status and reply and records them.
func otlpServer(t *testing.T, status int, reply string) (url string, got *[]otlpRequest) {
	t.Helper()
	got = &[]otlpRequest{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		*got = append(*got, otlpRequest{r.Method + " " + r.URL.Path, r.Header.Get("Authorization"), r.Header.Get("Content-Type"), string(body)})
		if status/100 == 3 {
			w.Header().Set("Location", "/elsewhere")
		}
		w.WriteHeader(status)
		io.WriteString(w, reply)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, got
}

func export(t *testing.T, env []string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	path, err := filepath.Abs(finishedLog)
	assert.NoErr(t, err)
	return runJas(t, env, append(append([]string{"export"}, args...), path)...)
}

func TestCLI_ExportSendsOneTrace(t *testing.T) {
	url, got := otlpServer(t, 200, `{"partialSuccess":{}}`)
	env := []string{otlpEndpointEnv + "=" + url + "/otlp/", otlpHeadersEnv + "=Authorization=Basic%20abc==,X-Scope=1"}
	out, errOut, code := export(t, env)
	assert.Eq(t, code, 0)
	assert.Eq(t, errOut, "")
	assert.Contains(t, out, ": 8 spans to 127.0.0.1")
	assert.Eq(t, len(*got), 1)
	req := (*got)[0]
	assert.Eq(t, req.path, "POST /otlp/v1/traces")
	assert.Eq(t, req.auth, "Basic abc==")
	assert.Eq(t, req.contentType, "application/json")
	assert.Contains(t, req.body, "execute_tool shell")
	assert.NotContains(t, req.body, "read hello")
	assert.NotContains(t, req.body, "shell-output")
}

func TestCLI_ExportContentWarns(t *testing.T) {
	url, got := otlpServer(t, 200, "")
	_, errOut, code := export(t, []string{otlpEndpointEnv + "=" + url}, "--content")
	assert.Eq(t, code, 0)
	assert.Contains(t, errOut, "warning: --content sends prompts")
	assert.Eq(t, strings.Count(errOut, "\n"), 1)
	assert.Contains(t, (*got)[0].body, "read hello")
	assert.Contains(t, (*got)[0].body, "shell-output")
}

func TestCLI_ExportAfterRun(t *testing.T) {
	home, id, _ := receiptRun(t)
	url, _ := otlpServer(t, 200, "")
	out, _, code := runJas(t, receiptEnv(home, otlpEndpointEnv+"="+url), "export", "latest")
	assert.Eq(t, code, 0)
	assert.Contains(t, out, "exported "+id+": 2 spans")
}

func TestCLI_ExportUsageErrors(t *testing.T) {
	url, got := otlpServer(t, 200, "")
	for name, tc := range map[string]struct {
		env  []string
		want string
	}{
		"no endpoint":    {nil, "no endpoint: set OTEL_EXPORTER_OTLP_ENDPOINT"},
		"not http":       {[]string{otlpEndpointEnv + "=localhost:4318"}, "not an http or https address"},
		"header":         {[]string{otlpEndpointEnv + "=" + url, otlpHeadersEnv + "=a=1,s3cret"}, "entry 2 is not name=value"},
		"header colon":   {[]string{otlpEndpointEnv + "=" + url, otlpHeadersEnv + "=Authorization: Basic s3cret="}, "entry 1 is not name=value"},
		"endpoint":       {[]string{otlpEndpointEnv + "=http://s3cret/part@localhost:4318"}, "not an http or https address"},
		"header line":    {[]string{otlpEndpointEnv + "=" + url, otlpHeadersEnv + "=a=s3cret%0Ab"}, "entry 1 is not name=value"},
		"header no name": {[]string{otlpEndpointEnv + "=" + url, otlpHeadersEnv + "=s3cret/jpwYXNz=="}, "entry 1 is not name=value"},
		"header control": {[]string{otlpEndpointEnv + "=" + url, otlpHeadersEnv + "=a=s3cret%01b"}, "entry 1 is not name=value"},
		"header value":   {[]string{otlpEndpointEnv + "=" + url, otlpHeadersEnv + "=a=s3cret%zz"}, "entry 1 is not name=value"},
	} {
		t.Run(name, func(t *testing.T) {
			_, errOut, code := export(t, tc.env, "--content")
			assert.Eq(t, code, 2)
			assert.Contains(t, errOut, tc.want)
			assert.NotContains(t, errOut, "s3cret")
			assert.NotContains(t, errOut, "warning")
		})
	}
	_, _, code := runJas(t, []string{otlpEndpointEnv + "=" + url}, "export", "no-such-session")
	assert.Eq(t, code, 2)
	_, _, code = runJas(t, []string{otlpEndpointEnv + "=" + url}, "export")
	assert.Eq(t, code, 2)
	assert.Eq(t, len(*got), 0)
}

func TestCLI_ExportFailures(t *testing.T) {
	for name, tc := range map[string]struct {
		status      int
		reply, want string
	}{
		"refused":         {401, "bad token s3cret/token", "failed: HTTP status 401 Unauthorized (exit 1)"},
		"unknown status":  {599, "", "failed: HTTP status 599 (exit 1)"},
		"web page":        {200, "<!DOCTYPE html><html>login</html>", "answered with a web page"},
		"redirect":        {302, "", "HTTP status 302 Found"},
		"rejected string": {200, `{"partialSuccess":{"rejectedSpans":"3","errorMessage":"Bearer s3cret\/token"}}`, "rejected 3 span(s) (exit 1)"},
		"too long":        {200, `{"partialSuccess":{"rejectedSpans":3,"errorMessage":"` + strings.Repeat("a", exportReplyMax) + `"}}`, "could not read the whole reply"},
		"rejected text":   {200, `{"partialSuccess":{"rejectedSpans":"Bearer s3cret"}}`, "rejected spans (exit 1)"},
		"rejected number": {200, `{"partialSuccess":{"rejectedSpans":3}}`, "rejected 3 span(s)"},
	} {
		t.Run(name, func(t *testing.T) {
			url, got := otlpServer(t, tc.status, tc.reply)
			out, errOut, code := export(t, []string{otlpEndpointEnv + "=" + url, otlpHeadersEnv + "=Authorization=Bearer%20s3cret/token"})
			assert.Eq(t, code, 1)
			assert.NotContains(t, errOut, "s3cret")
			assert.Eq(t, out, "")
			assert.Contains(t, errOut, tc.want)
			assert.Eq(t, len(*got), 1)
		})
	}
}

// Replies that net/http itself quotes in its errors, or that carry text in the
// status line.
func TestCLI_ExportHidesRawReplies(t *testing.T) {
	for name, tc := range map[string]struct{ reply, want string }{
		"status line":  {"HTTP/1.1 401 bad Bearer s3cret\r\nContent-Length: 0\r\n\r\n", "HTTP status 401 Unauthorized"},
		"not http":     {"Bearer s3cret\r\n\r\n", "no valid HTTP reply"},
		"stray bytes":  {"HTTP/1.1 401 No\r\nContent-Length: 0\r\n\r\nBearer s3cret", "HTTP status 401 Unauthorized"},
		"cut off":      {"HTTP/1.1 200 OK\r\nContent-Length: 99\r\n\r\n{\"partialSuccess\":{\"rejectedSpans\":3", "could not read the whole reply"},
		"bad location": {"HTTP/1.1 302 Found\r\nLocation: http://s3cret%zz\r\nContent-Length: 0\r\n\r\n", "no valid HTTP reply"},
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.Copy(io.Discard, r.Body)
				conn, _, err := w.(http.Hijacker).Hijack()
				if err != nil {
					t.Error(err)
					return
				}
				defer conn.Close()
				io.WriteString(conn, tc.reply)
			}))
			t.Cleanup(srv.Close)
			_, errOut, code := export(t, []string{otlpEndpointEnv + "=" + srv.URL})
			assert.Eq(t, code, 1)
			assert.Contains(t, errOut, tc.want)
			assert.NotContains(t, errOut, "s3cret")
		})
	}
}

func TestCLI_ExportUnreachable(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close()
	_, errOut, code := export(t, []string{otlpEndpointEnv + "=" + srv.URL})
	assert.Eq(t, code, 1)
	assert.Contains(t, errOut, "refused")
}
