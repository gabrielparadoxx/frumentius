package dnf

import (
	"os/exec"
	"slices"
	"strings"
)

// Package is one search result: the name.arch handed to dnf and the id of
// the repo it would be installed from (e.g. "fedora", "updates",
// "copr:copr.fedorainfracloud.org:user:project").
type Package struct {
	Name string
	Repo string
}

func Search(query string) ([]Package, error) {
	cmd := exec.Command(
		"dnf",
		"-q",
		"repoquery",
		// one line per name.arch, from the repo holding the newest build
		"--latest-limit=1",
		"--queryformat",
		"%{name}.%{arch}|%{repoid}\n",
		query+"*",
	)

	output, err := cmd.CombinedOutput()
	if err != nil {
		return nil, err
	}

	var pkgs []Package
	for _, line := range strings.Split(strings.TrimSpace(string(output)), "\n") {
		name, repo, ok := strings.Cut(strings.TrimSpace(line), "|")
		if !ok || name == "" {
			continue // blank line or dnf chatter
		}
		pkgs = append(pkgs, Package{Name: name, Repo: repo})
	}

	slices.Reverse(pkgs)
	return pkgs, nil
}
