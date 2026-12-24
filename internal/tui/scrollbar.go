package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// The info pane and the vulnerabilities beside it wrap what is too long and
// show a scrollbar, on their last column, when there is more than fits. It
// can be clicked and dragged.

// infoRow is one row of the info pane: a piece of a line from a rune
// column on, drawn after pad spaces (to line up with the row above).
type infoRow struct {
	line, col, pad int
	text           string
}

// wrapInfo wraps lines to w cells, at spaces where there are any. The rows
// of a line follow each other without a gap, so any spot can be found back.
func wrapInfo(lines []string, w int) []infoRow {
	w = max(w, 1)
	var rows []infoRow
	for i, l := range lines {
		r := []rune(l)
		hang := hangIndent(r)
		if hang > w/2 {
			hang = 0
		}
		for at, pad := 0, 0; ; pad = hang {
			end, cells, space := at, 0, 0
			for end < len(r) {
				cells += ansi.StringWidth(string(r[end]))
				if cells > w-pad && end > at {
					break
				}
				end++
				if r[end-1] == ' ' {
					space = end
				}
			}
			// not in the indentation: that would leave an empty row
			if end < len(r) && space > at && strings.TrimSpace(string(r[at:space])) != "" &&
				(at > 0 || space > hang) {
				end = space
			}
			rows = append(rows, infoRow{i, at, pad, string(r[at:end])})
			if at = end; at >= len(r) {
				break
			}
		}
	}
	return rows
}

// hangIndent is where the rest of a wrapped line starts: below the value
// in "Name   : value", else below the first letter.
func hangIndent(r []rune) int {
	s := string(r)
	if key, _, ok := strings.Cut(s, " : "); ok {
		return len([]rune(key)) + 3
	}
	return len(r) - len([]rune(strings.TrimLeft(s, " ")))
}

// infoWidth is how wide the description side is.
func (m model) infoWidth() int {
	full := m.width - 2
	if left := m.infoSplit(full); left > 0 {
		return left
	}
	return full
}

// infoRows is the info text as drawn. One column stays free for the bar.
func (m model) infoRows() []infoRow {
	return wrapInfo(m.infoLinesExpanded(), m.infoWidth()-len(textIndent)-1)
}

// scrollInfo moves by step rows.
func (m *model) scrollInfo(step int) {
	end := m.maxInfoOffset()
	m.infoOffset = min(max(min(m.infoOffset, end)+step, 0), end)
}

// infoKey scrolls the info with pgup and pgdn, and with alt also while the
// vulnerabilities beside it have those.
func (m *model) infoKey(key string) bool {
	step := max(m.infoLines()-1, 1)
	switch key {
	case "pgup", "alt+pgup":
		step = -step
	case "pgdown", "alt+pgdown":
	default:
		return false
	}
	if m.infoSelectable() {
		m.scrollInfo(step)
	}
	return true
}

// withBar puts a scrollbar on the last of w columns when the n rows do not
// fit in the ones shown, the first of which is row off.
func withBar(shown []string, w, off, n int) []string {
	h := len(shown)
	if n <= h || h == 0 || w < 2 {
		return shown
	}
	size := max(h*h/n, 1)
	from := off * (h - size) / (n - h)
	out := make([]string, h)
	for i, l := range shown {
		bar := dimStyle.Render("│")
		if i >= from && i < from+size {
			bar = markStyle.Render("█")
		}
		out[i] = fit(l, w-1) + bar
	}
	return out
}

// dragBar is the scrollbar held with the mouse.
type dragBar int

const (
	noBar dragBar = iota
	infoBar
	vulnBar
)

// barAt is the scrollbar under a screen cell.
func (m model) barAt(x, y int) dragBar {
	_, h := m.paneHeights()
	if top := m.infoTop(); y < top || y >= top+h {
		return noBar
	}
	if w := m.vulnPaneWidth(); w > 0 && x == m.width-2 && m.maxVulnOffset(w, h) > 0 {
		return vulnBar
	}
	if m.infoSelectable() && x == m.infoWidth() && m.maxInfoOffset() > 0 {
		return infoBar
	}
	return noBar
}

// barMouse scrolls to where a bar is clicked or dragged. ok is false when
// the event is not about one.
func (m *model) barMouse(msg tea.MouseMsg) bool {
	ev := msg.Mouse()
	switch msg.(type) {
	case tea.MouseClickMsg:
		m.bar = noBar
		if ev.Button == tea.MouseLeft {
			m.bar = m.barAt(ev.X, ev.Y)
		}
	case tea.MouseReleaseMsg:
		held := m.bar != noBar
		m.bar = noBar
		return held
	}
	if m.bar == noBar {
		return false
	}
	_, h := m.paneHeights()
	row := min(max(ev.Y-m.infoTop(), 0), max(h-1, 0))
	to := func(end int) int { return (row*end + (h-1)/2) / max(h-1, 1) }
	if m.bar == vulnBar {
		m.vulnOffset = to(m.maxVulnOffset(m.vulnPaneWidth(), h))
	} else {
		m.infoOffset = to(m.maxInfoOffset())
	}
	return true
}
