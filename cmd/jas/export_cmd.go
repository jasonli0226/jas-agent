package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/receipt"
)

const (
	exportUsage     = "usage: jas export [--content] <session-id|latest|path>"
	otlpEndpointEnv = "OTEL_EXPORTER_OTLP_ENDPOINT"
	otlpHeadersEnv  = "OTEL_EXPORTER_OTLP_HEADERS"
	exportTimeout   = 30 * time.Second
	exportReplyMax  = 64 << 10
)

// exportCmd sends one session log to an OpenTelemetry endpoint. It is the
// only command that sends a log anywhere, and only when the user runs it.
func exportCmd(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("export", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	content := fs.Bool("content", false, "also send messages, tool arguments and tool output")
	if err := fs.Parse(args); err != nil || fs.NArg() != 1 {
		return usageErr(exportUsage)
	}
	endpoint, err := otlpTracesURL(os.Getenv(otlpEndpointEnv))
	if err != nil {
		return err
	}
	headers, err := otlpHeaders(os.Getenv(otlpHeadersEnv))
	if err != nil {
		return err
	}
	home, err := settingsHome()
	if err != nil {
		return err
	}
	path, err := receipt.Resolve(home, fs.Arg(0))
	if err != nil {
		return &core.ExitError{Code: core.ExitUsage, Reason: err.Error()}
	}
	f, err := os.Open(path)
	if err != nil {
		return &core.ExitError{Code: core.ExitUsage, Reason: err.Error()}
	}
	defer f.Close()

	var redact func(string) string
	if *content {
		// The log was redacted when written; it runs again because the text
		// is about to leave the machine.
		redact = errorRedactor().Redact
	}
	x, err := receipt.Spans(f, redact)
	if err != nil {
		return &core.ExitError{Code: core.ExitFailure, Reason: fmt.Sprintf("%s: %v", path, err)}
	}
	if x.UnreadableLines > 0 {
		fmt.Fprintf(stderr, "jas: skipped %d unreadable line(s) in %s\n", x.UnreadableLines, path)
	}
	if *content {
		fmt.Fprintf(stderr, "jas: warning: --content sends prompts, replies, tool arguments and tool output to %s; redaction can miss a secret\n", endpoint.Host)
	}
	if err := postOTLP(ctx, endpoint, headers, x.Body); err != nil {
		if ctx.Err() != nil {
			return &core.ExitError{Code: core.ExitInterrupted, Reason: "interrupted"}
		}
		return &core.ExitError{Code: core.ExitFailure, Reason: core.SanitizeLine(fmt.Sprintf("export to %s failed: %v", endpoint.Host, err))}
	}
	name, note := x.SessionID, ""
	if name == "" {
		name = path
	}
	if x.Incomplete {
		note = " (incomplete: no session_ended)"
	}
	printSanitized(stdout, func(w io.Writer) {
		fmt.Fprintf(w, "exported %s: %d spans to %s%s\n", name, x.Spans, endpoint.Host, note)
	})
	return nil
}

// otlpTracesURL is the traces address under the base endpoint. Errors never
// quote the value: it can carry credentials. An "@" without user info means a
// password with an unescaped "/", which would make part of it the host.
func otlpTracesURL(base string) (*url.URL, error) {
	if strings.TrimSpace(base) == "" {
		return nil, usageErr("no endpoint: set %s to an OTLP/HTTP address, for example http://localhost:4318", otlpEndpointEnv)
	}
	u, err := url.Parse(strings.TrimSpace(base))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || (u.User == nil && strings.Contains(base, "@")) {
		return nil, usageErr("%s is not an http or https address, for example http://localhost:4318", otlpEndpointEnv)
	}
	return u.JoinPath("v1", "traces"), nil
}

// headerName is an HTTP token, the only form a header name can have.
var headerName = regexp.MustCompile("^[A-Za-z0-9!#$%&'*+.^_`|~-]+$")

// otlpHeaders parses "name=value,name=value" with percent-encoded values, as
// the OpenTelemetry specification defines it. Errors never quote the value.
func otlpHeaders(s string) (http.Header, error) {
	h := http.Header{}
	for i, pair := range strings.Split(s, ",") {
		if strings.TrimSpace(pair) == "" {
			continue
		}
		name, value, ok := strings.Cut(pair, "=")
		name = strings.TrimSpace(name)
		value, err := url.PathUnescape(strings.TrimSpace(value))
		if !ok || err != nil || !headerName.MatchString(name) || strings.ContainsFunc(value, unicode.IsControl) {
			return nil, usageErr("%s: entry %d is not name=value with a percent-encoded value", otlpHeadersEnv, i+1)
		}
		h.Set(name, value)
	}
	return h, nil
}

// postOTLP sends body once. Its errors never quote the endpoint's reply, which
// can echo a credential in many forms: they give the status and the count.
func postOTLP(ctx context.Context, u *url.URL, headers http.Header, body []byte) error {
	ctx, cancel := context.WithTimeout(ctx, exportTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(body))
	if err != nil {
		return errors.New("invalid request")
	}
	req.Header = headers
	req.Header.Set("Content-Type", "application/json")
	// Without keep-alive net/http cannot log stray reply bytes to stderr.
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DisableKeepAlives = true
	// A followed redirect can turn the POST into a GET that answers 200 with
	// nothing stored, and would pass custom auth headers to another host.
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return connectionError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return errors.New(strings.TrimSpace(fmt.Sprintf("HTTP status %d %s", resp.StatusCode, http.StatusText(resp.StatusCode))))
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, exportReplyMax+1))
	if err != nil || len(raw) > exportReplyMax {
		return errors.New("could not read the whole reply, so the trace may not be stored")
	}
	if strings.HasPrefix(strings.ToLower(resp.Header.Get("Content-Type")), "text/html") || bytes.HasPrefix(bytes.TrimSpace(raw), []byte("<")) {
		return errors.New("the address answered with a web page, not an OTLP reply")
	}
	return rejectedSpans(raw)
}

// connectionError keeps the reason for failures below HTTP. Other errors can
// quote what the endpoint sent, such as a malformed status line.
func connectionError(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	var ne net.Error
	var ce *tls.CertificateVerificationError
	if errors.As(err, &ne) || errors.As(err, &ce) || errors.Is(err, http.ErrSchemeMismatch) {
		return err
	}
	return errors.New("no valid HTTP reply")
}

// rejectedSpans reports a partial success, which OTLP answers with 200.
func rejectedSpans(reply []byte) error {
	var r struct {
		PartialSuccess struct {
			// int64 is a string in proto JSON; some servers send a number.
			Rejected json.RawMessage `json:"rejectedSpans"`
		} `json:"partialSuccess"`
	}
	if json.Unmarshal(reply, &r) != nil {
		return nil // the status already said 2xx; the body is optional
	}
	n := strings.Trim(string(r.PartialSuccess.Rejected), `"`)
	if n == "" || n == "0" || n == "null" {
		return nil
	}
	if _, err := strconv.ParseInt(n, 10, 64); err != nil {
		return errors.New("the endpoint rejected spans")
	}
	return fmt.Errorf("the endpoint rejected %s span(s)", n)
}
