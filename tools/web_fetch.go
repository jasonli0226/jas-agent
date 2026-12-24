package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"

	"golang.org/x/net/html"

	"github.com/jasonli0226/jas-agent/core"
)

const (
	defaultFetchTimeout  = 30 * time.Second
	defaultFetchMaxBytes = 1 << 20 // 1 MiB
)

// WebFetch GETs a URL and returns the page as plain text (HTML stripped).
// It is ReadOnly: the only side effect is the HTTP GET (design §12.1).
type WebFetch struct {
	Client   *http.Client // nil → default with Timeout and the address guard
	Timeout  time.Duration
	MaxBytes int
	Cache    *FetchCache // nil → every call fetches
}

func (WebFetch) Name() string { return "web_fetch" }
func (WebFetch) Description() string {
	return "Fetch a URL over HTTP(S) and return the page body as plain text (HTML tags stripped, links kept as [text](url)). Use for documentation and public pages; not for authenticated or binary content."
}
func (WebFetch) Kind() core.Kind { return core.ReadOnly }

// UntrustedSource marks the output as remote text (core.UntrustedOutput).
func (WebFetch) UntrustedSource() string { return "web page" }
func (WebFetch) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{` +
		`"url":{"type":"string","description":"Absolute http(s) URL to fetch."}},` +
		`"required":["url"]}`)
}

func (t WebFetch) Call(ctx context.Context, p core.ExecPolicy, args json.RawMessage) (core.Result, error) {
	var a struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return errResult("invalid arguments: %v", err)
	}
	u, err := url.Parse(strings.TrimSpace(a.URL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errResult("web_fetch: url must be an absolute http(s) URL")
	}
	key := fetchCacheKey(u)
	if e, ok := t.Cache.get(key); ok {
		return core.Result{Output: Truncate([]byte(e.text), p.OutputLimit()), Origin: e.origin}, nil
	}
	timeout := t.Timeout
	if timeout <= 0 {
		timeout = defaultFetchTimeout
	}
	max := t.MaxBytes
	if max <= 0 {
		max = defaultFetchMaxBytes
	}
	client := t.Client
	if client == nil {
		client = &http.Client{Timeout: timeout, Transport: defaultFetchTransport()}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return errResult("web_fetch: %v", err)
	}
	req.Header.Set("User-Agent", "jas-web-fetch/1")
	req.Header.Set("Accept", "text/html,application/xhtml+xml,text/plain;q=0.9,*/*;q=0.8")

	resp, err := client.Do(req)
	if err != nil {
		if ok, cerr := cancelled(ctx, "web_fetch"); ok {
			return core.Result{}, cerr
		}
		if b, ok := isBlockedAddr(err); ok {
			return errResult("web_fetch: %v", b)
		}
		return errResult("web_fetch: %v", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, int64(max)+1))
	if err != nil {
		if ok, cerr := cancelled(ctx, "web_fetch"); ok {
			return core.Result{}, cerr
		}
		return errResult("web_fetch: read body: %v", err)
	}
	truncated := ""
	if len(body) > max {
		body = body[:max]
		truncated = fmt.Sprintf("\n[truncated: response capped at %d bytes]", max)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		// Never echo the remote body: it is untrusted text.
		host := u.Host
		if resp.Request != nil && resp.Request.URL != nil {
			host = resp.Request.URL.Host // the answering host, after redirects
		}
		return errResult("web_fetch: HTTP %d from %s", resp.StatusCode, host)
	}
	final := u
	if resp.Request != nil && resp.Request.URL != nil {
		final = resp.Request.URL
	}
	ct := resp.Header.Get("Content-Type")
	text := string(body)
	if looksLikeHTML(ct, body) {
		text = htmlToText(body, final)
	}
	text = strings.TrimSpace(text) + truncated
	origin := final.String()
	t.Cache.put(text, origin, key, fetchCacheKey(final))
	return core.Result{Output: Truncate([]byte(text), p.OutputLimit()), Origin: origin}, nil
}

func looksLikeHTML(ct string, body []byte) bool {
	ct = strings.ToLower(ct)
	if strings.Contains(ct, "html") {
		return true
	}
	if strings.Contains(ct, "text/plain") || strings.Contains(ct, "application/json") {
		return false
	}
	s := strings.TrimSpace(string(body))
	if len(s) > 256 {
		s = s[:256]
	}
	lower := strings.ToLower(s)
	return strings.Contains(lower, "<html") || strings.Contains(lower, "<!doctype html") || strings.Contains(lower, "<body")
}

// htmlToText strips tags to readable plain text, dropping script/style/noscript.
// Anchors become [text](href) with href resolved against base (or the page's
// <base href>) so the model can follow links it finds on the page.
func htmlToText(body []byte, base *url.URL) string {
	doc, err := html.Parse(strings.NewReader(string(body)))
	if err != nil {
		return string(body)
	}
	base = documentBase(doc, base)
	var b bytes.Buffer
	inLink := false
	// Inside a link, block breaks become spaces so [text](href) stays on one line.
	breakLine := func() {
		if inLink {
			if last := b.Bytes()[b.Len()-1]; last != '[' && last != ' ' {
				b.WriteByte(' ')
			}
		} else {
			b.WriteByte('\n')
		}
	}
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			switch strings.ToLower(n.Data) {
			case "script", "style", "noscript", "svg", "template":
				return
			case "a":
				if href := linkTarget(n, base); href != "" && !inLink {
					writeLink(&b, href, func() {
						inLink = true
						for c := n.FirstChild; c != nil; c = c.NextSibling {
							walk(c)
						}
						inLink = false
					})
					return
				}
			case "br", "hr":
				breakLine()
			case "p", "div", "section", "article", "header", "footer", "main",
				"li", "tr", "h1", "h2", "h3", "h4", "h5", "h6", "blockquote", "pre":
				if b.Len() > 0 {
					breakLine()
				}
			}
		}
		if n.Type == html.TextNode {
			t := strings.Map(func(r rune) rune {
				if unicode.IsSpace(r) {
					return ' '
				}
				return r
			}, n.Data)
			t = strings.TrimSpace(t)
			if t != "" {
				if b.Len() > 0 {
					last := b.Bytes()[b.Len()-1]
					if last != '\n' && last != ' ' && last != '[' {
						b.WriteByte(' ')
					}
				}
				b.WriteString(t)
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
		if n.Type == html.ElementNode {
			switch strings.ToLower(n.Data) {
			case "p", "div", "section", "article", "li", "tr",
				"h1", "h2", "h3", "h4", "h5", "h6", "blockquote", "pre":
				breakLine()
			}
		}
	}
	walk(doc)
	lines := strings.Split(b.String(), "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.Join(strings.Fields(line), " ")
		if line != "" {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n")
}

// writeLink wraps what body writes in [..](href), or leaves nothing when the
// anchor has no text (an image-only link would otherwise print "[](href)").
func writeLink(b *bytes.Buffer, href string, body func()) {
	if b.Len() > 0 {
		if last := b.Bytes()[b.Len()-1]; last != '\n' && last != ' ' {
			b.WriteByte(' ')
		}
	}
	start := b.Len()
	b.WriteByte('[')
	body()
	for b.Len() > start+1 && b.Bytes()[b.Len()-1] == ' ' {
		b.Truncate(b.Len() - 1)
	}
	if b.Len() == start+1 {
		b.Truncate(start)
		return
	}
	text := linkTextEscaper.Replace(string(b.Bytes()[start+1:]))
	b.Truncate(start + 1)
	b.WriteString(text)
	if strings.ContainsAny(href, "() ") {
		href = "<" + href + ">"
	}
	b.WriteString("](" + href + ")")
}

// linkTextEscaper keeps a bracket in the text from closing the link early.
var linkTextEscaper = strings.NewReplacer(`[`, `\[`, `]`, `\]`)

// linkTarget returns the anchor's absolute href, or "" for fragment-only
// links and schemes the model cannot fetch or should not see (javascript:).
func linkTarget(n *html.Node, base *url.URL) string {
	raw := strings.TrimSpace(attr(n, "href"))
	if raw == "" || strings.HasPrefix(raw, "#") {
		return ""
	}
	ref, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	if base != nil {
		ref = base.ResolveReference(ref)
	}
	switch ref.Scheme {
	case "http", "https", "mailto":
		return ref.String()
	}
	return ""
}

// documentBase applies the first <base href>, resolved against the page URL.
func documentBase(doc *html.Node, page *url.URL) *url.URL {
	var found *url.URL
	var find func(*html.Node)
	find = func(n *html.Node) {
		if found != nil {
			return
		}
		if n.Type == html.ElementNode && strings.EqualFold(n.Data, "base") {
			href := strings.TrimSpace(attr(n, "href"))
			if u, err := url.Parse(href); err == nil && href != "" {
				if page != nil {
					u = page.ResolveReference(u)
				}
				found = u
				return
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			find(c)
		}
	}
	find(doc)
	if found != nil && found.IsAbs() {
		return found
	}
	return page
}
