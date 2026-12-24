package tui

import (
	"strings"

	"charm.land/lipgloss/v2"

	"frumentius/internal/packages/dnf"
)

// results is a minimal fzf-style list: items are drawn bottom-up, so the
// last item sits right above the search box, and that is where the best
// match goes and where the cursor starts.
type results struct {
	items  []item
	cursor int
	top    int // index of the first visible item
	width  int
	height int

	blurred  bool // another pane has focus: no pointer, no cursor colour
	versions bool // installed screen: a version column instead of the installed/update tag
	nameW    int  // widest label among items
	verMax   int  // longest a version may be drawn, see view
	drop     int  // how many columns gave way to the names, see view

	vulns [numSources]vulnMap // installed screen: known vulnerabilities, see vulns.go
}

// maxVersionW is the longest a version gets in the installed list.
const maxVersionW = 24

// minNameW is how much of a name has to fit before other columns go.
const minNameW = 14

// What goes when there is no room for the names, one after the other (it is
// all in the info pane too).
const (
	dropRepo   = iota + 1 // the repo badge
	dropStatus            // installed/update and versions become ✓ and ↑
	dropSource            // the dnf/flatpak tag
)

func (r *results) setItems(items []item) {
	r.items = items
	r.nameW = 0
	for _, it := range items {
		r.nameW = max(r.nameW, lipgloss.Width(it.label()))
	}
	r.cursor = max(len(items)-1, 0) // best match, at the bottom
	r.clamp()
}

func (r *results) setSize(w, h int) { r.width, r.height = w, h; r.clamp() }

func (r *results) selected() (item, bool) {
	if len(r.items) == 0 {
		return item{}, false
	}
	return r.items[r.cursor], true
}

// at is the item drawn on row y of the pane; a short list sits at the
// bottom, so rows above it have none.
func (r results) at(y int) (int, bool) {
	shown := min(r.height, len(r.items)-r.top)
	i := r.top + y - (r.height - shown)
	return i, i >= r.top && i < r.top+shown
}

func (r *results) up()    { r.selectIdx(r.cursor - 1) }
func (r *results) down()  { r.selectIdx(r.cursor + 1) }
func (r *results) first() { r.selectIdx(0) }
func (r *results) last()  { r.selectIdx(len(r.items) - 1) }

func (r *results) selectIdx(i int) {
	r.cursor = min(max(i, 0), max(len(r.items)-1, 0))
	r.clamp()
}

// keep the cursor inside the visible window and the window inside the list
func (r *results) clamp() {
	h := max(r.height, 1)
	if r.cursor < r.top {
		r.top = r.cursor
	}
	if r.cursor >= r.top+h {
		r.top = r.cursor - h + 1
	}
	r.top = min(r.top, max(len(r.items)-h, 0))
	r.top = max(r.top, 0)
}

// column layout shared by every row
const (
	repoGap   = 4 // between the package name and the repo badge
	statusGap = 2 // between the repo badge and the installed/update tag
	sourceGap = 3 // between the installed/update tag and the dnf/flatpak tag
	markGap   = 2 // between the dnf/flatpak tag and the ● / ✗ mark
	vulnGap   = 2 // between the dnf/flatpak tag and the ▲ count (installed screen)

	// The pointer column (▌) is the only thing left of the name, so names
	// start in the same column as the info text
	// (textIndent); the mark goes at the far end of the row instead.
	textIndent = "  "
)

func (r results) view(sel *selection) string {
	if r.height <= 0 {
		return ""
	}
	end := min(r.top+r.height, len(r.items))
	lines := make([]string, 0, r.height)
	// pad on top so a short list hugs the search box
	for range r.height - (end - r.top) {
		lines = append(lines, "")
	}

	markW := markGap + lipgloss.Width(marker(actInstall))
	// the ▲ column after the dnf/flatpak tag, when a row on screen has one
	vulnW := 0
	for _, it := range r.items[r.top:end] {
		vulnW = max(vulnW, lipgloss.Width(vulnTag(r.vulns[it.src][it.name])))
	}
	if vulnW > 0 {
		vulnW += vulnGap
	}
	var badgeW, srcW, statusW, free int
	for r.drop = 0; ; r.drop++ {
		badgeW, srcW = 0, 0
		free = r.width - len(textIndent) - statusGap - vulnW - markW
		if r.drop < dropRepo {
			for _, it := range r.items[r.top:end] {
				badgeW = max(badgeW, lipgloss.Width(repoBadge(it.repo)))
			}
			free -= repoGap + badgeW
		}
		if r.drop < dropSource {
			srcW = lipgloss.Width(sourceTag(srcFlatpak)) // the widest tag
			free -= sourceGap + srcW
		}

		// versions give way before names do: they are cut shorter until the
		// names (up to a sensible width) fit
		for r.verMax = maxVersionW; ; r.verMax-- {
			statusW = 0
			for _, it := range r.items[r.top:end] {
				statusW = max(statusW, lipgloss.Width(r.statusCell(it)))
			}
			if !r.versions || r.verMax <= 6 || free-statusW >= min(r.nameW, 32) {
				break
			}
		}
		if r.drop == dropSource || free-statusW >= min(r.nameW, minNameW) {
			break
		}
	}
	nameW := max(min(r.nameW, free-statusW), 1)

	for i := r.top; i < end; i++ {
		lines = append(lines, r.row(i, sel, nameW, badgeW, statusW, srcW, vulnW))
	}
	return strings.Join(lines, "\n")
}

// row draws: "▌ name.arch       fedora     ✓ installed   dnf      ●", and on
// the installed screen "▌ cups.x86_64   updates   2.4.19 → 2.4.20   dnf  ▲ 1   ●"
func (r results) row(i int, sel *selection, nameW, badgeW, statusW, srcW, vulnW int) string {
	it := r.items[i]

	current := i == r.cursor && !r.blurred
	pointer, name := textIndent, it.label()
	if current {
		pointer = cursorStyle.Render("▌ ")
	}

	if r := []rune(name); len(r) > nameW {
		name = string(r[:max(nameW-1, 0)]) + "…"
	}
	pad := strings.Repeat(" ", max(nameW-lipgloss.Width(name), 0))
	if current {
		name = cursorStyle.Render(name)
	}

	line := pointer + name + pad
	if r.drop < dropRepo {
		badge := repoBadge(it.repo)
		line += strings.Repeat(" ", repoGap) + badge + strings.Repeat(" ", badgeW-lipgloss.Width(badge))
	}
	if statusW > 0 { // only when some row on screen has a status
		tag := r.statusCell(it)
		line += strings.Repeat(" ", statusGap) + tag + strings.Repeat(" ", statusW-lipgloss.Width(tag))
	}
	src := ""
	if r.drop < dropSource {
		src = sourceTag(it.src)
		line += strings.Repeat(" ", sourceGap) + src
	}
	// what the mark goes after: the source tag, or the ▲ column
	last, lastW := src, srcW
	if vulnW > 0 {
		tag := vulnTag(r.vulns[it.src][it.name])
		line += strings.Repeat(" ", srcW-lipgloss.Width(src)+vulnGap) + tag
		last, lastW = tag, vulnW-vulnGap
	}
	if a := sel.marked[it.name]; a != actNone {
		line += strings.Repeat(" ", lastW-lipgloss.Width(last)+markGap) + strings.TrimRight(marker(a), " ")
	}
	return line
}

var (
	installedStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("#26A269")).Bold(true)
	updateStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("#E5A50A")).Bold(true)
)

// statusCell is the column after the repo badge: the installed/update
// tag, or on the installed screen the version ("1.2.3", "1.2.3 → 1.3.0").
func (r results) statusCell(it item) string {
	if r.drop >= dropStatus {
		switch {
		case it.uv.Broken:
			return errStyle.Render("✗")
		case it.status == dnf.Upgradable:
			return updateStyle.Render("↑")
		case it.status == dnf.Installed && !r.versions:
			return installedStyle.Render("✓")
		}
		return ""
	}
	if !r.versions {
		if it.uv.Broken {
			return brokenTag
		}
		return statusTag(it.status)
	}
	n := r.verMax
	if n <= 0 {
		n = maxVersionW
	}
	return r.versionCell(it, n)
}

func (r results) versionCell(it item, n int) string {
	v := clip(it.version, n)
	switch {
	case it.uv.Broken:
		return strings.TrimLeft(dimStyle.Render(v)+" "+brokenTag, " ")
	case it.status == dnf.Upgradable && it.newVersion != "":
		return dimStyle.Render(v+" → ") + updateStyle.Render(clip(it.newVersion, n))
	case it.status == dnf.Upgradable && v != "":
		return dimStyle.Render(v+" ") + updateStyle.Render("↑ update")
	case it.status == dnf.Upgradable:
		return updateStyle.Render("↑ update")
	}
	return dimStyle.Render(v)
}

// brokenTag marks a uv or pipx tool whose Python is gone.
var brokenTag = errStyle.Render("✗ broken")

func statusTag(s dnf.Status) string {
	switch s {
	case dnf.Installed:
		return installedStyle.Render("✓ installed")
	case dnf.Upgradable:
		return updateStyle.Render("↑ update")
	}
	return ""
}
