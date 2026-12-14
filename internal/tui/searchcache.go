package tui

import (
	"slices"
	"time"
)

// The search cache keeps each source's answer to a query for a while, so
// typing a query again (backspace, retype, alt+s twice, back from the
// installed screen) shows its results at once instead of asking every
// package manager again.
//
//   - younger than cacheFresh: shown as is, the source is not asked
//   - younger than cacheMaxAge: shown at once, and the source is asked
//     again in the background; its answer replaces the list quietly
//   - older: dropped
//
// Errors are never kept. A transaction clears everything, since what is
// installed (the ✓ and ↑ tags) has changed.

const (
	cacheFresh   = 2 * time.Minute
	cacheMaxAge  = 15 * time.Minute
	cacheEntries = 300 // per source and query; the oldest go first
)

type cacheKey struct {
	src          source
	query        string
	descriptions bool
}

type cacheEntry struct {
	items []item
	at    time.Time
}

// searchCache is shared by pointer: the model is copied on every update.
type searchCache struct {
	entries map[cacheKey]cacheEntry
}

func newSearchCache() *searchCache {
	return &searchCache{entries: map[cacheKey]cacheEntry{}}
}

// get returns the cached items and whether they are still fresh; ok is
// false when there is nothing usable.
func (c *searchCache) get(k cacheKey) (items []item, fresh, ok bool) {
	e, ok := c.entries[k]
	if !ok {
		return nil, false, false
	}
	age := time.Since(e.at)
	if age > cacheMaxAge {
		delete(c.entries, k)
		return nil, false, false
	}
	return e.items, age < cacheFresh, true
}

func (c *searchCache) put(k cacheKey, items []item) {
	c.entries[k] = cacheEntry{items: items, at: time.Now()}
	if len(c.entries) <= cacheEntries {
		return
	}
	// over the limit: drop expired entries, then the oldest
	type aged struct {
		k  cacheKey
		at time.Time
	}
	var all []aged
	for k, e := range c.entries {
		if time.Since(e.at) > cacheMaxAge {
			delete(c.entries, k)
			continue
		}
		all = append(all, aged{k, e.at})
	}
	slices.SortFunc(all, func(a, b aged) int { return a.at.Compare(b.at) })
	for i := 0; len(c.entries) > cacheEntries && i < len(all); i++ {
		delete(c.entries, all[i].k)
	}
}

func (c *searchCache) clear() { c.entries = map[cacheKey]cacheEntry{} }

// allFresh reports whether every source a search would ask has a fresh
// answer to query: then there is no reason to wait for typing to pause.
func (c *searchCache) allFresh(query string, descriptions bool, off [numSources]bool) bool {
	for s := range numSources {
		if off[s] {
			continue
		}
		if _, fresh, ok := c.get(cacheKey{s, query, descriptions}); !ok || !fresh {
			return false
		}
	}
	return true
}
