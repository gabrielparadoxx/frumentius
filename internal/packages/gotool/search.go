package gotool

import (
	"net/url"
	"slices"
	"strings"
	"sync"

	"frumentius/internal/packages/match"
)

// modules whose page is read per search at most, to find the commands the
// search page didn't show: one request each the first time
const maxModulePages = 8

// programs from modules with fewer tagged versions than this are left out
// unless their name is exactly what was typed (or they are installed):
// pkg.go.dev publishes no download counts, and one-off modules are where
// copycats and weekend experiments live
const minVersions = 3

var (
	searchMu    sync.Mutex
	searchCache = map[string][]snippet{} // query -> results, for this run
)

func searchPage(query string) ([]snippet, error) {
	searchMu.Lock()
	s, ok := searchCache[query]
	searchMu.Unlock()
	if ok {
		return s, nil
	}
	b, err := get(searchURL + url.QueryEscape(query))
	if err != nil {
		return nil, err
	}
	s = parseSearch(string(b))
	searchMu.Lock()
	searchCache[query] = s
	searchMu.Unlock()
	return s, nil
}

// guessModule finds the module of a package on the big code hosts, whose
// module paths are host/owner/repo (plus a /vN major version suffix).
func guessModule(pkg string) string {
	parts := strings.Split(pkg, "/")
	switch parts[0] {
	case "golang.org": // golang.org/x/tools
		if len(parts) >= 3 && parts[1] == "x" {
			return strings.Join(parts[:3], "/")
		}
		return ""
	case "github.com", "gitlab.com", "codeberg.org", "bitbucket.org", "git.sr.ht":
		if len(parts) < 3 {
			return ""
		}
		mod := strings.Join(parts[:3], "/")
		if len(parts) > 3 && len(parts[3]) > 1 && parts[3][0] == 'v' && strings.Trim(parts[3][1:], "0123456789") == "" {
			mod += "/" + parts[3]
		}
		return mod
	}
	return ""
}

// demoDirs are folders whose programs are samples, tests or internal
// helpers of a module, not something to install.
var demoDirs = map[string]bool{
	"example": true, "examples": true, "_example": true, "_examples": true,
	"demo": true, "demos": true, "_demo": true, "sample": true, "samples": true,
	"test": true, "tests": true, "testdata": true, "testing": true, "e2e": true,
	"internal": true, "hack": true, "scripts": true, "tutorial": true, "tutorials": true,
}

// isDemo reports whether a package sits in one of demoDirs.
func isDemo(pkg string) bool {
	for _, part := range strings.Split(pkg, "/") {
		if demoDirs[strings.ToLower(part)] {
			return true
		}
	}
	return false
}

// matches says whether a program's name answers the query: its name starts
// with it, or with descriptions, its name and synopsis hold every word.
func matches(name, synopsis, query string, descriptions bool) bool {
	if descriptions {
		return match.Words(query, name, synopsis)
	}
	return strings.HasPrefix(strings.ToLower(name), strings.ToLower(query))
}

// Search returns the Go programs matching query, plus installed programs
// matching it that the search didn't bring up.
func Search(query string, descriptions bool) ([]Program, error) {
	if !Available() {
		return nil, nil
	}
	if p := CleanPath(query); isPath(p) {
		return searchPath(p)
	}
	var (
		snips []snippet
		err   error
		inst  map[string]installedProg
		wg    sync.WaitGroup
	)
	wg.Add(1)
	go func() {
		defer wg.Done()
		inst = state()
	}()
	snips, err = searchPage(query)
	wg.Wait()

	found := map[string]Program{} // by package path
	var order []string
	add := func(p Program) {
		if _, ok := found[p.Path]; ok || isDemo(p.Path) {
			return
		}
		found[p.Path] = p
		order = append(order, p.Path)
	}

	if err == nil {
		// commands the search page shows directly
		modules := map[string]snippet{}
		var modOrder []string
		for _, s := range snips {
			if s.command && matches(binName(s.path), s.synopsis, query, descriptions) {
				add(Program{Name: binName(s.path), Path: s.path, Module: s.module, Version: s.version,
					Synopsis: s.synopsis, License: s.license, Published: s.published})
			}
			// modules worth a look for commands the page didn't show:
			// their name must answer the query too
			mod := s.module
			if mod == "" {
				mod = guessModule(s.path)
			}
			if mod == "" || s.version == "" {
				continue
			}
			if _, ok := modules[mod]; !ok && matches(binName(mod), s.synopsis, query, descriptions) {
				modules[mod] = s
				modOrder = append(modOrder, mod)
			}
		}
		modOrder = modOrder[:min(len(modOrder), maxModulePages)]

		cmds := make([]moduleCommands, len(modOrder))
		var mw sync.WaitGroup
		for i, mod := range modOrder {
			mw.Add(1)
			go func() {
				defer mw.Done()
				cmds[i], _ = commandsOf(mod, modules[mod].version)
			}()
		}
		mw.Wait()
		saveModCache()
		for i, mod := range modOrder {
			s := modules[mod]
			for _, c := range cmds[i].Commands {
				if !matches(binName(c.Path), c.Synopsis, query, descriptions) {
					continue
				}
				add(Program{Name: binName(c.Path), Path: c.Path, Module: mod, Version: s.version,
					Synopsis: c.Synopsis, License: s.license, Published: s.published})
			}
		}
	}

	// how established each module is, a few at a time
	counts := make([]int, len(order))
	sem := make(chan struct{}, 6)
	var cw sync.WaitGroup
	for i, p := range order {
		cw.Add(1)
		go func() {
			defer cw.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			counts[i] = versionCount(p, found[p].Module)
		}()
	}
	cw.Wait()

	// Go is full of forks: a dozen github.com/someone/lazygit next to the
	// real one, often with its tags copied. Of the programs sharing a name
	// only the one with the longest history is kept (most versions over
	// all its major versions, then the shortest path). An installed one
	// always stays.
	better := func(i, j int) bool {
		if counts[i] != counts[j] {
			return counts[i] > counts[j]
		}
		return len(order[i]) < len(order[j])
	}
	best := map[string]int{} // program name -> index in order
	for i, p := range order {
		name := strings.ToLower(found[p].Name)
		if j, ok := best[name]; !ok || better(i, j) {
			best[name] = i
		}
	}

	var progs []Program
	for i, p := range order {
		prog := found[p]
		prog.Versions = counts[i]
		in, isInst := inst[p]
		if !isInst && best[strings.ToLower(prog.Name)] != i {
			continue // a fork, or a lesser program of the same name
		}
		if prog.Versions < minVersions && !strings.EqualFold(prog.Name, query) && !isInst {
			continue
		}
		if isInst {
			prog.InstalledVersion = in.version
			prog.Status = Installed
			if newer(prog.Version, in.version) {
				prog.Status = Upgradable
			}
		}
		progs = append(progs, prog)
	}

	// installed programs the search missed (or all of them, offline)
	var extra []string
	for p, in := range inst {
		if _, ok := found[p]; !ok && matches(in.name, "", query, descriptions) {
			extra = append(extra, p)
		}
	}
	slices.Sort(extra)
	for _, p := range extra {
		in := inst[p]
		progs = append(progs, Program{
			Name: in.name, Path: in.path, Module: in.module, Version: in.version,
			InstalledVersion: in.version, Status: Installed,
		})
	}

	return progs, err // offline: what is installed, and why there is no more
}
