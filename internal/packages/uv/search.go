package uv

import (
	"bufio"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"frumentius/internal/packages/match"
)

// how many candidates at most get looked up on PyPI per search: one
// request each, plus a few for the wheel the first time a version is seen
const maxLookups = 20

// projects with fewer releases than this are left out unless they are
// exactly what was typed (or installed): PyPI publishes no download counts,
// and one-off uploads are where copycats ("yt-dlp-something" shipping its
// own yt-dlp command) and abandoned experiments live
const minReleases = 3

// the name index is downloaded again when older than this
const indexMaxAge = 24 * time.Hour

/* ---------- name index ---------- */

// entry is one PyPI project in the index. serial grows every time the
// project changes, so a high one means recently active.
type entry struct {
	norm, name string
	serial     int
}

var (
	idxMu         sync.Mutex
	idx           []entry
	idxRefreshing bool
)

func indexPath() string {
	if d := cacheDir(); d != "" {
		return filepath.Join(d, "pypi-names.txt")
	}
	return ""
}

// index returns the list of every PyPI project. The first time ever it is
// downloaded (a few seconds); after that it comes from disk, and a copy
// older than a day is refreshed in the background.
func index() ([]entry, error) {
	idxMu.Lock()
	defer idxMu.Unlock()
	if idx != nil {
		return idx, nil
	}
	p := indexPath()
	if st, err := os.Stat(p); err == nil {
		if e, err := readIndex(p); err == nil && len(e) > 0 {
			idx = e
			if time.Since(st.ModTime()) > indexMaxAge && !idxRefreshing {
				idxRefreshing = true
				go func() {
					e, err := downloadIndex()
					idxMu.Lock()
					if err == nil {
						idx = e
					}
					idxRefreshing = false
					idxMu.Unlock()
				}()
			}
			return idx, nil
		}
	}
	e, err := downloadIndex()
	if err != nil {
		return nil, err
	}
	idx = e
	return idx, nil
}

func readIndex(p string) ([]entry, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []entry
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		s, name, ok := strings.Cut(sc.Text(), "\t")
		if !ok {
			continue
		}
		serial, _ := strconv.Atoi(s)
		out = append(out, entry{norm: normalize(name), name: name, serial: serial})
	}
	return out, sc.Err()
}

// downloadIndex fetches PyPI's simple index (every project name, about
// 50 MB of JSON, less compressed) and keeps a slim copy on disk.
func downloadIndex() ([]entry, error) {
	resp, err := get("https://pypi.org/simple/", map[string]string{"Accept": "application/vnd.pypi.simple.v1+json"})
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("pypi index: %s", resp.Status)
	}
	var r struct {
		Projects []struct {
			Name   string `json:"name"`
			Serial int    `json:"_last-serial"`
		} `json:"projects"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
		return nil, err
	}
	out := make([]entry, len(r.Projects))
	var b strings.Builder
	for i, p := range r.Projects {
		out[i] = entry{norm: normalize(p.Name), name: p.Name, serial: p.Serial}
		fmt.Fprintf(&b, "%d\t%s\n", p.Serial, p.Name)
	}
	if p := indexPath(); p != "" {
		_ = writeFile(p, []byte(b.String()))
	}
	return out, nil
}

/* ---------- search ---------- */

// candidates picks the projects worth looking up: names starting with the
// query (the exact name first, then the most recently active), or with
// descriptions, names holding every word of the query. PyPI's summaries
// aren't in the index, so a description search can only find a project
// whose name says what it does.
func candidates(all []entry, query string, descriptions bool) []entry {
	q := normalize(query)
	words := strings.Fields(strings.ToLower(query))
	var out []entry
	for _, e := range all {
		if descriptions {
			if match.Words(strings.Join(words, " "), strings.ReplaceAll(e.norm, "-", " ")) {
				out = append(out, e)
			}
			continue
		}
		if strings.HasPrefix(e.norm, q) {
			out = append(out, e)
		}
	}
	slices.SortFunc(out, func(a, b entry) int {
		ax, bx := a.norm == q, b.norm == q
		if ax != bx {
			if ax {
				return -1
			}
			return 1
		}
		return cmp.Compare(b.serial, a.serial)
	})
	return out[:min(len(out), maxLookups)]
}

// Search returns the PyPI projects matching query that install commands,
// plus installed tools matching it that the search didn't bring up.
func Search(query string, descriptions bool) ([]Package, error) {
	if !Available() {
		return nil, nil
	}
	return SearchWith(query, descriptions, state)
}

// SearchWith is Search for whichever tool installs: tools lists what it
// has installed already, by Package.Key.
func SearchWith(query string, descriptions bool, tools func() map[string]Tool) ([]Package, error) {
	var (
		all  []entry
		err  error
		inst map[string]Tool
		wg   sync.WaitGroup
	)
	wg.Add(1)
	go func() {
		defer wg.Done()
		inst = tools()
	}()
	all, err = index()
	wg.Wait()

	var pkgs []Package
	seen := map[string]bool{}
	if err == nil {
		cands := candidates(all, query, descriptions)
		found := make([]*Package, len(cands))
		sem := make(chan struct{}, 6)
		var lw sync.WaitGroup
		for i, c := range cands {
			lw.Add(1)
			go func() {
				defer lw.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				p, ok := lookup(c.name)
				if !ok || len(p.Bins) == 0 {
					return
				}
				_, installed := inst[normalize(p.Name)]
				if p.Releases < minReleases && normalize(p.Name) != normalize(query) && !installed {
					return
				}
				found[i] = &p
			}()
		}
		lw.Wait()
		saveDetails()
		// the names come from disk, so only here it shows when PyPI can't
		// be reached
		if len(cands) > 0 && !slices.ContainsFunc(found, func(p *Package) bool { return p != nil }) {
			err = unreachable(cands[0].name)
		}
		for _, p := range found {
			if p == nil {
				continue // not a program, no wheel, too new, or PyPI didn't answer
			}
			if descriptions && !match.Words(query, p.Name, p.Summary) {
				continue
			}
			n := normalize(p.Name)
			if in, ok := inst[n]; ok {
				p.setInstalled(in)
			}
			seen[n] = true
			pkgs = append(pkgs, *p)
		}
	}

	// installed tools the search missed (or all of them, offline)
	q := normalize(query)
	var extra []string
	for n := range inst {
		if !seen[n] && (strings.HasPrefix(n, q) || descriptions && match.Words(query, n)) {
			extra = append(extra, n)
		}
	}
	slices.Sort(extra)
	for _, n := range extra {
		in := inst[n]
		p := Package{Name: in.Name, Version: in.Version, Bins: in.Bins}
		p.setInstalled(in)
		pkgs = append(pkgs, p)
	}

	return pkgs, err // offline: what is installed, and why there is no more
}

// unreachable is why PyPI can't be asked about a project, nil when it does
// answer, whatever it says.
func unreachable(name string) error {
	if _, ok := lookup(name); ok {
		return nil
	}
	_, err := info(name)
	var failed *url.Error // the request itself: no network, a timeout
	if errors.As(err, &failed) {
		return err
	}
	return nil
}
