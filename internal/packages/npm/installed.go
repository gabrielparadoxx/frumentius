package npm

import (
	"slices"
	"strings"
	"sync"
)

var (
	latestMu    sync.Mutex
	latestCache = map[string]latestInfo{} // package -> its latest release, for this run
)

type latestInfo struct {
	Version     string `json:"version"`
	Description string `json:"description"`
	Homepage    string `json:"homepage"`
}

// latest asks the registry for a package's latest release.
func latest(name string) (latestInfo, bool) {
	latestMu.Lock()
	l, ok := latestCache[name]
	latestMu.Unlock()
	if ok {
		return l, true
	}
	if err := getJSON(registry+"/"+pkgPath(name)+"/latest", &l); err != nil {
		return latestInfo{}, false
	}
	latestMu.Lock()
	latestCache[name] = l
	latestMu.Unlock()
	return l, true
}

// ListInstalled lists the global packages that install commands, asking the
// registry (a few at a time) for their latest release so updates show.
// npm itself and corepack come with node and are left out, as in Search.
func ListInstalled() ([]Package, error) {
	if !Available() {
		return nil, nil
	}
	inst := state()
	var names []string
	for n, in := range inst {
		if n != "npm" && n != "corepack" && len(in.bins) > 0 {
			names = append(names, n)
		}
	}
	slices.Sort(names)

	pkgs := make([]Package, len(names))
	sem := make(chan struct{}, 6)
	var wg sync.WaitGroup
	for i, n := range names {
		in := inst[n]
		pkgs[i] = Package{Name: n, Version: in.version, Bins: in.bins, InstalledVersion: in.version, Status: Installed}
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			l, ok := latest(n)
			if !ok || l.Version == "" {
				return
			}
			p := &pkgs[i]
			p.Version, p.Description, p.Homepage = l.Version, strings.TrimSpace(l.Description), l.Homepage
			if newer(l.Version, in.version) {
				p.Status = Upgradable
			}
		}()
	}
	wg.Wait()
	return pkgs, nil
}
