package tui

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"
)

// The "selected" pane sits to the right of the results and lists every
// marked package, across searches. It only exists while something is marked.

const (
	selMinWidth  = 22 // narrowest the pane gets (borders included)
	selMaxWidth  = 40 // widest the pane gets (borders included)
	selMinScreen = 60 // below this terminal width there is no room to split
)

// selectedWidth is the width of the selected pane (borders included),
// 0 when it is hidden.
func (m model) selectedWidth() int {
	if len(m.sel.order) == 0 || m.width < selMinScreen {
		return 0
	}
	return min(max(m.width/3, selMinWidth), selMaxWidth)
}

// selectedView draws the marked packages in the order they were marked,
// bottom-aligned like the results so the newest sits next to the search box.
// w and h are the box size, borders included.
func (m model) selectedView(w, h int) string {
	innerW, innerH := max(w-4, 1), max(h-2, 0)

	box := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		Width(w).
		Height(h).
		PaddingLeft(1)

	if innerH == 0 {
		return box.Render("")
	}

	// the highlighted package gets the cursor colour here too
	current := ""
	if it, ok := m.list.selected(); ok {
		current = it.name
	}

	title := countStyle.Render(fmt.Sprintf("selected (%d)", len(m.sel.order)))

	// one line for the title, the rest for names; if they don't all fit,
	// keep the newest and say how many are hidden above
	names := m.sel.order
	room := innerH - 1
	hidden := 0
	if len(names) > room {
		room = max(room-1, 0) // make space for the "+N more" line
		hidden = len(names) - room
		names = names[hidden:]
	}

	lines := []string{title}
	if hidden > 0 {
		lines = append(lines, dimStyle.Render(fmt.Sprintf("  +%d more", hidden)))
	}
	for pad := innerH - len(lines) - len(names); pad > 0; pad-- {
		lines = append(lines, "")
	}
	for _, n := range names {
		lines = append(lines, selectedRow(n, n == current, innerW))
	}
	return box.Render(strings.Join(lines, "\n"))
}

// selectedRow draws "● name.arch", truncated to fit w cells.
func selectedRow(name string, current bool, w int) string {
	nameW := max(w-2, 1)
	if r := []rune(name); len(r) > nameW {
		name = string(r[:max(nameW-1, 0)]) + "…"
	}
	if current {
		name = cursorStyle.Render(name)
	}
	return markStyle.Render("● ") + name
}
