package tui

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"frumentius/internal/packages/cargo"
	"frumentius/internal/packages/dnf"
	"frumentius/internal/packages/flatpak"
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
	numSources
)

var (
	dnfTagStyle     = lipgloss.NewStyle().Foreground(lipgloss.Color("#62A0EA")).Bold(true) // blue
	flatpakTagStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("#2EC2B3")).Bold(true) // teal
	cargoTagStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("#E66100")).Bold(true) // rust orange
)

// sourceTag is the label at the far right of a result row.
func sourceTag(s source) string {
	switch s {
	case srcFlatpak:
		return flatpakTagStyle.Render("flatpak")
	case srcCargo:
		return cargoTagStyle.Render("cargo")
	}
	return dnfTagStyle.Render("dnf")
}

/* ---------- list item ---------- */

type item struct {
	name   string     // dnf: name.arch, flatpak: id//branch, cargo: crate name; unique key everywhere
	repo   string     // dnf repo id, flatpak remote, or crates.io
	status dnf.Status // installed / needs an update / neither
	src    source
	app    flatpak.App // the flatpak details, for flatpak items
	crate  cargo.Crate // the crate details, for cargo items

	summary string // one-line description, for ranking description searches
}

/* ---------- search ---------- */

type searchResultMsg struct {
	id    int
	src   source
	items []item
	err   error
}

// searchAll starts one search per source. With descriptions (alt+s)
// each source also matches its packages' one-line descriptions.
func searchAll(id int, query string, descriptions bool) tea.Cmd {
	return tea.Batch(
		func() tea.Msg {
			pkgs, err := dnf.Search(query, descriptions)
			items := make([]item, len(pkgs))
			for i, p := range pkgs {
				items[i] = item{name: p.Name, repo: p.Repo, status: p.Status, src: srcDnf, summary: p.Summary}
			}
			return searchResultMsg{id: id, src: srcDnf, items: items, err: err}
		},
		func() tea.Msg {
			apps, err := flatpak.Search(query, descriptions)
			items := make([]item, len(apps))
			for i, a := range apps {
				items[i] = item{name: a.Ref(), repo: a.Remote, status: dnf.Status(a.Status), src: srcFlatpak, app: a,
					summary: a.Summary}
			}
			return searchResultMsg{id: id, src: srcFlatpak, items: items, err: err}
		},
		func() tea.Msg {
			crates, err := cargo.Search(query, descriptions)
			items := make([]item, len(crates))
			for i, c := range crates {
				items[i] = item{name: c.Name, repo: "crates.io", status: dnf.Status(c.Status), src: srcCargo, crate: c,
					summary: c.Description}
			}
			return searchResultMsg{id: id, src: srcCargo, items: items, err: err}
		},
	)
}

// label is what the user sees for an item: the package name.arch for
// dnf, the app's real name ("KeePassXC") for flatpak, with the branch
// when the same app came up in several ("Rust stable 25.08"), and the
// crate name for cargo, with the program it installs when that is
// called something else ("ripgrep → rg", "ripgrep_all → rga +3"; the
// info pane lists them all).
func (it item) label() string {
	if it.src == srcCargo {
		b := it.crate.Bins
		if len(b) == 0 || slices.Contains(b, it.name) {
			return it.name
		}
		l := it.name + " → " + b[0]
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
	if norm(idName(it)) == q {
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
