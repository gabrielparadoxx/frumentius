package dnf

import (
	"cmp"
	"os/exec"
	"slices"
	"strings"
	"sync"

	"frumentius/internal/packages/match"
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
// "copr:copr.fedorainfracloud.org:user:project"), whether it is
// already installed, and its one-line summary (filled in by description
// searches only).
type Package struct {
	Name    string
	Repo    string
	Status  Status
	Summary string

	Version    string // installed version (Installed lists only)
	NewVersion string // the update waiting, when Status is Upgradable (Installed lists only)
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
// first (see rank). With descriptions, it returns every package whose
// name or summary holds all the words of query instead (see
// searchDescriptions).
func Search(query string, descriptions bool) ([]Package, error) {
	if !match.Name(query) || !Available() {
		return nil, nil
	}
	if descriptions {
		return searchDescriptions(query)
	}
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

/* ---------- description search (alt+s) ---------- */

// The description search needs every package's summary. Listing them all
// takes dnf about half a second, much less than a `dnf search` per
// keystroke, so the whole catalog is loaded once and searched in memory.

var (
	catMu     sync.Mutex
	catReady  bool
	catalog   []Package // every package, newest build, status set
	catStatus map[string]Status
)

// Refresh forgets the catalog; call it after a transaction so the next
// description search sees what is installed now.
func Refresh() {
	catMu.Lock()
	catReady = false
	catMu.Unlock()
}

// loadCatalog lists every available and installed package with its
// summary, and what is installed or has an update, side by side.
func loadCatalog() ([]Package, error) {
	catMu.Lock()
	defer catMu.Unlock()
	if catReady {
		return catalog, nil
	}
	var (
		wg                   sync.WaitGroup
		available, installed []string
		upgradable           []string
		err                  error
	)
	wg.Add(3)
	go func() {
		defer wg.Done()
		available, err = repoquery("--latest-limit=1",
			"--queryformat", "%{name}.%{arch}|%{repoid}|%{summary}\n")
	}()
	go func() {
		defer wg.Done()
		installed, _ = repoquery("--installed", "--queryformat", "%{name}.%{arch}|%{summary}\n")
	}()
	go func() {
		defer wg.Done()
		upgradable, _ = repoquery("--upgrades", "--queryformat", "%{name}.%{arch}\n")
	}()
	wg.Wait()
	if err != nil {
		return nil, err
	}

	status := map[string]Status{}
	for _, l := range installed {
		name, _, _ := strings.Cut(l, "|")
		status[name] = Installed
	}
	for _, n := range upgradable {
		status[n] = Upgradable
	}

	seen := map[string]bool{}
	catalog = catalog[:0]
	for _, l := range available {
		f := strings.SplitN(l, "|", 3) // a summary may hold a |
		if len(f) < 3 || f[0] == "" || seen[f[0]] {
			continue // dnf chatter
		}
		seen[f[0]] = true
		catalog = append(catalog, Package{Name: f[0], Repo: f[1], Status: status[f[0]], Summary: f[2]})
	}
	// installed packages no enabled repo provides any more
	for _, l := range installed {
		name, summary, _ := strings.Cut(l, "|")
		if name != "" && !seen[name] {
			seen[name] = true
			catalog = append(catalog, Package{Name: name, Repo: "@System", Status: status[name], Summary: summary})
		}
	}
	catReady = true
	return catalog, nil
}

// searchDescriptions returns every package whose name or summary holds
// all the words of query: "dns" brings up bind, "The Berkeley Internet
// Name Domain (BIND) DNS (Domain Name System) server".
func searchDescriptions(query string) ([]Package, error) {
	all, err := loadCatalog()
	if err != nil {
		return nil, err
	}
	var pkgs []Package
	for _, p := range all {
		if match.Words(query, baseName(p.Name), p.Summary) {
			pkgs = append(pkgs, p)
		}
	}
	rank(pkgs, query)
	return pkgs, nil
}

// baseName is "htop" for htop.x86_64: the arch is not something to match.
func baseName(name string) string {
	if i := strings.LastIndexByte(name, '.'); i > 0 {
		return name[:i]
	}
	return name
}
