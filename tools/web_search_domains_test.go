package tools

import (
	"context"
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/internal/assert"
)

type recordingSearcher struct {
	res   []SearchResult
	query *string
	limit *int
}

func (recordingSearcher) Name() string { return "rec" }
func (s recordingSearcher) Search(_ context.Context, q string, limit int) ([]SearchResult, error) {
	*s.query, *s.limit = q, limit
	return s.res, nil
}

var domainHits = []SearchResult{
	{Title: "Go", URL: "https://go.dev/doc"},
	{Title: "Pkg", URL: "https://pkg.go.dev/net/http"},
	{Title: "SO", URL: "https://stackoverflow.com/q/1"},
	{Title: "Blog", URL: "https://blog.example.com/post"},
	{Title: "Apex", URL: "https://example.com/"},
	{Title: "Lookalike", URL: "https://notgo.dev/x"},
}

func searchWith(t *testing.T, args string) (core.Result, string, int) {
	t.Helper()
	var q string
	var limit int
	tl := WebSearch{Searchers: []Searcher{recordingSearcher{res: domainHits, query: &q, limit: &limit}}}
	return call(t, tl, core.ExecPolicy{}, args), q, limit
}

func TestWebSearch_AllowedDomainsKeepsDomainAndSubdomains(t *testing.T) {
	r, _, _ := searchWith(t, `{"query":"http","allowed_domains":["go.dev"]}`)
	assert.Eq(t, r.IsError, false)
	assert.Contains(t, r.Output, "https://go.dev/doc")
	assert.Contains(t, r.Output, "https://pkg.go.dev/net/http")
	assert.Eq(t, strings.Contains(r.Output, "stackoverflow"), false)
	assert.Eq(t, strings.Contains(r.Output, "notgo.dev"), false)
}

func TestWebSearch_WildcardMatchesSubdomainsOnly(t *testing.T) {
	r, _, _ := searchWith(t, `{"query":"x","allowed_domains":["*.example.com"]}`)
	assert.Eq(t, r.IsError, false)
	assert.Contains(t, r.Output, "https://blog.example.com/post")
	assert.Eq(t, strings.Contains(r.Output, "https://example.com/"), false)
}

func TestWebSearch_BlockedDomainsDropsMatches(t *testing.T) {
	r, _, _ := searchWith(t, `{"query":"x","blocked_domains":["STACKOVERFLOW.com","example.com"]}`)
	assert.Eq(t, r.IsError, false)
	assert.Contains(t, r.Output, "https://go.dev/doc")
	assert.Contains(t, r.Output, "https://notgo.dev/x")
	assert.Eq(t, strings.Contains(r.Output, "stackoverflow"), false)
	assert.Eq(t, strings.Contains(r.Output, "example.com"), false)
}

func TestWebSearch_DomainFiltersAreMutuallyExclusive(t *testing.T) {
	r, _, _ := searchWith(t, `{"query":"x","allowed_domains":["go.dev"],"blocked_domains":["a.com"]}`)
	assert.Eq(t, r.IsError, true)
	assert.Contains(t, r.Output, "not both")
}

func TestWebSearch_RejectsMalformedDomain(t *testing.T) {
	for _, d := range []string{`""`, `"https://go.dev"`, `"go.dev/doc"`, `"a.*.com"`, `"*"`} {
		r, _, _ := searchWith(t, `{"query":"x","allowed_domains":[`+d+`]}`)
		assert.Eq(t, r.IsError, true)
		assert.Contains(t, r.Output, "domain")
	}
}

func TestWebSearch_FilterOverFetchesAndTrimsToLimit(t *testing.T) {
	r, _, limit := searchWith(t, `{"query":"x","limit":1,"blocked_domains":["stackoverflow.com"]}`)
	assert.Eq(t, limit, 1*domainOverFetch)
	assert.Contains(t, r.Output, "https://go.dev/doc")
	assert.Eq(t, strings.Contains(r.Output, "pkg.go.dev"), false)
}

func TestWebSearch_NoFilterKeepsQueryAndLimit(t *testing.T) {
	_, q, limit := searchWith(t, `{"query":"x","limit":3}`)
	assert.Eq(t, q, "x")
	assert.Eq(t, limit, 3)
}

func TestWebSearch_SingleAllowedDomainAddsSiteOperator(t *testing.T) {
	_, q, _ := searchWith(t, `{"query":"net/http","allowed_domains":["*.go.dev"]}`)
	assert.Eq(t, q, "net/http site:go.dev")
	_, q, _ = searchWith(t, `{"query":"x","allowed_domains":["go.dev","golang.org"]}`)
	assert.Eq(t, q, "x")
}

func TestWebSearch_FilteredEmptyFallsThrough(t *testing.T) {
	tl := WebSearch{Searchers: []Searcher{
		stubSearcher{name: "a", res: []SearchResult{{Title: "SO", URL: "https://stackoverflow.com/q"}}},
		stubSearcher{name: "b", res: []SearchResult{{Title: "Go", URL: "https://go.dev"}}},
	}}
	r := call(t, tl, core.ExecPolicy{}, `{"query":"x","allowed_domains":["go.dev"]}`)
	assert.Eq(t, r.IsError, false)
	assert.Contains(t, r.Output, "provider: b")

	tl.Searchers = tl.Searchers[:1]
	r = call(t, tl, core.ExecPolicy{}, `{"query":"x","allowed_domains":["go.dev"]}`)
	assert.Eq(t, r.IsError, true)
	assert.Contains(t, r.Output, "a: no results matching the domain filter")
}

func TestWebSearch_SchemaListsDomainFilters(t *testing.T) {
	s := string(WebSearch{}.Schema())
	assert.Contains(t, s, `"allowed_domains"`)
	assert.Contains(t, s, `"blocked_domains"`)
}
