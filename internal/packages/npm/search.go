package npm

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"sync"

	"frumentius/internal/packages/match"
)

// how many registry results to look at per search (one request): packages
// whose name starts with the query can rank well below the top 20
const searchLimit = 100

// how many of them at most get checked for commands: that costs one
// request per package the first time
const maxLookups = 30

// packages downloaded less than this a week are left out (unless
// installed): on npm that is mostly abandoned experiments and name squats
const minDownloads = 100

// hit is one package of a registry search.
type hit struct {
	Name        string
	Version     string
	Description string
	Repository  string
	Homepage    string
	Downloads   int64
}

type searchResponse struct {
	Objects []struct {
		Downloads struct {
			Weekly int64 `json:"weekly"`
		} `json:"downloads"`
		Package struct {
			Name        string `json:"name"`
			Version     string `json:"version"`
			Description string `json:"description"`
			Links       struct {
				Homepage   string `json:"homepage"`
				Repository string `json:"repository"`
			} `json:"links"`
		} `json:"package"`
	} `json:"objects"`
}

var (
	searchMu    sync.Mutex
	searchCache = map[string][]hit{} // query -> hits, for this run
)

// searchAPI asks the registry, best match first. Repeated queries
// (typing, deleting, typing again) are answered from memory.
func searchAPI(query string) ([]hit, error) {
	searchMu.Lock()
	h, ok := searchCache[query]
	searchMu.Unlock()
	if ok {
		return h, nil
	}
	var r searchResponse
	u := fmt.Sprintf("%s/-/v1/search?text=%s&size=%d", registry, url.QueryEscape(query), searchLimit)
	if err := getJSON(u, &r); err != nil && !errors.Is(err, errBadQuery) {
		return nil, err
	}
	hits := make([]hit, 0, len(r.Objects))
	for _, o := range r.Objects {
		p := o.Package
		hits = append(hits, hit{
			Name: p.Name, Version: p.Version, Description: strings.TrimSpace(p.Description),
			Repository: repoURL(p.Links.Repository), Homepage: p.Links.Homepage,
			Downloads: o.Downloads.Weekly,
		})
	}
	searchMu.Lock()
	searchCache[query] = hits
	searchMu.Unlock()
	return hits, nil
}

// Search returns the packages whose name starts with query and that
// install commands, in the registry's order (best match first), plus
// installed global packages whose name starts with query that the search
// didn't bring up. Deprecated versions are left out. The registry also
// matches descriptions and keywords; those are dropped before anything
// else is asked, so the main search stays by name, like dnf.Search. With
// descriptions, packages whose name or description holds all the words of
// query are kept instead.
func Search(query string, descriptions bool) ([]Package, error) {
	if !Available() {
		return nil, nil
	}
	var (
		hits []hit
		err  error
		inst map[string]installedPkg
		wg   sync.WaitGroup
	)
	wg.Add(1)
	go func() {
		defer wg.Done()
		inst = state()
	}()
	hits, err = searchAPI(query)
	wg.Wait()

	var pkgs []Package
	seen := map[string]bool{}
	if err == nil {
		hits = slices.DeleteFunc(slices.Clone(hits), func(h hit) bool {
			if descriptions {
				return h.Version == "" || h.Downloads < minDownloads || !match.Words(query, h.Name, h.Description)
			}
			return h.Version == "" || h.Downloads < minDownloads || !hasPrefix(h.Name, query)
		})
		hits = hits[:min(len(hits), maxLookups)]
		for i, d := range lookupAll(hits) {
			if d == nil || len(d.Bins) == 0 || d.Deprecated {
				continue // a library, deprecated, or the registry didn't answer
			}
			h := hits[i]
			p := Package{
				Name: h.Name, Version: h.Version, Description: h.Description,
				Bins: d.Bins, License: d.License, Node: d.Node, Size: d.Size,
				Downloads: h.Downloads, Repository: h.Repository, Homepage: h.Homepage,
			}
			if in, ok := inst[h.Name]; ok {
				p.InstalledVersion = in.version
				p.Status = Installed
				if newer(p.Version, in.version) {
					p.Status = Upgradable
				}
			}
			seen[p.Name] = true
			pkgs = append(pkgs, p)
		}
	}

	// installed packages the search missed (or all of them, offline);
	// npm itself and corepack come with node and are not programs to manage
	var extra []string
	for name, in := range inst {
		if seen[name] || name == "npm" || name == "corepack" || len(in.bins) == 0 {
			continue
		}
		if hasPrefix(name, query) || descriptions && match.Words(query, name) {
			extra = append(extra, name)
		}
	}
	slices.Sort(extra)
	for _, name := range extra {
		in := inst[name]
		pkgs = append(pkgs, Package{
			Name: name, Version: in.version, Bins: in.bins,
			InstalledVersion: in.version, Status: Installed,
		})
	}

	return pkgs, err // offline: what is installed, and why there is no more
}

// hasPrefix reports whether the package name starts with query, ignoring
// case; a scoped name (@scope/name) also matches by the part after the /.
func hasPrefix(name, query string) bool {
	norm := func(s string) string {
		return strings.NewReplacer("_", "-", " ", "-").Replace(strings.ToLower(s))
	}
	n, q := norm(name), norm(query)
	if strings.HasPrefix(n, q) {
		return true
	}
	if i := strings.IndexByte(n, '/'); i > 0 && n[0] == '@' {
		return strings.HasPrefix(n[i+1:], q)
	}
	return false
}
