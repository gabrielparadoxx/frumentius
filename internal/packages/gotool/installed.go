package gotool

import (
	"encoding/json"
	"slices"
	"sync"
)

var (
	latestMu    sync.Mutex
	latestCache = map[string]string{} // module -> latest version, for this run
)

// latest asks the module proxy for a module's latest version.
func latest(module string) (string, bool) {
	latestMu.Lock()
	v, ok := latestCache[module]
	latestMu.Unlock()
	if ok {
		return v, true
	}
	b, err := get("https://proxy.golang.org/" + escapePath(module) + "/@latest")
	if err != nil {
		return "", false
	}
	var r struct{ Version string }
	if json.Unmarshal(b, &r) != nil {
		return "", false
	}
	latestMu.Lock()
	latestCache[module] = r.Version
	latestMu.Unlock()
	return r.Version, true
}

// ListInstalled lists every program in GOBIN that go built, asking the module
// proxy (a few at a time) for its module's latest version so updates show.
// Programs built from a local checkout ("(devel)") are listed as they are.
func ListInstalled() ([]Program, error) {
	if !Available() {
		return nil, nil
	}
	inst := state()
	paths := make([]string, 0, len(inst))
	for p := range inst {
		paths = append(paths, p)
	}
	slices.Sort(paths)

	progs := make([]Program, len(paths))
	sem := make(chan struct{}, 6)
	var wg sync.WaitGroup
	for i, p := range paths {
		in := inst[p]
		progs[i] = Program{Name: in.name, Path: in.path, Module: in.module, Version: in.version,
			InstalledVersion: in.version, Status: Installed, GoVersion: in.goVersion, Deps: in.deps}
		if in.module == "" || in.version == "" || in.version == "(devel)" {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			v, ok := latest(in.module)
			if !ok || v == "" {
				return
			}
			progs[i].Version = v
			if newer(v, in.version) {
				progs[i].Status = Upgradable
			}
		}()
	}
	wg.Wait()
	return progs, nil
}
