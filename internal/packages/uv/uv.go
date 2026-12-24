// Package uv is the PyPI counterpart of packages dnf, flatpak, cargo and
// npm, installed with `uv tool`: every tool gets its own virtual
// environment on the system's Python, so nothing is installed into the
// Python that dnf and Fedora itself rely on.
//
// PyPI has no search API, so searching works on the list of every project
// name (PyPI's simple index), downloaded once a day and kept on disk.
// PyPI also doesn't say which projects are programs: that is in each
// wheel's entry_points.txt (console_scripts, gui_scripts) and its
// .data/scripts folder. Only those few kilobytes are read, with HTTP range
// requests, and the answer is kept on disk per version, so most lookups
// never hit the network. Projects with no wheel (sources only) can't be
// checked that way and are left out.
package uv

import (
	"archive/zip"
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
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

// Package is one search result: a PyPI project that installs commands.
type Package struct {
	Name             string
	Version          string // the latest release, what uv tool install would pick
	Summary          string
	Bins             []string // the commands it installs, e.g. [http https httpie]
	License          string
	Python           string // Python versions it supports, when it says
	Size             int64  // size of the wheel itself, dependencies not counted
	Repository       string
	Homepage         string
	Releases         int       // how many versions were published (not counting withdrawn ones)
	FirstRelease     time.Time // when the first of them came out
	InstalledVersion string    // empty when not installed
	Status           Status
	Env              string // see Tool.Env
	Suffix           string // see Tool.Suffix
	Broken           bool   // see Tool.Broken; its Status is Upgradable: installing it again repairs it
}

// setInstalled notes that p is installed, as in.
func (p *Package) setInstalled(in Tool) {
	p.InstalledVersion, p.Env, p.Suffix, p.Broken = in.Version, in.Env, in.Suffix, in.Broken
	p.Status = Installed
	if in.Broken || newer(p.Version, in.Version) {
		p.Status = Upgradable
	}
}

// Key is what an installed tool goes by: its environment's name.
func (p Package) Key() string {
	if p.Env != "" {
		return p.Env
	}
	return normalize(p.Name)
}

// Spec is name pinned to p's version: the one the review showed and checked.
func (p Package) Spec(name string) string {
	if p.Version == "" {
		return name
	}
	return name + "==" + p.Version
}

// Available reports whether uv exists at all; without it every function
// here quietly returns nothing.
func Available() bool {
	_, err := exec.LookPath("uv")
	return err == nil
}

/* ---------- http ---------- */

const userAgent = "frumentius (terminal package manager)"

var client = &http.Client{Timeout: 30 * time.Second}

func get(u string, header map[string]string) (*http.Response, error) {
	req, err := http.NewRequest("GET", u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	for k, v := range header {
		req.Header.Set(k, v)
	}
	return client.Do(req)
}

func getJSON(u string, v any) error {
	resp, err := get(u, map[string]string{"Accept": "application/json"})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("pypi: %s", resp.Status)
	}
	return json.NewDecoder(resp.Body).Decode(v)
}

func cacheDir() string {
	dir, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "frumentius")
}

// writeFile writes then renames, so a crash never leaves half a file.
func writeFile(p string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// normalize is PyPI's name normalization (PEP 503): lower case, runs of
// -, _ and . become one -.
var normRe = regexp.MustCompile(`[-_.]+`)

func normalize(name string) string {
	return normRe.ReplaceAllString(strings.ToLower(name), "-")
}

/* ---------- project details (on disk) ---------- */

// details is what one release of a project holds.
type details struct {
	Bins     []string `json:"bins"`
	HasWheel bool     `json:"wheel"`
}

var (
	detMu     sync.Mutex
	detLoaded bool
	detDirty  bool
	detCache  map[string]details // "normalized-name@version" -> details
)

func detPath() string {
	if d := cacheDir(); d != "" {
		return filepath.Join(d, "pypi-versions.json")
	}
	return ""
}

func loadDetails() {
	if detLoaded {
		return
	}
	detLoaded = true
	detCache = map[string]details{}
	if p := detPath(); p != "" {
		if b, err := os.ReadFile(p); err == nil {
			_ = json.Unmarshal(b, &detCache)
		}
	}
}

func saveDetails() {
	detMu.Lock()
	defer detMu.Unlock()
	if !detDirty {
		return
	}
	if p := detPath(); p != "" {
		if b, err := json.Marshal(detCache); err == nil && writeFile(p, b) == nil {
			detDirty = false
		}
	}
}

// project is what PyPI's JSON API says about a project's latest release.
type project struct {
	Info struct {
		Name           string            `json:"name"`
		Version        string            `json:"version"`
		Summary        string            `json:"summary"`
		License        string            `json:"license"`
		LicenseExpr    string            `json:"license_expression"`
		RequiresPython string            `json:"requires_python"`
		HomePage       string            `json:"home_page"`
		ProjectURLs    map[string]string `json:"project_urls"`
		Yanked         bool              `json:"yanked"`
	} `json:"info"`
	URLs []struct {
		PackageType string `json:"packagetype"`
		Filename    string `json:"filename"`
		URL         string `json:"url"`
		Size        int64  `json:"size"`
		Yanked      bool   `json:"yanked"`
	} `json:"urls"`
	// every version, with its files: only counted, for how established
	// the project is
	Releases map[string][]struct {
		UploadTime time.Time `json:"upload_time_iso_8601"`
		Yanked     bool      `json:"yanked"`
	} `json:"releases"`
}

// history counts the versions that have at least one file still up, and
// finds when the first one was uploaded.
func (p project) history() (n int, first time.Time) {
	for _, files := range p.Releases {
		live := false
		for _, f := range files {
			if f.Yanked {
				continue
			}
			live = true
			if first.IsZero() || f.UploadTime.Before(first) {
				first = f.UploadTime
			}
		}
		if live {
			n++
		}
	}
	return n, first
}

// wheel picks the release file to read: a pure Python wheel if there is
// one, else one built for Linux x86_64, else any wheel.
func (p project) wheel() (u string, size int64, ok bool) {
	best := -1
	for i, f := range p.URLs {
		if f.PackageType != "bdist_wheel" || f.Yanked {
			continue
		}
		if best < 0 || scoreOf(f.Filename) > scoreOf(p.URLs[best].Filename) {
			best = i
		}
	}
	if best < 0 {
		return "", 0, false
	}
	return p.URLs[best].URL, p.URLs[best].Size, true
}

func scoreOf(filename string) int {
	switch {
	case strings.HasSuffix(filename, "-none-any.whl"):
		return 3
	case strings.Contains(filename, "linux") && strings.Contains(filename, "x86_64"):
		return 2
	}
	return 1
}

// info fetches a project's latest release from PyPI.
func info(name string) (project, error) {
	var p project
	err := getJSON("https://pypi.org/pypi/"+url.PathEscape(name)+"/json", &p)
	return p, err
}

var (
	runMu    sync.Mutex
	runCache = map[string]Package{}       // normalized name -> package, for this run
	inFlight = map[string]chan struct{}{} // being asked right now; closed when done
)

// lookup returns the project with the commands its latest release
// installs. ok is false when PyPI could not be asked. Answers are kept for
// the rest of the run, so typing a query again doesn't ask again.
func lookup(name string) (Package, bool) {
	key := normalize(name)
	runMu.Lock()
	for {
		if pkg, ok := runCache[key]; ok {
			runMu.Unlock()
			return pkg, true
		}
		wait, busy := inFlight[key]
		if !busy {
			break
		}
		// uv and pipx search side by side for the same projects: let the
		// first one ask
		runMu.Unlock()
		<-wait
		runMu.Lock()
	}
	done := make(chan struct{})
	inFlight[key] = done
	runMu.Unlock()

	pkg, ok := lookupPyPI(name)
	runMu.Lock()
	if ok {
		runCache[key] = pkg
	}
	delete(inFlight, key)
	close(done)
	runMu.Unlock()
	return pkg, ok
}

// lookupPyPI asks PyPI about a project, and reads its wheel's commands
// unless that version was read before.
func lookupPyPI(name string) (Package, bool) {
	p, err := info(name)
	if err != nil || p.Info.Version == "" {
		return Package{}, false
	}
	pkg := Package{
		Name: p.Info.Name, Version: p.Info.Version, Summary: strings.TrimSpace(p.Info.Summary),
		License: p.Info.LicenseExpr, Python: p.Info.RequiresPython,
	}
	if pkg.License == "" && !strings.Contains(p.Info.License, "\n") { // some paste the whole license text
		pkg.License = p.Info.License
	}
	pkg.Repository, pkg.Homepage = projectLinks(p)
	pkg.Releases, pkg.FirstRelease = p.history()

	key := normalize(name) + "@" + p.Info.Version
	detMu.Lock()
	loadDetails()
	d, cached := detCache[key]
	detMu.Unlock()

	wheelURL, size, hasWheel := p.wheel()
	pkg.Size = size
	if !cached {
		d = details{Bins: []string{}, HasWheel: hasWheel}
		if hasWheel {
			bins, err := wheelBins(wheelURL, size)
			if err != nil {
				return pkg, false // try again next time
			}
			d.Bins = bins
		}
		detMu.Lock()
		detCache[key] = d
		detDirty = true
		detMu.Unlock()
	}
	pkg.Bins = d.Bins
	return pkg, true
}

// projectLinks finds the source repository and the homepage among a
// project's links, whatever the author called them.
func projectLinks(p project) (repo, home string) {
	home = p.Info.HomePage
	keys := make([]string, 0, len(p.Info.ProjectURLs))
	for k := range p.Info.ProjectURLs {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		u := p.Info.ProjectURLs[k]
		lk := strings.ToLower(k)
		switch {
		case repo == "" && (strings.Contains(lk, "source") || strings.Contains(lk, "repo") ||
			strings.Contains(lk, "code") || lk == "github"):
			repo = u
		case home == "" && strings.Contains(lk, "home"):
			home = u
		}
	}
	if repo == "" && (strings.Contains(home, "github.com/") || strings.Contains(home, "gitlab.com/") ||
		strings.Contains(home, "codeberg.org/")) {
		repo = home
	}
	return repo, home
}

/* ---------- reading a wheel over HTTP ---------- */

// rangeReader reads a remote file in 64 KiB blocks with HTTP range
// requests, so archive/zip can read a wheel's directory and one file in it
// without downloading the rest.
type rangeReader struct {
	url    string
	size   int64
	blocks map[int64][]byte
}

const blockSize = 64 << 10

func (r *rangeReader) ReadAt(p []byte, off int64) (int, error) {
	n := 0
	for n < len(p) {
		pos := off + int64(n)
		if pos >= r.size {
			return n, io.EOF
		}
		start := pos / blockSize * blockSize
		b, ok := r.blocks[start]
		if !ok {
			end := min(start+blockSize, r.size) - 1
			resp, err := get(r.url, map[string]string{"Range": fmt.Sprintf("bytes=%d-%d", start, end)})
			if err != nil {
				return n, err
			}
			if resp.StatusCode != http.StatusPartialContent {
				resp.Body.Close()
				return n, fmt.Errorf("pypi files: %s", resp.Status)
			}
			b, err = io.ReadAll(resp.Body)
			resp.Body.Close()
			if err != nil {
				return n, err
			}
			r.blocks[start] = b
		}
		k := copy(p[n:], b[pos-start:])
		if k == 0 {
			return n, io.ErrUnexpectedEOF
		}
		n += k
	}
	return n, nil
}

// wheelBins lists the commands a wheel installs: console_scripts and
// gui_scripts from entry_points.txt, plus plain scripts it ships in
// <name>.data/scripts/.
func wheelBins(u string, size int64) ([]string, error) {
	if size <= 0 {
		return nil, fmt.Errorf("unknown wheel size")
	}
	zr, err := zip.NewReader(&rangeReader{url: u, size: size, blocks: map[int64][]byte{}}, size)
	if err != nil {
		return nil, err
	}
	var bins []string
	for _, f := range zr.File {
		dir, base := filepath.Split(f.Name)
		switch {
		case strings.HasSuffix(dir, ".data/scripts/") && base != "":
			bins = append(bins, base)
		case base == "entry_points.txt" && strings.HasSuffix(dir, ".dist-info/"):
			rc, err := f.Open()
			if err != nil {
				return nil, err
			}
			eps, err := entryPointScripts(rc)
			rc.Close()
			if err != nil {
				return nil, err
			}
			bins = append(bins, eps...)
		}
	}
	slices.Sort(bins)
	return slices.Compact(bins), nil
}

// entryPointScripts reads the command names from an entry_points.txt:
//
//	[console_scripts]
//	http = httpie.__main__:main
func entryPointScripts(r io.Reader) ([]string, error) {
	var out []string
	section := ""
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		l := strings.TrimSpace(sc.Text())
		switch {
		case l == "" || strings.HasPrefix(l, "#") || strings.HasPrefix(l, ";"):
		case strings.HasPrefix(l, "["):
			section = strings.Trim(l, "[] ")
		case section == "console_scripts" || section == "gui_scripts":
			if name, _, ok := strings.Cut(l, "="); ok {
				out = append(out, strings.TrimSpace(name))
			}
		}
	}
	return out, sc.Err()
}

/* ---------- what is installed (cached) ---------- */

// Tool is one installed tool, of uv or (see package pipx) pipx.
type Tool struct {
	Name    string // the PyPI project
	Version string
	Bins    []string
	Env     string // its environment, when not simply named after the project (pipx --suffix)
	Suffix  string // what pipx --suffix added to its name
	Broken  bool   // its Python is gone, see BrokenEnv
}

var (
	stateMu    sync.Mutex
	stateReady bool
	installed  map[string]Tool // by normalized name
	binDir     string
	toolDir    string // where the environments are, e.g. ~/.local/share/uv/tools
)

// Refresh forgets what is installed; call it after a transaction so the
// next search sees the change.
func Refresh() {
	stateMu.Lock()
	stateReady = false
	stateMu.Unlock()
}

// state reads `uv tool list`:
//
//	httpie v3.2.4
//	- http
//	- https
//	impacket v0.13.1 [required: impacket==0.13.1]
//	- impacket-secretsdump
func state() map[string]Tool {
	stateMu.Lock()
	defer stateMu.Unlock()
	if stateReady {
		return installed
	}
	installed = map[string]Tool{}
	if out, err := exec.Command("uv", "tool", "dir", "--bin").Output(); err == nil {
		binDir = strings.TrimSpace(string(out))
	}
	if out, err := exec.Command("uv", "tool", "dir").Output(); err == nil {
		toolDir = strings.TrimSpace(string(out))
	}
	out, err := exec.Command("uv", "tool", "list").Output()
	if err == nil {
		cur := ""
		for _, l := range strings.Split(string(out), "\n") {
			l = strings.TrimSpace(l)
			if l == "" {
				continue
			}
			if b, ok := strings.CutPrefix(l, "- "); ok {
				if t, ok := installed[cur]; ok {
					t.Bins = append(t.Bins, strings.TrimSpace(b))
					installed[cur] = t
				}
				continue
			}
			f := strings.Fields(l)
			if len(f) < 2 || !strings.HasPrefix(f[1], "v") {
				cur = ""
				continue
			}
			cur = normalize(f[0])
			installed[cur] = Tool{Name: f[0], Version: strings.TrimPrefix(f[1], "v")}
		}
	}
	addBroken(toolDir, installed)
	stateReady = true
	return installed
}

// addBroken adds the tools uv leaves out of its list because their Python
// is gone, from the receipts in their environments.
func addBroken(dir string, tools map[string]Tool) {
	if dir == "" {
		return
	}
	envs, _ := os.ReadDir(dir)
	for _, e := range envs {
		venv := filepath.Join(dir, e.Name())
		if !e.IsDir() || !BrokenEnv(venv) {
			continue
		}
		b, err := os.ReadFile(filepath.Join(venv, "uv-receipt.toml"))
		if err != nil {
			continue
		}
		tools[e.Name()] = Tool{Name: e.Name(), Version: EnvVersion(venv, e.Name()), Bins: receiptBins(string(b)), Broken: true}
	}
}

// BinDir is where uv puts tools' commands, usually ~/.local/bin.
func BinDir() string {
	state()
	stateMu.Lock()
	defer stateMu.Unlock()
	if binDir != "" {
		return binDir
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "bin")
}

// newer reports whether version a is newer than b, number by number
// (1.10.0 > 1.9.3, 2024.10.1 > 2024.9.30); a pre-release (1.0rc1, 1.0b2,
// 1.0.dev3) counts as older than the release itself.
func newer(a, b string) bool {
	if a == "" || b == "" || a == b {
		return false
	}
	numRe := regexp.MustCompile(`^\d+`)
	split := func(v string) ([]int, bool) {
		v = strings.SplitN(v, "+", 2)[0]
		var n []int
		pre := false
		for _, p := range strings.Split(v, ".") {
			d := numRe.FindString(p)
			x, _ := strconv.Atoi(d)
			n = append(n, x)
			if d != p {
				if !strings.HasPrefix(p[len(d):], "post") {
					pre = true
				}
				break
			}
		}
		return n, pre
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
