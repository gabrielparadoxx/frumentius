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

	blurred bool // another pane has focus: no pointer, no cursor colour
}

func (r *results) setItems(items []item) {
	r.items = items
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

	badgeW, statusW := 0, 0
	for _, it := range r.items[r.top:end] {
		badgeW = max(badgeW, lipgloss.Width(repoBadge(it.repo)))
		statusW = max(statusW, lipgloss.Width(statusTag(it.status)))
	}
	srcW := lipgloss.Width(sourceTag(srcFlatpak)) // the widest tag
	nameW := min(sel.nameW, r.width-4-repoGap-badgeW-statusGap-statusW-sourceGap-srcW)
	nameW = max(nameW, 1)

	for i := r.top; i < end; i++ {
		lines = append(lines, r.row(i, sel, nameW, badgeW, statusW))
	}
	return strings.Join(lines, "\n")
}

// row draws: "▌ ● name.arch       fedora     ✓ installed   dnf"
func (r results) row(i int, sel *selection, nameW, badgeW, statusW int) string {
	it := r.items[i]

	current := i == r.cursor && !r.blurred
	pointer, name := "  ", it.label()
	if current {
		pointer = cursorStyle.Render("▌ ")
	}
	mark := marker(sel.marked[it.name])

	if r := []rune(name); len(r) > nameW {
		name = string(r[:max(nameW-1, 0)]) + "…"
	}
	pad := strings.Repeat(" ", max(nameW-lipgloss.Width(name), 0)+repoGap)
	if current {
		name = cursorStyle.Render(name)
	}

	badge := repoBadge(it.repo)
	line := pointer + mark + name + pad + badge + strings.Repeat(" ", badgeW-lipgloss.Width(badge))
	if statusW > 0 { // only when some row on screen has a status
		tag := statusTag(it.status)
		line += strings.Repeat(" ", statusGap) + tag + strings.Repeat(" ", statusW-lipgloss.Width(tag))
	}
	return line + strings.Repeat(" ", sourceGap) + sourceTag(it.src)
}

var (
	installedStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("#26A269")).Bold(true)
	updateStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("#E5A50A")).Bold(true)
)

func statusTag(s dnf.Status) string {
	switch s {
	case dnf.Installed:
		return installedStyle.Render("✓ installed")
	case dnf.Upgradable:
		return updateStyle.Render("↑ update")
	}
	return ""
}
