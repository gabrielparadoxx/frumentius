package uv

import (
	"slices"
	"sync"
)

// ListInstalled lists every installed tool, asking PyPI (a few at a time) for
// its latest release so updates show. Offline, every tool is listed as
// up to date.
func ListInstalled() ([]Package, error) {
	if !Available() {
		return nil, nil
	}
	return ListWith(state()), nil
}

// ListWith is ListInstalled for the given tools, by Package.Key.
func ListWith(inst map[string]Tool) []Package {
	keys := make([]string, 0, len(inst))
	for n := range inst {
		keys = append(keys, n)
	}
	slices.Sort(keys)

	pkgs := make([]Package, len(keys))
	sem := make(chan struct{}, 6)
	var wg sync.WaitGroup
	for i, n := range keys {
		in := inst[n]
		pkgs[i] = Package{Name: in.Name, Version: in.Version, Bins: in.Bins, InstalledVersion: in.Version, Status: Installed, Env: in.Env}
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			p, ok := lookup(in.Name)
			if !ok {
				return
			}
			p.Bins, p.Env = in.Bins, in.Env // what is installed, not what the latest wheel would add
			p.InstalledVersion, p.Status = in.Version, Installed
			if newer(p.Version, in.Version) {
				p.Status = Upgradable
			}
			pkgs[i] = p
		}()
	}
	wg.Wait()
	saveDetails()
	return pkgs
}
