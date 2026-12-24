package tools

import (
	"fmt"
	"net/url"
	"strings"
)

// domainOverFetch multiplies the provider limit when a domain filter is set,
// since filtering runs after the provider and would otherwise eat the budget.
const domainOverFetch = 3

// domainFilter keeps or drops search results by URL hostname. A bare pattern
// matches the domain and its subdomains; "*.d" matches subdomains of d only.
type domainFilter struct {
	patterns []string
	allow    bool
}

func newDomainFilter(allowed, blocked []string) (*domainFilter, error) {
	if len(allowed) > 0 && len(blocked) > 0 {
		return nil, fmt.Errorf("set allowed_domains or blocked_domains, not both")
	}
	raw, allow := blocked, false
	if len(allowed) > 0 {
		raw, allow = allowed, true
	}
	if len(raw) == 0 {
		return nil, nil
	}
	patterns := make([]string, 0, len(raw))
	for _, d := range raw {
		p, err := normalizeDomainPattern(d)
		if err != nil {
			return nil, err
		}
		patterns = append(patterns, p)
	}
	return &domainFilter{patterns: patterns, allow: allow}, nil
}

func normalizeDomainPattern(d string) (string, error) {
	p := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(d)), ".")
	base := strings.TrimPrefix(p, "*.")
	if base == "" || strings.ContainsAny(base, "*/:?#@ ") || !strings.Contains(base, ".") {
		return "", fmt.Errorf("invalid domain %q: want a hostname like example.com or *.example.com", d)
	}
	return p, nil
}

func (f *domainFilter) keep(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil || u.Hostname() == "" {
		return !f.allow
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	for _, p := range f.patterns {
		if domainMatches(host, p) {
			return f.allow
		}
	}
	return !f.allow
}

func domainMatches(host, pattern string) bool {
	if base, ok := strings.CutPrefix(pattern, "*."); ok {
		return strings.HasSuffix(host, "."+base)
	}
	return host == pattern || strings.HasSuffix(host, "."+pattern)
}

func (f *domainFilter) apply(res []SearchResult, limit int) []SearchResult {
	out := make([]SearchResult, 0, limit)
	for _, r := range res {
		if f.keep(r.URL) {
			out = append(out, r)
			if len(out) >= limit {
				break
			}
		}
	}
	return out
}

// query narrows a single allowed domain at the provider with site:, which
// both SearXNG and DuckDuckGo honour; apply still enforces the filter.
func (f *domainFilter) query(q string) string {
	if f == nil || !f.allow || len(f.patterns) != 1 {
		return q
	}
	return q + " site:" + strings.TrimPrefix(f.patterns[0], "*.")
}
