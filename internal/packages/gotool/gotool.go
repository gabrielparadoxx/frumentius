// Package gotool is the Go counterpart of packages cargo, npm and uv:
// programs installed with `go install path@latest`, built from source into
// GOBIN (usually ~/go/bin).
//
// Go has no package registry with an API. Search reads pkg.go.dev's search
// page, which marks main packages ("command"). It only shows the best
// matching package of each module, often a library inside an app's module
// (lazygit/pkg/config for lazygit), so the module's own page, which lists
// all its commands, is read too; the answer is kept on disk per module
// version. Both are web pages, not an API: if pkg.go.dev changes its
// markup this source finds nothing until it is adapted.
//
// What is installed comes from the binaries themselves: Go records the
// package and module version a program was built from (`go version -m`).
// There is no `go uninstall`; removing deletes the program from GOBIN.
package gotool

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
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

// Program is one search result: a main package go install can build.
type Program struct {
	Name      string // the program's name: the last element of Path
	Path      string // the package, e.g. github.com/jesseduffield/lazygit
	Module    string // the module it is part of, when known
	Version   string // latest version of the module
	Synopsis  string
	License   string
	Published string // date of that version, as pkg.go.dev prints it
	Versions  int    // how many versions the module has published

	InstalledVersion string // empty when not installed
	Status           Status

	// what an installed program was built with (installed programs only)
	GoVersion string   // the Go toolchain, e.g. go1.24.0
	Deps      []Module // the modules compiled into it
}

// Module is one module compiled into a program.
type Module struct{ Path, Version string }

// Available reports whether go exists at all; without it every function
// here quietly returns nothing.
func Available() bool {
	_, err := exec.LookPath("go")
	return err == nil
}

// binName is the name go install gives a package's program: its last path
// element, or the one before a major version suffix (example.com/x/v2 -> x).
func binName(pkg string) string {
	base := path.Base(pkg)
	if regexp.MustCompile(`^v[0-9]+$`).MatchString(base) {
		if d := path.Dir(pkg); d != "." {
			return path.Base(d)
		}
	}
	return base
}

/* ---------- http ---------- */

const userAgent = "frumentius (terminal package manager)"

var client = &http.Client{Timeout: 20 * time.Second}

var errNotFound = errors.New("not found")

func get(u string) ([]byte, error) {
	req, err := http.NewRequest("GET", u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("%s: %w", u, errNotFound)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", u, resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 8<<20))
}

func cacheDir() string {
	dir, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "frumentius")
}

/* ---------- pkg.go.dev search page ---------- */

// snippet is one result of pkg.go.dev's search page.
type snippet struct {
	path, synopsis, version, published, license string
	command                                     bool
	module                                      string // from "Other packages in module …", when shown
}

var (
	snipRe    = regexp.MustCompile(`data-clicked-package="([^"]+)"`)
	synRe     = regexp.MustCompile(`(?s)<p class="SearchSnippet-synopsis"[^>]*>\s*(.*?)\s*</p>`)
	verRe     = regexp.MustCompile(`<strong>(v[^<]+)</strong> published on <span data-test-id="snippet-published"><strong>([^<]+)</strong>`)
	licRe     = regexp.MustCompile(`(?s)data-test-id="snippet-license">\s*<a[^>]*>\s*(.*?)\s*</a>`)
	otherRe   = regexp.MustCompile(`Other packages in module ([^:<]+):`)
	tagRe     = regexp.MustCompile(`<[^>]+>`)
	spaceRe   = regexp.MustCompile(`\s+`)
	cmdChip   = `<span class="go-Chip go-Chip--inverted">command</span>`
	searchURL = "https://pkg.go.dev/search?m=package&limit=50&q="
)

// text turns a bit of HTML into plain one-line text.
func text(s string) string {
	return strings.TrimSpace(spaceRe.ReplaceAllString(html.UnescapeString(tagRe.ReplaceAllString(s, "")), " "))
}

func parseSearch(page string) []snippet {
	var out []snippet
	for _, part := range strings.Split(page, `<div class="SearchSnippet"`)[1:] {
		m := snipRe.FindStringSubmatch(part)
		if m == nil {
			continue
		}
		s := snippet{path: m[1], command: strings.Contains(part, cmdChip)}
		if m := synRe.FindStringSubmatch(part); m != nil {
			s.synopsis = text(m[1])
		}
		if m := verRe.FindStringSubmatch(part); m != nil {
			s.version, s.published = m[1], spaceRe.ReplaceAllString(m[2], " ")
		}
		if m := licRe.FindStringSubmatch(part); m != nil {
			s.license = text(m[1])
		}
		if m := otherRe.FindStringSubmatch(part); m != nil {
			s.module = strings.TrimSpace(m[1])
		}
		out = append(out, s)
	}
	return out
}

/* ---------- module pages (on disk) ---------- */

// moduleCommands is what a module's page says about its programs.
type moduleCommands struct {
	Commands []moduleCommand `json:"commands"`
}

type moduleCommand struct {
	Path     string `json:"path"`
	Synopsis string `json:"synopsis"`
}

var (
	// the module page header: <h1 …>lazygit</h1> then the command chip
	rootCmdRe = regexp.MustCompile(`(?s)<h1 class="UnitHeader-titleHeading"[^>]*>[^<]*</h1>\s*<span class="go-Chip go-Chip--inverted">command</span>`)
	// a row of the directories table that is a command
	dirCmdRe = regexp.MustCompile(`(?s)<a href="/([^"@]+)@[^"/]+(/[^"]*)?">[^<]*</a>\s*` +
		`<span class="go-Chip go-Chip--inverted">command</span>\s*</span>\s*` +
		`(?:<div class="UnitDirectories-mobileSynopsis">([^<]*)</div>)?`)
	overviewRe = regexp.MustCompile(`(?s)<section class="Documentation-overview">.*?<p>(.*?)</p>`)
)

func parseModulePage(module, page string) moduleCommands {
	mc := moduleCommands{Commands: []moduleCommand{}}
	if rootCmdRe.MatchString(page) {
		c := moduleCommand{Path: module}
		if m := overviewRe.FindStringSubmatch(page); m != nil {
			c.Synopsis = text(m[1])
		}
		mc.Commands = append(mc.Commands, c)
	}
	for _, m := range dirCmdRe.FindAllStringSubmatch(page, -1) {
		p := m[1] + m[2]
		if p == module || !strings.HasPrefix(p, module) {
			continue
		}
		mc.Commands = append(mc.Commands, moduleCommand{Path: p, Synopsis: text(m[3])})
	}
	return mc
}

var (
	modMu     sync.Mutex
	modLoaded bool
	modDirty  bool
	modCache  map[string]moduleCommands // "module@version" -> its commands
)

func modPath() string {
	if d := cacheDir(); d != "" {
		return filepath.Join(d, "go-modules.json")
	}
	return ""
}

func loadModCache() {
	if modLoaded {
		return
	}
	modLoaded = true
	modCache = map[string]moduleCommands{}
	if p := modPath(); p != "" {
		if b, err := os.ReadFile(p); err == nil {
			_ = json.Unmarshal(b, &modCache)
		}
	}
}

func saveModCache() {
	modMu.Lock()
	defer modMu.Unlock()
	if !modDirty {
		return
	}
	p := modPath()
	if p == "" {
		return
	}
	b, err := json.Marshal(modCache)
	if err != nil || os.MkdirAll(filepath.Dir(p), 0o755) != nil {
		return
	}
	tmp := p + ".tmp"
	if os.WriteFile(tmp, b, 0o644) == nil && os.Rename(tmp, p) == nil {
		modDirty = false
	}
}

// commandsOf returns the commands in module at version, from the cache or
// its pkg.go.dev page. ok is false when the page could not be read.
func commandsOf(module, version string) (moduleCommands, bool) {
	key := module + "@" + version
	modMu.Lock()
	loadModCache()
	mc, ok := modCache[key]
	modMu.Unlock()
	if ok {
		return mc, true
	}
	b, err := get("https://pkg.go.dev/" + module)
	if err != nil {
		return moduleCommands{}, false
	}
	mc = parseModulePage(module, string(b))
	modMu.Lock()
	modCache[key] = mc
	modDirty = true
	modMu.Unlock()
	return mc, true
}

/* ---------- module proxy ---------- */

// escapePath is the module proxy's case encoding: upper case letters
// become ! and the lower case letter (github.com/BurntSushi -> !burnt!sushi).
func escapePath(p string) string {
	var b strings.Builder
	for _, r := range p {
		if r >= 'A' && r <= 'Z' {
			b.WriteByte('!')
			b.WriteRune(r + ('a' - 'A'))
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// majorRe matches a module's major version suffix: /v2, /v3…
var majorRe = regexp.MustCompile(`/v([0-9]+)$`)

var (
	verMu    sync.Mutex
	verCache = map[string]int{} // path -> number of versions (-1: not a module), for this run
)

// versionList asks the module proxy how many tagged versions the module at
// exactly path has; -1 when path is not a module, 0 when it has no tags.
func versionList(p string) int {
	verMu.Lock()
	n, ok := verCache[p]
	verMu.Unlock()
	if ok {
		return n
	}
	b, err := get("https://proxy.golang.org/" + escapePath(p) + "/@v/list")
	n = -1
	if err == nil {
		n = len(strings.Fields(string(b)))
	}
	verMu.Lock()
	verCache[p] = n
	verMu.Unlock()
	return n
}

// versionCount returns how many tagged versions the module of pkg has,
// over all its major versions: github.com/ffuf/ffuf/v2 counts the v1 tags
// of github.com/ffuf/ffuf too, the same project's history. The module is
// mod when known, else the code host's host/owner/repo, else found by
// asking the proxy about pkg and its parents in turn.
func versionCount(pkg, mod string) int {
	if mod == "" {
		mod = guessModule(pkg)
	}
	if mod != "" {
		base, major := mod, 1
		if m := majorRe.FindStringSubmatch(mod); m != nil {
			base = strings.TrimSuffix(mod, "/"+m[0][1:])
			major, _ = strconv.Atoi(m[1])
		}
		n := max(versionList(base), 0)
		for v := 2; v <= major && v <= 9; v++ {
			n += max(versionList(fmt.Sprintf("%s/v%d", base, v)), 0)
		}
		return n
	}
	for p, i := pkg, 0; p != "." && p != "/" && i < 4; p, i = path.Dir(p), i+1 {
		if n := versionList(p); n >= 0 {
			return n
		}
	}
	return 0
}

/* ---------- what is installed (cached) ---------- */

type installedProg struct {
	name      string // file name in GOBIN
	path      string // package it was built from
	module    string
	version   string
	goVersion string   // toolchain it was built with
	deps      []Module // modules compiled in
}

var (
	stateMu    sync.Mutex
	stateReady bool
	installed  map[string]installedProg // by package path
	gobin      string
)

// Refresh forgets what is installed; call it after a transaction so the
// next search sees the change.
func Refresh() {
	stateMu.Lock()
	stateReady = false
	stateMu.Unlock()
}

var (
	toolOnce sync.Once
	toolVer  string
)

// Toolchain is the version of the go command here, e.g. go1.27.4: what
// go install would build with now.
func Toolchain() string {
	toolOnce.Do(func() {
		if out, err := exec.Command("go", "env", "GOVERSION").Output(); err == nil {
			toolVer = strings.TrimSpace(string(out))
		}
	})
	return toolVer
}

// BinDir is where go install puts programs: GOBIN, else GOPATH/bin.
func BinDir() string {
	state()
	stateMu.Lock()
	defer stateMu.Unlock()
	return gobin
}

// state reads the build info of every program in GOBIN:
//
//	/home/me/go/bin/lazygit: go1.24.0
//		path	github.com/jesseduffield/lazygit
//		mod	github.com/jesseduffield/lazygit	v0.50.0	h1:…
func state() map[string]installedProg {
	stateMu.Lock()
	defer stateMu.Unlock()
	if stateReady {
		return installed
	}
	installed = map[string]installedProg{}
	if out, err := exec.Command("go", "env", "GOBIN", "GOPATH").Output(); err == nil {
		f := strings.Split(strings.TrimSpace(string(out)), "\n")
		switch {
		case len(f) > 0 && strings.TrimSpace(f[0]) != "":
			gobin = strings.TrimSpace(f[0])
		case len(f) > 1:
			gobin = filepath.Join(filepath.SplitList(strings.TrimSpace(f[1]))[0], "bin")
		}
	}
	if gobin != "" {
		if _, err := os.Stat(gobin); err == nil {
			out, _ := exec.Command("go", "version", "-m", gobin).Output()
			var cur *installedProg
			sc := bufio.NewScanner(strings.NewReader(string(out)))
			sc.Buffer(make([]byte, 1<<20), 1<<20)
			flush := func() {
				if cur != nil && cur.path != "" {
					installed[cur.path] = *cur
				}
				cur = nil
			}
			for sc.Scan() {
				l := sc.Text()
				if !strings.HasPrefix(l, "\t") {
					flush()
					if file, gov, ok := strings.Cut(l, ": "); ok {
						cur = &installedProg{name: filepath.Base(file), goVersion: strings.TrimSpace(gov)}
					}
					continue
				}
				f := strings.Fields(l)
				if cur == nil || len(f) < 2 {
					continue
				}
				switch f[0] {
				case "path":
					cur.path = f[1]
				case "mod":
					cur.module = f[1]
					if len(f) > 2 {
						cur.version = f[2]
					}
				case "dep":
					if len(f) > 2 {
						cur.deps = append(cur.deps, Module{Path: f[1], Version: f[2]})
					}
				}
			}
			flush()
		}
	}
	stateReady = true
	return installed
}

// newer reports whether Go module version a is newer than b
// (v1.10.0 > v1.9.3); a pre-release (v1.0.0-rc.1, and pseudo-versions)
// counts as older than the release itself. "(devel)" is never older.
func newer(a, b string) bool {
	if a == "" || b == "" || a == b || b == "(devel)" {
		return false
	}
	split := func(v string) ([]int, bool) {
		v = strings.TrimPrefix(v, "v")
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
