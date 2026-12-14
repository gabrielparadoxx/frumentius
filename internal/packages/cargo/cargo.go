// Package cargo is the crates.io counterpart of packages dnf and flatpak:
// search, info, a review of what would change, and the commands that
// carry it out (cargo install / cargo uninstall).
//
// Most crates are libraries, which `cargo install` can't do anything
// with, so a search only keeps crates whose current version builds at
// least one program (crates.io lists them as bin_names). Knowing that
// takes one request per crate; the answers never change for a given
// version, so they are kept on disk and most lookups never hit the
// network.
package cargo

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Status mirrors dnf.Status: not installed, installed, update waiting.
type Status int

const (
	NotInstalled Status = iota
	Installed
	Upgradable
)

// Crate is one search result: a crate that installs programs.
type Crate struct {
	Name        string
	Version     string // the version cargo install would pick
	Description string
	Bins        []string // the programs it installs, e.g. [rg] for ripgrep
	License     string
	RustVersion string // minimum Rust it needs, when the crate says
	Size        int64  // size of the source download, dependencies not counted
	Downloads   int64
	Repository  string
	Homepage    string

	InstalledVersion string // empty when not installed
	Status           Status
}

// Available reports whether cargo exists at all; without it every
// function here quietly returns nothing.
func Available() bool {
	_, err := exec.LookPath("cargo")
	return err == nil
}

/* ---------- crates.io ---------- */

const apiBase = "https://crates.io/api/v1"

// crates.io asks every client to say who it is.
const userAgent = "frumentius (terminal package manager)"

var client = &http.Client{Timeout: 15 * time.Second}

func getJSON(u string, v any) error {
	req, err := http.NewRequest("GET", u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("crates.io: %s", resp.Status)
	}
	return json.NewDecoder(resp.Body).Decode(v)
}

// details is what crates.io says about one version of a crate.
type details struct {
	Bins        []string `json:"bin_names"`
	License     string   `json:"license"`
	RustVersion string   `json:"rust_version"`
	Size        int64    `json:"crate_size"`
	Yanked      bool     `json:"yanked"`
}

/* ---------- details cache (on disk) ---------- */

var (
	detMu     sync.Mutex
	detLoaded bool
	detDirty  bool
	detCache  map[string]details // "name@version" -> details
)

func cachePath() string {
	dir, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "frumentius", "cargo-versions.json")
}

func loadCache() {
	if detLoaded {
		return
	}
	detLoaded = true
	detCache = map[string]details{}
	if p := cachePath(); p != "" {
		if b, err := os.ReadFile(p); err == nil {
			_ = json.Unmarshal(b, &detCache)
		}
	}
}

func saveCache() {
	detMu.Lock()
	defer detMu.Unlock()
	if !detDirty {
		return
	}
	p := cachePath()
	if p == "" {
		return
	}
	b, err := json.Marshal(detCache)
	if err != nil {
		return
	}
	if os.MkdirAll(filepath.Dir(p), 0o755) != nil {
		return
	}
	// write then rename, so a crash never leaves half a file
	tmp := p + ".tmp"
	if os.WriteFile(tmp, b, 0o644) == nil && os.Rename(tmp, p) == nil {
		detDirty = false
	}
}

// lookup returns the details of name@version, from the cache or from
// crates.io. ok is false when crates.io could not be asked.
func lookup(name, version string) (details, bool) {
	key := name + "@" + version
	detMu.Lock()
	loadCache()
	d, ok := detCache[key]
	detMu.Unlock()
	if ok {
		return d, true
	}
	var r struct {
		Version details `json:"version"`
	}
	u := fmt.Sprintf("%s/crates/%s/%s", apiBase, url.PathEscape(name), url.PathEscape(version))
	if err := getJSON(u, &r); err != nil {
		return details{}, false
	}
	if r.Version.Bins == nil {
		r.Version.Bins = []string{} // a library: remember it as one
	}
	detMu.Lock()
	detCache[key] = r.Version
	detDirty = true
	detMu.Unlock()
	return r.Version, true
}

// lookupAll fetches the details of every hit, a few at a time so
// crates.io isn't flooded.
func lookupAll(hits []hit) []*details {
	out := make([]*details, len(hits))
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for i, h := range hits {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			if d, ok := lookup(h.Name, h.version()); ok {
				out[i] = &d
			}
		}()
	}
	wg.Wait()
	saveCache()
	return out
}

/* ---------- what is installed (cached) ---------- */

type installedCrate struct {
	version string
	bins    []string
	local   bool // built from a path or git checkout, not crates.io
}

var (
	stateMu    sync.Mutex
	stateReady bool
	installed  map[string]installedCrate
)

// Refresh forgets what is installed; call it after a transaction so the
// next search sees the change.
func Refresh() {
	stateMu.Lock()
	stateReady = false
	stateMu.Unlock()
}

// state reads `cargo install --list`:
//
//	ripgrep v14.1.1:
//	    rg
//	foo v0.1.0 (/home/me/src/foo):
//	    foo
func state() map[string]installedCrate {
	stateMu.Lock()
	defer stateMu.Unlock()
	if stateReady {
		return installed
	}
	installed = map[string]installedCrate{}
	out, err := exec.Command("cargo", "install", "--list").Output()
	if err == nil {
		var cur string
		for _, l := range strings.Split(string(out), "\n") {
			if strings.TrimSpace(l) == "" {
				continue
			}
			if l[0] == ' ' || l[0] == '\t' {
				if c, ok := installed[cur]; ok {
					c.bins = append(c.bins, strings.TrimSpace(l))
					installed[cur] = c
				}
				continue
			}
			f := strings.Fields(strings.TrimSuffix(l, ":"))
			if len(f) < 2 {
				cur = ""
				continue
			}
			cur = f[0]
			installed[cur] = installedCrate{version: strings.TrimPrefix(strings.TrimSuffix(f[1], ":"), "v"),
				local: len(f) > 2}
		}
	}
	stateReady = true
	return installed
}

// newer reports whether version a is newer than b. Versions are
// compared number by number (1.10.0 > 1.9.3); a pre-release (1.0.0-rc1)
// counts as older than the release itself.
func newer(a, b string) bool {
	if a == "" || b == "" || a == b {
		return false
	}
	split := func(v string) ([]int, bool) {
		v, pre, _ := strings.Cut(strings.SplitN(v, "+", 2)[0], "-")
		var n []int
		for _, p := range strings.Split(v, ".") {
			x, _ := strconv.Atoi(p)
			n = append(n, x)
		}
		return n, pre != ""
	}
	an, apre := split(a)
	bn, bpre := split(b)
	for i := range max(len(an), len(bn)) {
		var x, y int
		if i < len(an) {
			x = an[i]
		}
		if i < len(bn) {
			y = bn[i]
		}
		if x != y {
			return x > y
		}
	}
	return bpre && !apre
}

// FormatSize prints bytes in decimal units, like flatpak.FormatSize.
func FormatSize(b int64) string {
	switch {
	case b >= 1e9:
		return fmt.Sprintf("%.1f GB", float64(b)/1e9)
	case b >= 1e6:
		return fmt.Sprintf("%.1f MB", float64(b)/1e6)
	case b >= 1e3:
		return fmt.Sprintf("%.1f kB", float64(b)/1e3)
	}
	return fmt.Sprintf("%d bytes", b)
}
