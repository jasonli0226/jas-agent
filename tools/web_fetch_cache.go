package tools

import (
	"net/url"
	"sync"
	"time"
)

const (
	fetchCacheTTL        = 15 * time.Minute
	fetchCacheMaxEntries = 64
)

// sharedFetchCache spans every session in the process, so a research
// subagent and the chat that started it reuse each other's pages.
var sharedFetchCache = NewFetchCache(fetchCacheTTL, fetchCacheMaxEntries)

// FetchCache holds successful web_fetch pages, already converted to text and
// capped at MaxBytes, so a hit reads the same as the fetch that filled it.
// Only 2xx responses are stored.
type FetchCache struct {
	mu      sync.Mutex
	ttl     time.Duration
	max     int
	now     func() time.Time
	entries map[string]fetchEntry
}

type fetchEntry struct {
	text    string
	origin  string
	expires time.Time
}

func NewFetchCache(ttl time.Duration, maxEntries int) *FetchCache {
	return &FetchCache{ttl: ttl, max: maxEntries, now: time.Now, entries: map[string]fetchEntry{}}
}

// fetchCacheKey drops the fragment: it is never sent, so it cannot change
// the page.
func fetchCacheKey(u *url.URL) string {
	c := *u
	c.Fragment, c.RawFragment = "", ""
	return c.String()
}

func (c *FetchCache) get(key string) (fetchEntry, bool) {
	if c == nil {
		return fetchEntry{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[key]
	if !ok {
		return fetchEntry{}, false
	}
	if !c.now().Before(e.expires) {
		delete(c.entries, key)
		return fetchEntry{}, false
	}
	return e, true
}

// put stores the page under every key that names it: the requested URL and,
// after a redirect, the final one.
func (c *FetchCache) put(text, origin string, keys ...string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	e := fetchEntry{text: text, origin: origin, expires: now.Add(c.ttl)}
	for _, k := range keys {
		if _, ok := c.entries[k]; !ok && len(c.entries) >= c.max {
			c.evict(now)
		}
		c.entries[k] = e
	}
}

// evict drops expired entries, or the one closest to expiry when none has.
func (c *FetchCache) evict(now time.Time) {
	oldest := ""
	for k, e := range c.entries {
		if !now.Before(e.expires) {
			delete(c.entries, k)
			continue
		}
		if oldest == "" || e.expires.Before(c.entries[oldest].expires) {
			oldest = k
		}
	}
	if len(c.entries) >= c.max && oldest != "" {
		delete(c.entries, oldest)
	}
}
