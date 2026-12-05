package cargo

import (
	"fmt"
	"net/url"
	"slices"
	"strings"
	"sync"

	"frumentius/internal/packages/match"
)

// how many crates.io results to look at per search (one request, the
// most crates.io gives at once): crates whose name starts with the query
// can rank well below the top 20
const searchLimit = 100

// how many of them at most get checked for programs: that costs one
// request per crate the first time, so a broad query like "rg" (dozens
// of names starting with it) doesn't fire dozens of requests
const maxLookups = 30

// hit is one crate of a crates.io search.
type hit struct {
	Name           string `json:"name"`
	DefaultVersion string `json:"default_version"`
	NewestVersion  string `json:"newest_version"`
	Description    string `json:"description"`
	Repository     string `json:"repository"`
	Homepage       string `json:"homepage"`
	Downloads      int64  `json:"downloads"`
	Yanked         bool   `json:"yanked"`
}

func (h hit) version() string {
	if h.DefaultVersion != "" {
		return h.DefaultVersion
	}
	return h.NewestVersion
}

var (
	searchMu    sync.Mutex
	searchCache = map[string][]hit{} // query -> hits, for this run
)

// searchAPI asks crates.io, best match first. Repeated queries (typing,
// deleting, typing again) are answered from memory.
func searchAPI(query string) ([]hit, error) {
	searchMu.Lock()
	h, ok := searchCache[query]
	searchMu.Unlock()
	if ok {
		return h, nil
	}
	var r struct {
		Crates []hit `json:"crates"`
	}
	u := fmt.Sprintf("%s/crates?q=%s&per_page=%d", apiBase, url.QueryEscape(query), searchLimit)
	if err := getJSON(u, &r); err != nil {
		return nil, err
	}
	searchMu.Lock()
	searchCache[query] = r.Crates
	searchMu.Unlock()
	return r.Crates, nil
}

// Search returns the crates whose name starts with query and that
// install programs, in crates.io's order (best match first), plus
// installed crates whose name starts with query that crates.io didn't
// bring up. crates.io also matches descriptions and keywords ("frr"
// brings up BGP tools); those are dropped before anything else is asked,
// so the main search stays by name, like dnf.Search. With descriptions,
// crates whose name or description holds all the words of query are
// kept instead (but not the ones crates.io matched only on keywords).
func Search(query string, descriptions bool) ([]Crate, error) {
	if !Available() {
		return nil, nil
	}
	var (
		hits []hit
		err  error
		inst map[string]installedCrate
		wg   sync.WaitGroup
	)
	wg.Add(1)
	go func() {
		defer wg.Done()
		inst = state()
	}()
	hits, err = searchAPI(query)
	wg.Wait()

	var crates []Crate
	seen := map[string]bool{}
	if err == nil {
		hits = slices.DeleteFunc(slices.Clone(hits), func(h hit) bool {
			if descriptions {
				return h.Yanked || h.version() == "" || !match.Words(query, h.Name, h.Description)
			}
			return h.Yanked || h.version() == "" || !hasPrefix(h.Name, query)
		})
		hits = hits[:min(len(hits), maxLookups)]
		for i, d := range lookupAll(hits) {
			if d == nil || len(d.Bins) == 0 || d.Yanked {
				continue // a library, or crates.io didn't answer
			}
			h := hits[i]
			c := Crate{
				Name: h.Name, Version: h.version(), Description: strings.TrimSpace(h.Description),
				Bins: d.Bins, License: d.License, RustVersion: d.RustVersion, Size: d.Size,
				Downloads: h.Downloads, Repository: h.Repository, Homepage: h.Homepage,
			}
			if in, ok := inst[h.Name]; ok {
				c.InstalledVersion = in.version
				c.Status = Installed
				if newer(c.Version, in.version) {
					c.Status = Upgradable
				}
			}
			seen[c.Name] = true
			crates = append(crates, c)
		}
	}

	// installed crates the search missed (or all of them, offline)
	var extra []string
	for name := range inst {
		if !seen[name] && (hasPrefix(name, query) || descriptions && match.Words(query, name)) {
			extra = append(extra, name)
		}
	}
	slices.Sort(extra)
	for _, name := range extra {
		in := inst[name]
		crates = append(crates, Crate{
			Name: name, Version: in.version, Bins: in.bins,
			InstalledVersion: in.version, Status: Installed,
		})
	}

	if err != nil && len(crates) == 0 {
		return nil, err
	}
	return crates, nil
}

// hasPrefix reports whether the crate name starts with query, ignoring
// case; - and _ count as the same (crates.io treats them so too).
func hasPrefix(name, query string) bool {
	norm := func(s string) string {
		return strings.NewReplacer("_", "-", " ", "-").Replace(strings.ToLower(s))
	}
	return strings.HasPrefix(norm(name), norm(query))
}
