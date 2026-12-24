package gotool

import (
	"errors"
	"regexp"
	"slices"
	"strings"
)

// Searching for a package path (github.com/charmbracelet/glow), the way
// READMEs give it for go install. pkg.go.dev's search only knows names and
// words, so the page of the package itself is read instead.

// CleanPath takes off what people copy along with a path: https://, the
// @latest of a go install line, a slash at the end.
func CleanPath(query string) string {
	q := strings.TrimSpace(query)
	q = strings.TrimPrefix(strings.TrimPrefix(q, "go install "), "https://")
	q = strings.TrimPrefix(q, "pkg.go.dev/")
	return strings.TrimSuffix(strings.TrimSuffix(q, "@latest"), "/")
}

// pathRe is a host name, then at least one more element.
var pathRe = regexp.MustCompile(`^[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)+(/[A-Za-z0-9_~+-][A-Za-z0-9._~+-]*)+$`)

// isPath: q is the path of a package, whole enough to ask for. On the big
// code hosts that takes an owner and a repository.
func isPath(q string) bool {
	if !pathRe.MatchString(q) {
		return false
	}
	switch host, _, _ := strings.Cut(q, "/"); host {
	case "github.com", "gitlab.com", "codeberg.org", "bitbucket.org", "git.sr.ht", "golang.org":
		return guessModule(q) != ""
	}
	return true
}

var (
	pageModRe = regexp.MustCompile(`data-modulepath="([^"]+)" data-version="([^"]+)"`)
	pagePubRe = regexp.MustCompile(`data-test-id="UnitHeader-commitTime">\s*Published:\s*([^<]+?)\s*<`)
	pageLicRe = regexp.MustCompile(`data-test-id="UnitHeader-license"[^>]*>([^<]*)</a>`)
)

// parsePackagePage reads the page of the package or folder at pkg: the
// program there, or when it isn't one the programs in the folders below.
func parsePackagePage(pkg, page string) []Program {
	m := pageModRe.FindStringSubmatch(page)
	if m == nil {
		return nil
	}
	base := Program{Module: m[1], Version: m[2]}
	if m := pagePubRe.FindStringSubmatch(page); m != nil {
		base.Published = text(m[1])
	}
	if m := pageLicRe.FindStringSubmatch(page); m != nil {
		base.License = text(m[1])
	}
	prog := func(path, synopsis string) Program {
		p := base
		p.Name, p.Path, p.Synopsis = binName(path), path, synopsis
		return p
	}
	if rootCmdRe.MatchString(page) {
		synopsis := ""
		if m := overviewRe.FindStringSubmatch(page); m != nil {
			synopsis = text(m[1])
		}
		return []Program{prog(pkg, synopsis)}
	}
	var progs []Program
	for _, m := range dirCmdRe.FindAllStringSubmatch(page, -1) {
		// a module inside this one has versions of its own
		if p := m[1] + m[2]; m[1] == base.Module && strings.HasPrefix(p, pkg+"/") && !isDemo(p) {
			progs = append(progs, prog(p, text(m[3])))
		}
	}
	return progs
}

// searchPath returns the program at pkg, or those below it. Asked for by
// its whole path, so it is not left out for being small or a sample.
func searchPath(pkg string) ([]Program, error) {
	b, err := get("https://pkg.go.dev/" + pkg)
	if errors.Is(err, errNotFound) {
		err = nil // no such package (yet: it may still be being typed)
	}
	progs := parsePackagePage(pkg, string(b))
	versions := 0
	if len(progs) > 0 {
		versions = versionCount(progs[0].Path, progs[0].Module)
	}
	inst := state()
	seen := map[string]bool{}
	for i := range progs {
		p := &progs[i]
		seen[p.Path] = true
		p.Versions = versions
		if in, ok := inst[p.Path]; ok {
			p.InstalledVersion, p.Status = in.version, Installed
			if newer(p.Version, in.version) {
				p.Status = Upgradable
			}
		}
	}
	// installed ones the page doesn't have (or all of them, offline)
	var extra []string
	for path := range inst {
		if !seen[path] && (path == pkg || strings.HasPrefix(path, pkg+"/")) {
			extra = append(extra, path)
		}
	}
	slices.Sort(extra)
	for _, path := range extra {
		in := inst[path]
		progs = append(progs, Program{Name: in.name, Path: in.path, Module: in.module, Version: in.version,
			InstalledVersion: in.version, Status: Installed})
	}
	return progs, err
}
