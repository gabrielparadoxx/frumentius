package dnf

import (
	"cmp"
	"os/exec"
	"slices"
	"strings"
	"sync"
)

// Status says how a search result relates to what is on the system.
type Status int

const (
	NotInstalled Status = iota
	Installed           // installed and up to date
	Upgradable          // installed, but a newer build is available
)

// Package is one search result: the name.arch handed to dnf, the id of
// the repo it would be installed from (e.g. "fedora", "updates",
// "copr:copr.fedorainfracloud.org:user:project") and whether it is
// already installed.
type Package struct {
	Name   string
	Repo   string
	Status Status
}

// repoquery runs `dnf -q repoquery <args...>` and returns its non-empty
// output lines.
func repoquery(args ...string) ([]string, error) {
	out, err := exec.Command("dnf", append([]string{"-q", "repoquery"}, args...)...).Output()
	if err != nil {
		return nil, err
	}
	var lines []string
	for _, l := range strings.Split(string(out), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	}
	return lines, nil
}

// Search returns the packages whose name starts with query, best match
// first (see rank).
func Search(query string) ([]Package, error) {
	pattern := query + "*"

	// The three queries are independent, run them side by side so the
	// status lookup costs (almost) nothing on top of the search itself.
	var (
		wg                    sync.WaitGroup
		available             []string
		installed, upgradable []string
		err                   error
	)
	wg.Add(3)
	go func() {
		defer wg.Done()
		// one line per name.arch, from the repo holding the newest build
		available, err = repoquery("--latest-limit=1",
			"--queryformat", "%{name}.%{arch}|%{repoid}\n", pattern)
	}()
	go func() {
		defer wg.Done()
		installed, _ = repoquery("--installed",
			"--queryformat", "%{name}.%{arch}\n", pattern)
	}()
	go func() {
		defer wg.Done()
		upgradable, _ = repoquery("--upgrades",
			"--queryformat", "%{name}.%{arch}\n", pattern)
	}()
	wg.Wait()
	if err != nil {
		return nil, err
	}

	status := map[string]Status{}
	for _, n := range installed {
		status[n] = Installed
	}
	for _, n := range upgradable {
		status[n] = Upgradable
	}

	var pkgs []Package
	seen := map[string]bool{}
	for _, line := range available {
		name, repo, ok := strings.Cut(line, "|")
		if !ok || name == "" || seen[name] {
			continue // dnf chatter
		}
		seen[name] = true
		pkgs = append(pkgs, Package{Name: name, Repo: repo, Status: status[name]})
	}
	// installed packages no enabled repo provides any more
	for _, name := range installed {
		if !seen[name] {
			seen[name] = true
			pkgs = append(pkgs, Package{Name: name, Repo: "@System", Status: status[name]})
		}
	}

	rank(pkgs, query)
	return pkgs, nil
}

// rank sorts pkgs so the one closest to query comes first:
// exact name match, then shorter names (fewer extra characters after
// the query), native/noarch before i686, then alphabetical.
func rank(pkgs []Package, query string) {
	q := strings.ToLower(query)
	baseName := func(p Package) string {
		n := p.Name
		if i := strings.LastIndexByte(n, '.'); i > 0 {
			n = n[:i]
		}
		return strings.ToLower(n)
	}
	b2i := func(b bool) int {
		if b {
			return 1
		}
		return 0
	}
	slices.SortStableFunc(pkgs, func(a, b Package) int {
		an, bn := baseName(a), baseName(b)
		return cmp.Or(
			cmp.Compare(b2i(an != q), b2i(bn != q)),
			cmp.Compare(len(an), len(bn)),
			cmp.Compare(b2i(strings.HasSuffix(a.Name, ".i686")), b2i(strings.HasSuffix(b.Name, ".i686"))),
			cmp.Compare(a.Name, b.Name),
		)
	})
}
