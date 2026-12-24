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
	"frumentius/internal/packages/gotool"
	"frumentius/internal/packages/npm"
	"frumentius/internal/packages/pipx"
	"frumentius/internal/packages/uv"
	"frumentius/internal/security"
)

// The installed screen (alt+i) lists what is on the system, every package
// manager together ("all") or one at a time, with the updates waiting at
// the bottom next to the filter box. It reuses the main frame: the list
// takes the results' place, the search box filters it, the info pane and
// the selected pane work as usual, and tab / alt+x / enter mark, remove
// and apply through the same review screen.
//
//	┌─ frumentius ─ all 1903 ↑14 ─ dnf 1870 ↑12 ─ flatpak 25 ↑2 ─ cargo 8 ┐
//	│   ripgrep → rg          crates.io  14.1.0 → 14.1.1    cargo         │
//	│ ▌ htop.x86_64           updates    3.4.1 → 3.5.0      dnf      ●    │
//	├─────────────────────────────────────────────────────────────────────┤
//	│ > filter installed packages...                                      │

// savedSearch is the search screen as it was when the installed screen
// opened, put back when it closes.
type savedSearch struct {
	list         results
	input        string
	noResults    bool
	cursorMoved  bool
	descriptions bool
}

type installedState struct {
	on          bool
	tab         int  // 0: all, else the source + 1
	updatesOnly bool // alt+u
	vulnOnly    bool // alt+v
	filter      string

	per     [numSources][]item // everything installed, per source
	loading [numSources]bool
	errs    [numSources]error
	id      int // drops answers of an older load

	// vulnerabilities, see vulns.go
	vulns     [numSources]vulnMap
	scanning  [numSources]bool
	scanned   [numSources]bool
	scanErr   [numSources]error
	announced bool // the verdict of this load was shown

	saved savedSearch
}

type installedMsg struct {
	id    int
	src   source
	items []item
	err   error
}

// loadInstalled asks every package manager what it has installed, side
// by side; each answers on its own, so dnf shows up before the sources
// that ask the network about updates. Only the given sources are asked,
// or all of them when none are.
func loadInstalled(id int, only ...source) tea.Cmd {
	all := [numSources]func() ([]item, error){
		func() ([]item, error) { p, err := dnf.ListInstalled(); return mapItems(p, dnfItem), err },
		func() ([]item, error) { a, err := flatpak.ListInstalled(); return mapItems(a, flatpakItem), err },
		func() ([]item, error) { c, err := cargo.ListInstalled(); return mapItems(c, cargoItem), err },
		func() ([]item, error) { p, err := npm.ListInstalled(); return mapItems(p, npmItem), err },
		func() ([]item, error) { p, err := uv.ListInstalled(); return mapItems(p, uvItem), err },
		func() ([]item, error) { p, err := pipx.ListInstalled(); return mapItems(p, pipxItem), err },
		func() ([]item, error) { p, err := gotool.ListInstalled(); return mapItems(p, goItem), err },
	}
	cmds := make([]tea.Cmd, 0, len(all))
	for s, f := range all {
		if len(only) > 0 && !slices.Contains(only, source(s)) {
			continue
		}
		cmds = append(cmds, func() tea.Msg {
			items, err := f()
			return installedMsg{id: id, src: source(s), items: items, err: err}
		})
	}
	return tea.Batch(cmds...)
}

// openInstalled swaps the search out for the installed list and loads it
// afresh (what was loaded before shows meanwhile).
func (m *model) openInstalled() tea.Cmd {
	m.inst.saved = savedSearch{list: m.list, input: m.textInput.Value(), noResults: m.noResults,
		cursorMoved: m.cursorMoved, descriptions: m.descriptions}
	m.inst.on = true
	m.focusSel = false
	m.noResults = false
	m.cursorMoved = false
	m.textInput.SetValue(m.inst.filter)
	m.textInput.CursorEnd()
	m.textInput.Placeholder = "Filter installed packages..."
	m.list = results{versions: true}
	m.resize()
	m.rebuildInstalled()
	return tea.Batch(m.reloadInstalled(), m.selectionChanged())
}

func (m *model) reloadInstalled() tea.Cmd {
	m.inst.id++
	m.inst.announced = false
	for s := range numSources {
		m.inst.loading[s] = true
		m.inst.scanning[s] = s != srcFlatpak
	}
	return loadInstalled(m.inst.id)
}

// closeInstalled puts the search screen back as it was; the filter is
// kept for next time.
func (m *model) closeInstalled() tea.Cmd {
	sv := m.inst.saved
	m.inst.filter = m.textInput.Value()
	m.inst.on = false
	if m.vulnZoom {
		m.vulnZoom = false
		m.layout = layoutSplit
	}
	m.focusSel = false
	m.list = sv.list
	m.noResults, m.cursorMoved = sv.noResults, sv.cursorMoved
	m.textInput.SetValue(sv.input)
	m.textInput.CursorEnd()
	m.textInput.Placeholder = searchPlaceholder(m.descriptions)
	m.resize()
	cmd := m.selectionChanged()
	if m.descriptions != sv.descriptions && m.lastQuery != "" { // alt+s was used meanwhile
		m.searchID++
		cmd = tea.Batch(cmd, m.startSearch(m.searchID, m.lastQuery))
	}
	return cmd
}

// rebuildInstalled refills the list from the loaded packages: the current
// tab, the filter, updates only. Updates go at the bottom, the rest above
// them, each a to z upwards. The cursor stays on the package it was on
// once the user moved it, else it goes to the bottom row.
func (m *model) rebuildInstalled() {
	words := strings.Fields(norm(m.textInput.Value()))
	var items []item
	for s := range numSources {
		if m.inst.tab != 0 && m.inst.tab != int(s)+1 {
			continue
		}
		for _, it := range m.inst.per[s] {
			if m.inst.updatesOnly && it.status != dnf.Upgradable {
				continue
			}
			if m.inst.vulnOnly && len(m.inst.vulnsOf(it)) == 0 {
				continue
			}
			if !m.installedMatch(it, words) {
				continue
			}
			items = append(items, it)
		}
	}
	slices.SortStableFunc(items, func(a, b item) int {
		if m.inst.vulnOnly { // the worst at the bottom
			if c := cmp.Compare(security.Worst(m.inst.vulnsOf(b)), security.Worst(m.inst.vulnsOf(a))); c != 0 {
				return c
			}
		}
		au, bu := a.status == dnf.Upgradable, b.status == dnf.Upgradable
		if au != bu {
			if au {
				return -1
			}
			return 1
		}
		return cmp.Or(
			cmp.Compare(strings.ToLower(a.label()), strings.ToLower(b.label())),
			cmp.Compare(a.src, b.src),
			cmp.Compare(a.name, b.name),
		)
	})
	slices.Reverse(items)

	prev, hadPrev := m.list.selected()
	m.list.vulns = m.inst.vulns
	m.list.setItems(items)
	if hadPrev && m.cursorMoved {
		for i, it := range items {
			if it.name == prev.name {
				m.list.selectIdx(i)
				break
			}
		}
	}
}

// installedMatch: every word of the filter is in the package's name (or,
// with alt+s, its description).
func (m model) installedMatch(it item, words []string) bool {
	hay := norm(it.label()) + " " + norm(it.name)
	if m.descriptions {
		hay += " " + norm(it.summary)
	}
	for _, w := range words {
		if !strings.Contains(hay, w) {
			return false
		}
	}
	return true
}

// installedDone takes one source's list.
func (m model) installedDone(msg installedMsg) (tea.Model, tea.Cmd) {
	if msg.id != m.inst.id {
		return m, nil
	}
	m.inst.loading[msg.src] = false
	m.inst.errs[msg.src] = msg.err
	if msg.err == nil || len(msg.items) > 0 {
		m.inst.per[msg.src] = msg.items
	}
	// now its packages can be checked for vulnerabilities
	scan := scanVulns(m.inst.id, msg.src, m.inst.per[msg.src])
	if scan == nil {
		m.inst.scanning[msg.src] = false
	}
	if !m.inst.on {
		return m, scan
	}
	m.rebuildInstalled()
	return m, tea.Batch(scan, m.selectionChanged())
}

// updateInstalled handles the keys that mean something else (or nothing)
// on the installed screen. ok is false for the ones left to the usual
// handling: tab, alt+x, enter, moving, layouts.
func (m model) updateInstalled(msg tea.KeyPressMsg, key string) (tea.Model, tea.Cmd, bool) {
	if cmd, ok := m.vulnKey(key); ok {
		return m, cmd, true
	}
	switch key {
	case "alt+i", "esc":
		return m, m.closeInstalled(), true

	case "alt+right", "alt+]":
		m.switchTab(1)
		return m, m.selectionChanged(), true
	case "alt+left", "alt+[":
		m.switchTab(-1)
		return m, m.selectionChanged(), true

	case "alt+u": // updates only
		m.inst.updatesOnly = !m.inst.updatesOnly
		m.cursorMoved = false
		m.rebuildInstalled()
		return m, m.selectionChanged(), true

	case "alt+w": // the highlighted package's vulnerabilities, full screen
		if m.vulnZoom {
			m.vulnZoom = false
			m.layout = layoutSplit
		} else {
			if _, v, ok := m.currentVulns(); !ok || len(v) == 0 {
				m.flash = dimStyle.Render(" no known vulnerabilities here ")
				return m, nil, true
			}
			m.vulnZoom = true
			m.layout = layoutZoomInfo
			m.focusSel = false
		}
		m.vulnOffset = 0
		m.resize()
		return m, nil, true
	case "alt+z": // leaving the zoom also leaves alt+w
		if m.vulnZoom {
			m.vulnZoom = false
			m.layout = layoutSplit
			m.resize()
			return m, nil, true
		}
		return m, nil, false

	case "alt+v": // vulnerable packages only
		m.inst.vulnOnly = !m.inst.vulnOnly
		m.cursorMoved = false
		m.rebuildInstalled()
		return m, m.selectionChanged(), true

	case "alt+a": // mark every update in view, or unmark them all again;
		// with alt+v, every package an update (for Go, a rebuild) makes safer
		var ups []item
		all := true
		for _, it := range m.list.items {
			fixes := m.inst.vulnOnly && security.AnyFixable(m.inst.vulnsOf(it))
			if it.status == dnf.Upgradable && !m.inst.vulnOnly || fixes {
				ups = append(ups, it)
				all = all && m.sel.marked[it.name] == actInstall
			}
		}
		if len(ups) == 0 {
			m.flash = dimStyle.Render(" no updates here ")
			if m.inst.vulnOnly {
				m.flash = dimStyle.Render(" no update fixes any of these yet ")
			}
			return m, nil, true
		}
		for _, it := range ups {
			switch {
			case all:
				m.sel.unmark(it.name)
			case m.sel.marked[it.name] != actInstall:
				m.sel.unmark(it.name) // a removal mark becomes an update
				m.sel.mark(it, actInstall)
			}
		}
		m.resize()
		return m, m.selectionChanged(), true

	case "alt+r": // ask the package managers again
		return m, m.reloadInstalled(), true

	case "alt+s": // filter descriptions too
		m.descriptions = !m.descriptions
		m.cursorMoved = false
		m.rebuildInstalled()
		return m, m.selectionChanged(), true

	case "alt+f": // sources are for searching; here the tabs pick
		return m, nil, true

	case "ctrl+c", "alt+q", "f5", "tab", "shift+tab", "alt+x", "enter", "alt+l", "alt+p",
		"alt+k", "up", "alt+j", "down", "alt+g", "alt+G", "alt+shift+g", "shift+alt+g",
		"pgup", "pgdown", "alt+pgup", "alt+pgdown":
		return m, nil, false
	}

	// anything else is typed into the filter
	var cmd tea.Cmd
	before := m.textInput.Value()
	m.textInput, cmd = m.textInput.Update(msg)
	if m.textInput.Value() != before {
		m.cursorMoved = false
		m.rebuildInstalled()
		cmd = tea.Batch(cmd, m.selectionChanged())
	}
	return m, cmd, true
}

// installedTabList is the tabs shown: all, then each package manager on
// this system (or with something listed).
func (m model) installedTabList() []int {
	tabs := []int{0}
	for s := range numSources {
		if m.srcStatus[s].available || len(m.inst.per[s]) > 0 {
			tabs = append(tabs, int(s)+1)
		}
	}
	return tabs
}

func (m *model) switchTab(step int) {
	tabs := m.installedTabList()
	i := max(slices.Index(tabs, m.inst.tab), 0)
	m.showTab(tabs[(i+step+len(tabs))%len(tabs)])
}

func (m *model) showTab(t int) {
	m.inst.tab = t
	m.cursorMoved = false
	m.rebuildInstalled()
}

// installedTabs is the tab bar on the top border, at most w cells:
// "all 1903 ↑14 ─ dnf 1870 ↑12 ─ flatpak …", the current tab reversed.
// When that doesn't fit the counts go, then every tab but the current.
func (m model) installedTabs(w int) string {
	type tab struct {
		name     string
		n, ups   int
		vulnPkgs int
		worst    security.Severity
		loading  bool
		err      bool
		src      source
		all, cur bool
	}
	var tabs []tab
	for _, t := range m.installedTabList() {
		tb := tab{cur: t == m.inst.tab}
		srcs := []source{}
		if t == 0 {
			tb.name, tb.all = "all", true
			for s := range numSources {
				srcs = append(srcs, s)
			}
		} else {
			tb.src = source(t - 1)
			tb.name = sourceInfos[tb.src].name
			srcs = append(srcs, tb.src)
		}
		for _, s := range srcs {
			tb.n += len(m.inst.per[s])
			for _, it := range m.inst.per[s] {
				if it.status == dnf.Upgradable {
					tb.ups++
				}
				if v := m.inst.vulnsOf(it); len(v) > 0 {
					tb.vulnPkgs++
					tb.worst = max(tb.worst, security.Worst(v))
				}
			}
			tb.loading = tb.loading || m.inst.loading[s]
			tb.err = tb.err || m.inst.errs[s] != nil
		}
		tabs = append(tabs, tb)
	}

	render := func(t tab, counts bool) string {
		text := t.name
		var extra []string
		if counts {
			if t.n > 0 || !t.loading {
				extra = append(extra, fmt.Sprint(t.n))
			}
		}
		if t.ups > 0 {
			extra = append(extra, fmt.Sprintf("↑%d", t.ups))
		}
		if t.vulnPkgs > 0 {
			extra = append(extra, fmt.Sprintf("▲%d", t.vulnPkgs))
		}
		switch {
		case t.loading:
			extra = append(extra, "…")
		case t.err:
			extra = append(extra, "!")
		}
		if t.cur {
			return cursorStyle.Reverse(true).Render(" " + strings.Join(append([]string{text}, extra...), " ") + " ")
		}
		name := dimStyle.Render(text)
		if !t.all {
			name = sourceTag(t.src)
		}
		s := " " + name
		for _, e := range extra {
			switch {
			case strings.HasPrefix(e, "↑"):
				s += " " + updateStyle.Render(e)
			case strings.HasPrefix(e, "▲"):
				s += " " + severityStyle(t.worst).Render(e)
			case e == "!":
				s += " " + errStyle.Render(e)
			default:
				s += " " + dimStyle.Render(e)
			}
		}
		return s + " "
	}
	join := func(counts, onlyCur bool) string {
		var parts []string
		for _, t := range tabs {
			if onlyCur && !t.cur {
				continue
			}
			parts = append(parts, render(t, counts))
		}
		return strings.Join(parts, hLine)
	}
	for _, try := range []struct{ counts, onlyCur bool }{{true, false}, {false, false}, {true, true}, {false, true}} {
		if l := join(try.counts, try.onlyCur); lipgloss.Width(l) <= w {
			return l
		}
	}
	return ""
}

// installedEmpty is what the list area says when there is nothing to list.
func (m model) installedEmpty() string {
	loading := false
	for s := range numSources {
		if m.inst.tab == 0 || m.inst.tab == int(s)+1 {
			loading = loading || m.inst.loading[s]
		}
	}
	switch {
	case loading:
		return dimStyle.Render("looking at what is installed…")
	case strings.TrimSpace(m.textInput.Value()) != "":
		return dimStyle.Render("nothing installed matches")
	case m.inst.vulnOnly:
		return installedStyle.Render("✓ no known vulnerabilities here")
	case m.inst.updatesOnly:
		return installedStyle.Render("✓ everything here is up to date")
	}
	if m.inst.tab > 0 {
		if err := m.inst.errs[m.inst.tab-1]; err != nil {
			return errStyle.Render(err.Error())
		}
	}
	return dimStyle.Render("nothing installed")
}
