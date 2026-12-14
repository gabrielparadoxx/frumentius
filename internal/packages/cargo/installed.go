package cargo

import (
	"net/url"
	"slices"
	"strings"
	"sync"
)

var (
	latestMu    sync.Mutex
	latestCache = map[string]hit{} // crate -> what crates.io says now, for this run
)

// latest asks crates.io for a crate's current version and description.
func latest(name string) (hit, bool) {
	latestMu.Lock()
	h, ok := latestCache[name]
	latestMu.Unlock()
	if ok {
		return h, true
	}
	var r struct {
		Crate hit `json:"crate"`
	}
	if err := getJSON(apiBase+"/crates/"+url.PathEscape(name), &r); err != nil {
		return hit{}, false
	}
	latestMu.Lock()
	latestCache[name] = r.Crate
	latestMu.Unlock()
	return r.Crate, true
}

// ListInstalled lists every installed crate, asking crates.io (a few at a
// time) for its current version so updates show. Crates built from a
// path or a git checkout are listed as they are. Offline, every crate is
// listed as up to date.
func ListInstalled() ([]Crate, error) {
	if !Available() {
		return nil, nil
	}
	inst := state()
	names := make([]string, 0, len(inst))
	for n := range inst {
		names = append(names, n)
	}
	slices.Sort(names)

	crates := make([]Crate, len(names))
	sem := make(chan struct{}, 6)
	var wg sync.WaitGroup
	for i, n := range names {
		in := inst[n]
		crates[i] = Crate{Name: n, Version: in.version, Bins: in.bins, InstalledVersion: in.version, Status: Installed}
		if in.local {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			h, ok := latest(n)
			if !ok {
				return
			}
			c := &crates[i]
			c.Description = strings.TrimSpace(h.Description)
			c.Repository, c.Homepage, c.Downloads = h.Repository, h.Homepage, h.Downloads
			if v := h.version(); v != "" && !h.Yanked {
				c.Version = v
				if newer(v, in.version) {
					c.Status = Upgradable
				}
			}
		}()
	}
	wg.Wait()
	return crates, nil
}
