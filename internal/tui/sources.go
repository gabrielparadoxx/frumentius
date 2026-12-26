package tui

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"frumentius/internal/packages/cargo"
	"frumentius/internal/packages/dnf"
	"frumentius/internal/packages/flatpak"
	"frumentius/internal/packages/gotool"
	"frumentius/internal/packages/npm"
	"frumentius/internal/packages/pipx"
	"frumentius/internal/packages/uv"
)

// Centralised search: every query goes to each source side by side and
// the results are merged into one list, each row tagged with where it
// comes from. Sources answer independently, so a fast one shows up
// before a slow one is done.

type source int

const (
	srcDnf source = iota
	srcFlatpak
	srcCargo
	srcNpm
	srcUv
	srcPipx
	srcGo
	numSources
)

var (
	dnfTagStyle     = lipgloss.NewStyle().Foreground(lipgloss.Color("#62A0EA")).Bold(true) // blue
	flatpakTagStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("#2EC2B3")).Bold(true) // teal
	cargoTagStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("#E66100")).Bold(true) // rust orange
	npmTagStyle     = lipgloss.NewStyle().Foreground(lipgloss.Color("#CB3837")).Bold(true) // npm red
	uvTagStyle      = lipgloss.NewStyle().Foreground(lipgloss.Color("#F6D32D")).Bold(true) // python yellow
	pipxTagStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("#57A0D9")).Bold(true) // python blue
	goTagStyle      = lipgloss.NewStyle().Foreground(lipgloss.Color("#00ADD8")).Bold(true) // go cyan
)

// sourceTag is the label at the far right of a result row.
func sourceTag(s source) string {
	switch s {
	case srcFlatpak:
		return flatpakTagStyle.Render("flatpak")
	case srcCargo:
		return cargoTagStyle.Render("cargo")
	case srcNpm:
		return npmTagStyle.Render("npm")
	case srcUv:
		return uvTagStyle.Render("uv")
	case srcPipx:
		return pipxTagStyle.Render("pipx")
	case srcGo:
		return goTagStyle.Render("go")
	}
	return dnfTagStyle.Render("dnf")
}

/* ---------- list item ---------- */

type item struct {
	name   string     // dnf: name.arch, flatpak: id//branch, cargo: crate name, npm/uv/go: npm:name / uv:name / pipx:name / go:path; unique key everywhere
	repo   string     // dnf repo id, flatpak remote, or crates.io
	status dnf.Status // installed / needs an update / neither
	src    source
	app    flatpak.App    // the flatpak details, for flatpak items
	crate  cargo.Crate    // the crate details, for cargo items
	npm    npm.Package    // the package details, for npm items
	uv     uv.Package     // the PyPI project details, for uv and pipx items
	gop    gotool.Program // the program details, for go items

	summary string // one-line description, for ranking description searches

	version    string // installed version, when known
	newVersion string // the version an update brings, when known
}

/* ---------- item constructors, shared by search and the installed screen ---------- */

func mapItems[T any](xs []T, f func(T) item) []item {
	items := make([]item, len(xs))
	for i, x := range xs {
		items[i] = f(x)
	}
	return items
}

// upgradeTo is the version an update brings: latest when it differs
// from what is installed.
func upgradeTo(status dnf.Status, installed, latest string) string {
	if status != dnf.Upgradable || latest == installed {
		return ""
	}
	return latest
}

func dnfItem(p dnf.Package) item {
	return item{name: p.Name, repo: p.Repo, status: p.Status, src: srcDnf, summary: p.Summary,
		version: dropEpoch(p.Version), newVersion: dropEpoch(p.NewVersion)}
}

// dropEpoch shows "2.4.20-1.fc45" for "1:2.4.20-1.fc45": the epoch only
// matters to dnf.
func dropEpoch(evr string) string {
	if _, v, ok := strings.Cut(evr, ":"); ok {
		return v
	}
	return evr
}

func flatpakItem(a flatpak.App) item {
	it := item{name: a.Ref(), repo: a.Remote, status: dnf.Status(a.Status), src: srcFlatpak, app: a,
		summary: a.Summary}
	if a.Status != flatpak.NotInstalled {
		it.version = a.Version
	}
	return it
}

func cargoItem(c cargo.Crate) item {
	s := dnf.Status(c.Status)
	return item{name: c.Name, repo: "crates.io", status: s, src: srcCargo, crate: c, summary: c.Description,
		version: c.InstalledVersion, newVersion: upgradeTo(s, c.InstalledVersion, c.Version)}
}

func npmItem(p npm.Package) item {
	s := dnf.Status(p.Status)
	return item{name: "npm:" + p.Name, repo: "npmjs", status: s, src: srcNpm, npm: p, summary: p.Description,
		version: p.InstalledVersion, newVersion: upgradeTo(s, p.InstalledVersion, p.Version)}
}

func uvItem(p uv.Package) item {
	s := dnf.Status(p.Status)
	return item{name: "uv:" + p.Name, repo: "pypi", status: s, src: srcUv, uv: p, summary: p.Summary,
		version: p.InstalledVersion, newVersion: upgradeTo(s, p.InstalledVersion, p.Version)}
}

func pipxItem(p pipx.Package) item {
	it := uvItem(p)
	it.src, it.name = srcPipx, "pipx:"+p.Name
	if p.Env != "" { // the same project can be installed twice, with --suffix
		it.name = "pipx:" + p.Env
	}
	return it
}

func goItem(p gotool.Program) item {
	s := dnf.Status(p.Status)
	return item{name: "go:" + p.Path, repo: "pkg.go.dev", status: s, src: srcGo, gop: p, summary: p.Synopsis,
		version: p.InstalledVersion, newVersion: upgradeTo(s, p.InstalledVersion, p.Version)}
}

/* ---------- search ---------- */

type searchResultMsg struct {
	id           int
	src          source
	query        string
	descriptions bool
	items        []item
	err          error
}

// searchAll starts one search per source in run, side by side: each runs
// in its own goroutine and answers on its own. With descriptions (alt+s)
// each source also matches its packages' one-line descriptions.
func searchAll(id int, query string, descriptions bool, run [numSources]bool) tea.Cmd {
	all := [numSources]func() tea.Msg{ // in source order
		func() tea.Msg {
			pkgs, err := dnf.Search(query, descriptions)
			return searchResultMsg{id: id, src: srcDnf, query: query, descriptions: descriptions, items: mapItems(pkgs, dnfItem), err: err}
		},
		func() tea.Msg {
			apps, err := flatpak.Search(query, descriptions)
			return searchResultMsg{id: id, src: srcFlatpak, query: query, descriptions: descriptions, items: mapItems(apps, flatpakItem), err: err}
		},
		func() tea.Msg {
			crates, err := cargo.Search(query, descriptions)
			return searchResultMsg{id: id, src: srcCargo, query: query, descriptions: descriptions, items: mapItems(crates, cargoItem), err: err}
		},
		func() tea.Msg {
			pkgs, err := npm.Search(query, descriptions)
			return searchResultMsg{id: id, src: srcNpm, query: query, descriptions: descriptions, items: mapItems(pkgs, npmItem), err: err}
		},
		func() tea.Msg {
			pkgs, err := uv.Search(query, descriptions)
			return searchResultMsg{id: id, src: srcUv, query: query, descriptions: descriptions, items: mapItems(pkgs, uvItem), err: err}
		},
		func() tea.Msg {
			pkgs, err := pipx.Search(query, descriptions)
			return searchResultMsg{id: id, src: srcPipx, query: query, descriptions: descriptions, items: mapItems(pkgs, pipxItem), err: err}
		},
		func() tea.Msg {
			progs, err := gotool.Search(query, descriptions)
			return searchResultMsg{id: id, src: srcGo, query: query, descriptions: descriptions, items: mapItems(progs, goItem), err: err}
		},
	}
	var cmds []tea.Cmd
	for s, f := range all {
		if run[s] {
			cmds = append(cmds, f)
		}
	}
	return tea.Batch(cmds...)
}

// searchNote says which of the sources searched are missing from the
// results: dnf 4, which can't be used, and those that failed (offline).
// Without it the best match of what is left would look like the best there is.
func (m model) searchNote() string {
	if m.lastQuery == "" || m.inst.on {
		return ""
	}
	if m.srcStatus[srcDnf].tooOld && !m.srcOff[srcDnf] {
		return errStyle.Render(" ▲ no dnf results: needs dnf5 ")
	}
	names := m.unanswered()
	if len(names) == 0 {
		return ""
	}
	if len(names) == 1 && errors.Is(m.srcErr[srcFlatpak], flatpak.ErrNoCatalogue) {
		return errStyle.Render(" ▲ no flatpak results: run sudo flatpak update --appstream ")
	}
	s := " ▲ no answer from " + strings.Join(names[:min(len(names), 2)], ", ")
	if len(names) > 2 {
		s += fmt.Sprintf(" +%d", len(names)-2)
	}
	return errStyle.Render(s + " ")
}

// unanswered are the sources whose search failed.
func (m model) unanswered() []string {
	var names []string
	for s, err := range m.srcErr {
		if err != nil && !m.srcOff[s] {
			names = append(names, sourceInfos[s].name)
		}
	}
	return names
}

// label is what the user sees for an item: the package name.arch for
// dnf, the app's real name ("KeePassXC") for flatpak, with the branch
// when the same app came up in several ("Rust stable 25.08"), and the
// crate name for cargo, with the program it installs when that is
// called something else ("ripgrep → rg", "ripgrep_all → rga +3"; the
// info pane lists them all). npm packages show the same way
// ("typescript → tsc").
func (it item) label() string {
	if it.src == srcGo {
		return it.gop.Name
	}
	if it.src == srcCargo || it.src == srcNpm || it.src == srcUv || it.src == srcPipx {
		name, b := it.name, it.crate.Bins
		switch it.src {
		case srcNpm:
			name, b = it.npm.Name, it.npm.Bins
		case srcUv, srcPipx:
			name, b = it.uv.Name, it.uv.Bins
		}
		if len(b) == 0 || slices.Contains(b, name) || slices.Contains(b, name[strings.LastIndexByte(name, '/')+1:]) {
			return name
		}
		l := name + " → " + b[0]
		if len(b) > 1 {
			l += fmt.Sprintf(" +%d", len(b)-1)
		}
		return l
	}
	if it.src != srcFlatpak {
		return it.name
	}
	l := it.app.Name
	if l == "" {
		l = it.app.ID
	}
	if it.app.MultiBranch {
		l += " " + it.app.Branch
	}
	return l
}

// rankName is the name a query is matched against: "htop" for
// htop.x86_64, "gnu image manipulation program" for org.gimp.GIMP.
func rankName(it item) string {
	switch it.src {
	case srcNpm:
		return strings.ToLower(it.npm.Name)
	case srcUv, srcPipx:
		return strings.ToLower(it.uv.Name)
	case srcGo:
		return strings.ToLower(it.gop.Name)
	}
	if it.src == srcFlatpak {
		if it.app.Name != "" {
			return strings.ToLower(it.app.Name)
		}
		return strings.ToLower(it.app.ID)
	}
	n := it.name
	if i := strings.LastIndexByte(n, '.'); i > 0 {
		n = n[:i]
	}
	return strings.ToLower(n)
}

// idName is the last part of a flatpak id, "gimp" for org.gimp.GIMP.
func idName(it item) string {
	if it.src != srcFlatpak {
		return ""
	}
	id := it.app.ID
	return strings.ToLower(id[strings.LastIndexByte(id, '.')+1:])
}

// norm makes "rust-stable", "rust_stable" and "Rust stable" compare
// equal: lower case, - and _ read as spaces.
func norm(s string) string {
	return strings.NewReplacer("-", " ", "_", " ").Replace(strings.ToLower(s))
}

// match tiers, best first
const (
	tierExact  = iota // "htop" for htop
	tierPrefix        // "htop-dev" for htop
	tierWord          // "Proton Pass" for pass: a word in it starts with the query
	tierInside        // "1password" for pass

	// description searches (alt+s) only: the name doesn't match, its
	// one-line description (plus name) holds every word of the query
	tierDescWord   // each word starts a word there: "… DNS (Domain Name System) server" for dns
	tierDescInside // some word only inside another: "… mDNSResponder …" for dns
	tierNone
)

// rankOf scores how close it is to q: the match tier of its name and
// the name's length (shorter = closer). A flatpak whose id ends in
// exactly the query (org.gimp.GIMP for gimp) counts as an exact match
// even when its name doesn't say so; partial id matches don't count,
// ids are full of words that aren't the app's name.
func rankOf(it item, q string) (tier, length int) {
	if norm(idName(it)) == q || it.src == srcGo && norm(it.gop.Path) == norm(gotool.CleanPath(q)) {
		return tierExact, len(q)
	}
	n := norm(rankName(it))
	switch {
	case n == q:
		tier = tierExact
	case strings.HasPrefix(n, q):
		tier = tierPrefix
	case wordPrefix(n, q):
		tier = tierWord
	case strings.Contains(n, q):
		tier = tierInside
	default:
		tier = descTier(n, norm(it.summary), q)
	}
	return tier, len(n)
}

// descTier ranks a package whose name doesn't hold q by its description:
// every word of q must be in the name or the description somewhere.
func descTier(name, desc, q string) int {
	words := strings.Fields(q)
	if len(words) == 0 || desc == "" {
		return tierNone
	}
	whole := true
	for _, w := range words {
		if !strings.Contains(desc, w) && !strings.Contains(name, w) {
			return tierNone
		}
		if !wordStart(desc, w) && !wordStart(name, w) {
			whole = false
		}
	}
	if whole {
		return tierDescWord
	}
	return tierDescInside
}

// wordStart: some word of n starts with q.
func wordStart(n, q string) bool { return strings.HasPrefix(n, q) || wordPrefix(n, q) }

// wordPrefix: some word of n (split on space, -, _, ., /, and opening
// brackets) starts with q.
func wordPrefix(n, q string) bool {
	for i := 1; i < len(n); i++ {
		switch n[i-1] {
		case ' ', '-', '_', '.', '/', '(', '[':
			if strings.HasPrefix(n[i:], q) {
				return true
			}
		}
	}
	return false
}

// mergeResults ranks all sources' results together, closest first:
// match tier, then shorter names, native arch before i686, dnf before
// flatpak on a tie, then alphabetical. Returned closest last, ready for
// the bottom-up list.
//
// A description search (descriptions) is sorted alphabetically instead,
// a at the bottom and z at the top: there the matches are about a task,
// not a name, so "closest" means little and a-z is easier to scan.
func mergeResults(per [numSources][]item, query string, descriptions bool) []item {
	q := norm(query)
	var all []item
	for _, items := range per {
		all = append(all, items...)
	}
	b2i := func(b bool) int {
		if b {
			return 1
		}
		return 0
	}
	if descriptions {
		slices.SortStableFunc(all, func(a, b item) int {
			return cmp.Or(
				cmp.Compare(rankName(a), rankName(b)),
				cmp.Compare(b2i(strings.HasSuffix(a.name, ".i686")), b2i(strings.HasSuffix(b.name, ".i686"))),
				cmp.Compare(a.src, b.src),
				cmp.Compare(b.app.Branch, a.app.Branch),
				cmp.Compare(strings.ToLower(a.label()), strings.ToLower(b.label())),
			)
		})
		slices.Reverse(all)
		return all
	}
	slices.SortStableFunc(all, func(a, b item) int {
		at, al := rankOf(a, q)
		bt, bl := rankOf(b, q)
		return cmp.Or(
			cmp.Compare(at, bt),
			cmp.Compare(al, bl),
			cmp.Compare(b2i(strings.HasSuffix(a.name, ".i686")), b2i(strings.HasSuffix(b.name, ".i686"))),
			cmp.Compare(a.src, b.src),
			cmp.Compare(strings.ToLower(a.app.Name), strings.ToLower(b.app.Name)),
			cmp.Compare(b.app.Branch, a.app.Branch), // newest branch closest
			cmp.Compare(strings.ToLower(a.label()), strings.ToLower(b.label())),
		)
	})
	slices.Reverse(all)
	return all
}

/* ---------- info ---------- */

type infoTickMsg struct{ pkg string }

type infoResultMsg struct {
	pkg  string
	info string
	err  error
}

func infoPackage(it item) tea.Cmd {
	return func() tea.Msg {
		var info string
		var err error
		switch it.src {
		case srcFlatpak:
			info, err = flatpak.Info(it.app)
		case srcCargo:
			info = cargo.Info(it.crate)
		case srcNpm:
			info = npm.Info(it.npm)
		case srcUv, srcPipx:
			info = uv.Info(it.uv)
		case srcGo:
			info = gotool.Info(it.gop)
		default:
			info, err = dnf.Info(it.name)
		}
		return infoResultMsg{pkg: it.name, info: info, err: err}
	}
}

// itemOf finds a package by name in the current results, or among the
// marked ones (which may come from an older search).
func (m model) itemOf(name string) (item, bool) {
	for _, it := range m.list.items {
		if it.name == name {
			return it, true
		}
	}
	it, ok := m.sel.items[name]
	return it, ok
}
