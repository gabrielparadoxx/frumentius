package dnf

import (
	"regexp"
	"slices"
	"strings"
	"sync"
)

// commandlineRe matches the repo id dnf gives a package that came from
// the installer media or a local .rpm file: a hash, not a repo.
var commandlineRe = regexp.MustCompile(`^[0-9a-f]{32}$`)

// ListInstalled lists every installed package with the repo it came from,
// its version and, when there is one, the update waiting for it.
func ListInstalled() ([]Package, error) {
	if !Available() {
		return nil, nil
	}
	var (
		wg         sync.WaitGroup
		installed  []string
		upgradable []string
		err        error
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		installed, err = repoquery("--installed",
			"--queryformat", "%{name}.%{arch}|%{from_repo}|%{evr}|%{summary}\n")
	}()
	go func() {
		defer wg.Done()
		upgradable, _ = repoquery("--upgrades", "--latest-limit=1",
			"--queryformat", "%{name}.%{arch}|%{evr}\n")
	}()
	wg.Wait()
	if err != nil {
		return nil, err
	}

	updates := map[string]string{}
	for _, l := range upgradable {
		name, evr, ok := strings.Cut(dropPrompt(l), "|")
		if ok {
			updates[name] = evr
		}
	}
	var pkgs []Package
	seen := map[string]bool{}
	for _, l := range installed {
		f := strings.SplitN(dropPrompt(l), "|", 4) // a summary may hold a |
		if len(f) < 4 || f[0] == "" || seen[f[0]] {
			continue // dnf chatter, or a second installed version (kernels)
		}
		seen[f[0]] = true
		repo := f[1]
		switch {
		case repo == "":
			repo = "@System"
		case commandlineRe.MatchString(repo):
			repo = "@System"
		}
		p := Package{Name: f[0], Repo: repo, Status: Installed, Summary: f[3], Version: f[2]}
		if evr, ok := updates[f[0]]; ok {
			p.Status, p.NewVersion = Upgradable, evr
		}
		pkgs = append(pkgs, p)
	}
	slices.SortFunc(pkgs, func(a, b Package) int { return strings.Compare(a.Name, b.Name) })
	return pkgs, nil
}

// dropPrompt removes a question dnf printed on the same line as the
// output ("Importing OpenPGP key … Is this ok [y/N]: htop.x86_64|…").
func dropPrompt(l string) string {
	if i := strings.LastIndex(l, "]: "); i >= 0 {
		return l[i+3:]
	}
	return l
}
