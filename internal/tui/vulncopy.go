package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// Scrolling and copying the vulnerabilities (vulnpane.go): pgup and pgdn
// (with alt+w also ↑ ↓) scroll them, alt+c copies all of them, dragging
// copies a part.

// scrollVulns moves by step lines.
func (m *model) scrollVulns(step int) {
	_, h := m.paneHeights()
	end := m.maxVulnOffset(m.vulnPaneWidth(), h)
	m.vulnOffset = min(max(min(m.vulnOffset, end)+step, 0), end)
}

// vulnKey handles the keys of the pane; ok is false for the rest.
func (m *model) vulnKey(key string) (cmd tea.Cmd, ok bool) {
	_, h := m.paneHeights()
	page := max(h-1, 1)
	switch key {
	case "alt+c":
		text := m.vulnText()
		if text == "" {
			m.flash = dimStyle.Render(" no known vulnerabilities here ")
			return nil, true
		}
		m.flash = installedStyle.Render(" ✓ vulnerabilities copied ")
		return copyText(text), true
	case "pgup", "pgdown":
	case "up", "down": // the list they otherwise move in is not on screen
		if !m.showVulnsOnly() {
			return nil, false
		}
		page = 1
	default:
		return nil, false
	}
	if m.vulnPaneWidth() == 0 { // they scroll the info then
		return nil, false
	}
	if key == "pgup" || key == "up" {
		page = -page
	}
	m.scrollVulns(page)
	return nil, true
}

// vulnText is the highlighted package and all its vulnerabilities as plain
// text, nothing wrapped. Empty when there are none.
func (m model) vulnText() string {
	it, vulns, ok := m.currentVulns()
	if !ok || len(vulns) == 0 {
		return ""
	}
	head := it.label()
	if it.version != "" {
		head += " " + it.version
	}
	out := []string{head, strings.TrimSpace(ansi.Strip(m.vulnTitle(it, vulns))), ""}
	for _, l := range m.vulnLines(copyWidth) {
		out = append(out, strings.TrimRight(strings.TrimPrefix(ansi.Strip(l), textIndent), " "))
	}
	return strings.Join(out, "\n")
}

// vulnRange is which lines are on screen, "" when all of them are.
func (m model) vulnRange(w int) string {
	_, h := m.paneHeights()
	n := len(m.vulnLines(w))
	if w == 0 || n <= h {
		return ""
	}
	off := min(m.vulnOffset, n-h)
	return dimStyle.Render(fmt.Sprintf(" %d–%d of %d ", off+1, off+h, n))
}

// vulnPos is the spot in lines under a screen cell, clamped to what is
// shown. ok is false outside the pane and below its last line.
func (m model) vulnPos(lines []string, x, y int) (p textPos, ok bool) {
	w := m.vulnPaneWidth()
	_, h := m.paneHeights()
	if w == 0 || h == 0 || len(lines) == 0 {
		return p, false
	}
	row, col := y-m.infoTop(), x-(m.width-1-w)
	p.line = min(m.vulnOffset, max(len(lines)-h, 0)) + min(max(row, 0), h-1)
	ok = row >= 0 && row < h && col >= 0 && col < w && p.line < len(lines)
	if p.line >= len(lines) { // below the last line: the end of it
		p.line, col = len(lines)-1, w
	}
	p.col = min(max(col, 0), len([]rune(lines[p.line])))
	return p, ok
}

// vulnMouse: dragging selects, letting go copies; a plain click on a link
// opens it. ok is false when the event is not the pane's.
func (m model) vulnMouse(msg tea.MouseMsg) (_ tea.Model, _ tea.Cmd, ok bool) {
	ev := msg.Mouse()
	_, press := msg.(tea.MouseClickMsg)
	if !press && !m.vulnSel.dragging {
		return m, nil, false
	}
	var lines []string
	if w := m.vulnPaneWidth(); w > 0 {
		lines = plainLines(m.vulnLines(w))
	}
	text := strings.Join(lines, "\n")
	sel := &m.vulnSel

	if press {
		*sel = infoSelection{}
		p, in := m.vulnPos(lines, ev.X, ev.Y)
		if !in || ev.Button != tea.MouseLeft {
			return m, nil, false
		}
		m.flash = ""
		m.infoSel = infoSelection{}
		*sel = infoSelection{info: text, from: p, to: p, dragging: true}
		return m, nil, true
	}
	if text == "" || sel.info != text { // another package, or a new check
		*sel = infoSelection{}
		return m, nil, true
	}
	switch msg.(type) {
	case tea.MouseMotionMsg:
		// past an edge it scrolls along
		_, h := m.paneHeights()
		if top := m.infoTop(); ev.Y < top {
			m.scrollVulns(-1)
		} else if ev.Y >= top+h {
			m.scrollVulns(1)
		}
		sel.to, _ = m.vulnPos(lines, ev.X, ev.Y)
	case tea.MouseReleaseMsg:
		sel.dragging = false
		sel.to, _ = m.vulnPos(lines, ev.X, ev.Y)
		picked := sel.text(lines)
		if strings.TrimSpace(picked) == "" {
			*sel = infoSelection{}
			if u := m.vulnLinkAt(ev.X, ev.Y); u != "" {
				return m, openURL(u), true
			}
			return m, nil, true
		}
		m.flash = installedStyle.Render(" ✓ copied ")
		return m, copyText(picked), true
	}
	return m, nil, true
}
