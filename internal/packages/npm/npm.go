// Package npm is the npm registry counterpart of packages dnf, flatpak and
// cargo: search, info, a review of what would change, and the commands that
// carry it out (npm install -g / npm uninstall -g).
//
// Almost everything on npm is a library. Only packages that install a
// command (their package.json has a "bin") are kept, so a search lists
// programs like prettier or http-server and not lodash. Knowing that takes
// one request per package version; the answer never changes, so it is kept
// on disk and most lookups never hit the network.
package npm

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Status mirrors dnf.Status: not installed, installed, update waiting.
type Status int

const (
	NotInstalled Status = iota
	Installed
	Upgradable
)

// Package is one search result: an npm package that installs commands.
type Package struct {
	Name        string
	Version     string // the version npm install would pick (latest)
	Description string
	Bins        []string // the commands it installs, e.g. [tsc tsserver] for typescript
	License     string
	Node        string // node versions it supports, when the package says
	Size        int64  // unpacked size of the package itself, dependencies not counted
	Downloads   int64  // weekly
	Repository  string
	Homepage    string

	InstalledVersion string // empty when not installed
	Status           Status
}

// Available reports whether npm exists at all; without it every function
// here quietly returns nothing.
func Available() bool {
	_, err := exec.LookPath("npm")
	return err == nil
}

/* ---------- registry ---------- */

const registry = "https://registry.npmjs.org"

const userAgent = "frumentius (terminal package manager)"

var client = &http.Client{Timeout: 15 * time.Second}

// errBadQuery: the registry can't search for that, e.g. a single letter.
var errBadQuery = errors.New("npm registry: 400 Bad Request")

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
	if resp.StatusCode == http.StatusBadRequest {
		return errBadQuery
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("npm registry: %s", resp.Status)
	}
	return json.NewDecoder(resp.Body).Decode(v)
}

// pkgPath is a package name as the registry wants it in a URL: a scoped
// name keeps its @ but its / is escaped (@scope%2Fname).
func pkgPath(name string) string {
	return strings.Replace(url.PathEscape(name), "%40", "@", 1)
}

// details is what the registry says about one version of a package.
type details struct {
	Bins       []string `json:"bins"`
	License    string   `json:"license"`
	Node       string   `json:"node"`
	Size       int64    `json:"size"`
	Deprecated bool     `json:"deprecated"`
}

// manifest is the part of a version's package.json that matters here.
type manifest struct {
	Name       string          `json:"name"`
	Bin        json.RawMessage `json:"bin"` // "path" or {"cmd": "path"}
	License    json.RawMessage `json:"license"`
	Engines    json.RawMessage `json:"engines"`
	Deprecated json.RawMessage `json:"deprecated"`
	Dist       struct {
		UnpackedSize int64 `json:"unpackedSize"`
	} `json:"dist"`
}

// bins lists the commands a package.json "bin" installs. A plain string
// installs one command named after the package (without its scope).
func bins(name string, raw json.RawMessage) []string {
	var one string
	if json.Unmarshal(raw, &one) == nil {
		if one == "" {
			return nil
		}
		return []string{name[strings.LastIndexByte(name, '/')+1:]}
	}
	var many map[string]string
	if json.Unmarshal(raw, &many) != nil {
		return nil
	}
	var out []string
	for cmd := range many {
		out = append(out, cmd)
	}
	slices.Sort(out)
	return out
}

func (mf manifest) details() details {
	d := details{Bins: bins(mf.Name, mf.Bin), Size: mf.Dist.UnpackedSize}
	if d.Bins == nil {
		d.Bins = []string{} // a library: remember it as one
	}
	// license is "MIT", or old style {"type": "MIT"}
	if json.Unmarshal(mf.License, &d.License) != nil {
		var l struct{ Type string }
		_ = json.Unmarshal(mf.License, &l)
		d.License = l.Type
	}
	var eng struct{ Node string }
	_ = json.Unmarshal(mf.Engines, &eng)
	d.Node = eng.Node
	// deprecated is a message, or (rarely) a boolean
	var msg string
	var flag bool
	d.Deprecated = json.Unmarshal(mf.Deprecated, &msg) == nil && msg != "" ||
		json.Unmarshal(mf.Deprecated, &flag) == nil && flag
	return d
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
	return filepath.Join(dir, "frumentius", "npm-versions.json")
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

// lookup returns the details of name@version, from the cache or from the
// registry. ok is false when the registry could not be asked.
func lookup(name, version string) (details, bool) {
	key := name + "@" + version
	detMu.Lock()
	loadCache()
	d, ok := detCache[key]
	detMu.Unlock()
	if ok {
		return d, true
	}
	var mf manifest
	if err := getJSON(registry+"/"+pkgPath(name)+"/"+url.PathEscape(version), &mf); err != nil {
		return details{}, false
	}
	if mf.Name == "" {
		mf.Name = name
	}
	d = mf.details()
	detMu.Lock()
	detCache[key] = d
	detDirty = true
	detMu.Unlock()
	return d, true
}

// lookupAll fetches the details of every hit, a few at a time so the
// registry isn't flooded.
func lookupAll(hits []hit) []*details {
	out := make([]*details, len(hits))
	sem := make(chan struct{}, 6)
	var wg sync.WaitGroup
	for i, h := range hits {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			if d, ok := lookup(h.Name, h.Version); ok {
				out[i] = &d
			}
		}()
	}
	wg.Wait()
	saveCache()
	return out
}

/* ---------- what is installed (cached) ---------- */

type installedPkg struct {
	version string
	bins    []string
}

var (
	stateMu    sync.Mutex
	stateReady bool
	installed  map[string]installedPkg
	globalRoot string // where global packages live, e.g. /usr/local/lib/node_modules
	prefix     string // npm's global prefix, e.g. /usr/local
)

// Refresh forgets what is installed; call it after a transaction so the
// next search sees the change.
func Refresh() {
	stateMu.Lock()
	stateReady = false
	stateMu.Unlock()
}

// state reads `npm ls -g` and the installed packages' own package.json
// for the commands they put in PATH.
func state() map[string]installedPkg {
	stateMu.Lock()
	defer stateMu.Unlock()
	if stateReady {
		return installed
	}
	installed = map[string]installedPkg{}
	if out, err := exec.Command("npm", "prefix", "-g").Output(); err == nil {
		prefix = strings.TrimSpace(string(out))
	}
	if out, err := exec.Command("npm", "root", "-g").Output(); err == nil {
		globalRoot = strings.TrimSpace(string(out))
	}
	// npm ls exits non-zero on problems like a missing peer dependency
	// but still prints the list, so the output counts either way
	out, _ := exec.Command("npm", "ls", "-g", "--depth=0", "--json").Output()
	var ls struct {
		Dependencies map[string]struct {
			Version string `json:"version"`
		} `json:"dependencies"`
	}
	if json.Unmarshal(out, &ls) == nil {
		for name, d := range ls.Dependencies {
			p := installedPkg{version: d.Version}
			if globalRoot != "" {
				var mf manifest
				if b, err := os.ReadFile(filepath.Join(globalRoot, name, "package.json")); err == nil &&
					json.Unmarshal(b, &mf) == nil {
					p.bins = bins(name, mf.Bin)
				}
			}
			installed[name] = p
		}
	}
	stateReady = true
	return installed
}

// Prefix is npm's global prefix: programs go in Prefix()/bin.
func Prefix() string {
	state()
	stateMu.Lock()
	defer stateMu.Unlock()
	return prefix
}

// needsRoot reports whether the global prefix belongs to root (the
// default /usr/local on Fedora), so installing there takes sudo.
func needsRoot() bool {
	p := Prefix()
	if p == "" {
		return false
	}
	dir := filepath.Join(p, "lib", "node_modules")
	if _, err := os.Stat(dir); err != nil {
		dir = p
	}
	return syscall.Access(dir, 2 /* W_OK */) != nil
}

// newer reports whether version a is newer than b. Versions are compared
// number by number (1.10.0 > 1.9.3); a pre-release (1.0.0-rc.1) counts as
// older than the release itself.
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

// FormatSize prints bytes in decimal units, like cargo.FormatSize.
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

// repoURL turns a package.json repository into a link a browser opens:
// git+https://github.com/a/b.git -> https://github.com/a/b,
// github:a/b -> https://github.com/a/b.
func repoURL(r string) string {
	r = strings.TrimPrefix(r, "git+")
	r = strings.TrimSuffix(r, ".git")
	switch {
	case strings.HasPrefix(r, "git://"):
		r = "https://" + strings.TrimPrefix(r, "git://")
	case strings.HasPrefix(r, "ssh://git@"):
		r = "https://" + strings.TrimPrefix(r, "ssh://git@")
	case strings.HasPrefix(r, "git@"):
		r = "https://" + strings.Replace(strings.TrimPrefix(r, "git@"), ":", "/", 1)
	case strings.HasPrefix(r, "github:"):
		r = "https://github.com/" + strings.TrimPrefix(r, "github:")
	}
	return r
}
