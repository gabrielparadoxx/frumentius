package tui

import (
	"fmt"
	"strings"
)

// The "selected" pane sits to the right of the results and lists every
// marked package, across searches. It only exists while something is marked.

const (
	selMinWidth  = 22 // narrowest the pane gets (borders included)
	selMaxWidth  = 40 // widest the pane gets (borders included)
	selMinScreen = 60 // below this terminal width there is no room to split
)

// selectedWidth is the width of the selected pane (both borders counted),
// 0 when it is hidden.
func (m model) selectedWidth() int {
	if len(m.sel.order) == 0 || m.width < selMinScreen {
		return 0
	}
	return min(max(m.width/3, selMinWidth), selMaxWidth)
}

// selectedTitle is the label drawn on the pane's top border.
func (m model) selectedTitle() string {
	title := fmt.Sprintf(" selected (%d) ", len(m.sel.order))
	if m.focusSel {
		return cursorStyle.Reverse(true).Render(title)
	}
	return countStyle.Render(title)
}

// selectedView draws the marked packages in the order they were marked,
// bottom-aligned like the results so the newest sits next to the search box.
// w and h are the inner size of the pane (borders not included).
func (m model) selectedView(w, h int) string {
	innerW := max(w-2, 1) // one space of padding on each side
	if h <= 0 {
		return ""
	}

	// the highlighted package gets the cursor colour here too
	current := m.highlighted()

	// if they don't all fit, show a window that keeps the cursor (or, when
	// the pane isn't focused, the newest) in view and say how many are hidden
	names := m.sel.order
	hidden := 0
	if len(names) > h {
		room := max(h-1, 0) // make space for the "+N more" line
		end := len(names)
		if m.focusSel && m.selCursor < end-room {
			end = m.selCursor + room
		}
		hidden = len(names) - room
		names = names[end-room : end]
	}

	var lines []string
	if hidden > 0 {
		lines = append(lines, dimStyle.Render(fmt.Sprintf("   +%d more", hidden)))
	}
	for pad := h - len(lines) - len(names); pad > 0; pad-- {
		lines = append(lines, "")
	}
	for _, n := range names {
		lines = append(lines, selectedRow(m.sel.items[n].label(), m.sel.marked[n], n == current, m.focusSel && n == current, innerW))
	}
	return strings.Join(lines, "\n")
}

// selectedRow draws "▌● name.arch" (✗ for removals), truncated to fit w
// cells. The pointer only shows while the pane has focus.
func selectedRow(name string, a action, current, pointer bool, w int) string {
	nameW := max(w-2, 1)
	if r := []rune(name); len(r) > nameW {
		name = string(r[:max(nameW-1, 0)]) + "…"
	}
	if current {
		name = cursorStyle.Render(name)
	}
	lead := " "
	if pointer {
		lead = cursorStyle.Render("▌")
	}
	return lead + marker(a) + name
}

// clampSelCursor keeps the selected-pane cursor on an existing entry and
// drops focus back to the results once nothing is marked any more.
func (m *model) clampSelCursor() {
	if len(m.sel.order) == 0 || m.selectedWidth() == 0 || m.layout == layoutZoomInfo {
		m.focusSel = false
	}
	m.selCursor = min(max(m.selCursor, 0), max(len(m.sel.order)-1, 0))
}
