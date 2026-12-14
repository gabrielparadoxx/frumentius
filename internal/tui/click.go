package tui

import (
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// What a click does (dragging and links in the info pane: infosel.go):
//
//   - a package: go to it; right click: mark / unmark it, like tab; double
//     click: review, like enter
//   - the selected pane: go to that package; right click: unmark it
//   - a package manager's name on the installed screen: show its tab
//   - a key hint on the bottom border: the same as pressing that key
//   - the search box: put the cursor there
//   - a row of the sources screen: go to it; its box, or a right click:
//     turn it on / off
//
// Labels on borders are looked up in the line as it was drawn, so what is
// clicked is always what is on screen there.

const doubleClick = 400 * time.Millisecond

// lastClick is the previous left click on a package, to tell a double one.
type lastClick struct {
	name string
	at   time.Time
}

// labelAt is the label under column x of a drawn border line: the text
// between two pieces of border, "alt+x remove" in "─ alt+x remove ─".
func labelAt(line string, x int) string {
	const border = "─┌┐└┘├┤┬┴"
	col, start := 0, 0
	plain := ansi.Strip(line)
	for i, r := range plain {
		if strings.ContainsRune(border, r) {
			if col > x {
				return strings.TrimSpace(plain[start:i])
			}
			start = i + len(string(r))
			if col == x {
				return ""
			}
		}
		col += ansi.StringWidth(string(r))
	}
	return ""
}

// screenLine is row y as drawn.
func (m model) screenLine(y int) string {
	lines := strings.Split(m.View().Content, "\n")
	if y < 0 || y >= len(lines) {
		return ""
	}
	return lines[y]
}

// hintKeys are the keys the bottom borders show.
var hintKeys = []string{"tab", "enter", "esc", "f1", "f5", "space", "y", "o", "a", "ctrl+c",
	"alt+a", "alt+c", "alt+f", "alt+h", "alt+i", "alt+l", "alt+o", "alt+p", "alt+r", "alt+u", "alt+v", "alt+w", "alt+x", "alt+z"}

// hintKey is the key a label on the bottom border stands for, "" for none:
// "alt+x remove" is alt+x, a message ending in "· alt+v" is alt+v, and a
// mode shown there ("updates only") is the key that turns it off.
func hintKey(label string) string {
	switch label {
	case "updates only":
		return "alt+u"
	case "vulnerable only":
		return "alt+v"
	case "descriptions on":
		return "alt+s"
	}
	first, _, _ := strings.Cut(label, " ")
	if first == "alt+←→" {
		return "alt+right"
	}
	if slices.Contains(hintKeys, first) {
		return first
	}
	if i := strings.LastIndex(label, " · "); i >= 0 {
		if k := label[i+len(" · "):]; slices.Contains(hintKeys, k) {
			return k
		}
	}
	return ""
}

// keyPress is the message pressing key sends.
func keyPress(key string) tea.KeyPressMsg {
	var k tea.Key
	if rest, ok := strings.CutPrefix(key, "alt+"); ok {
		k.Mod, key = tea.ModAlt, rest
	} else if rest, ok := strings.CutPrefix(key, "ctrl+"); ok {
		k.Mod, key = tea.ModCtrl, rest
	}
	switch key {
	case "tab":
		k.Code = tea.KeyTab
	case "enter":
		k.Code = tea.KeyEnter
	case "esc":
		k.Code = tea.KeyEscape
	case "space":
		k.Code = tea.KeySpace
	case "right":
		k.Code = tea.KeyRight
	case "f1":
		k.Code = tea.KeyF1
	case "f5":
		k.Code = tea.KeyF5
	default:
		k.Code = []rune(key)[0]
		if k.Mod == 0 {
			k.Text = key
		}
	}
	return tea.KeyPressMsg(k)
}

// click handles a button press. ok is false when it was not on anything
// that does something, or is the info pane's business.
func (m model) click(ev tea.Mouse) (tea.Model, tea.Cmd, bool) {
	left, right := ev.Button == tea.MouseLeft, ev.Button == tea.MouseRight
	if !left && !right {
		return m, nil, false
	}

	// the bottom border, on every screen
	if left && ev.Y == m.height-1 {
		if k := hintKey(labelAt(m.screenLine(ev.Y), ev.X)); k != "" {
			model, cmd := m.Update(keyPress(k))
			return model, cmd, true
		}
		return m, nil, true
	}
	switch {
	case m.apply.job != nil: // its output pane, see applyMouse
		return m, nil, false
	case m.reviewing: // the vulnerabilities listed there
		if u := linkAtCell(m.screenLine(ev.Y), ev.X); left && u != "" {
			return m, openURL(u), true
		}
		return m, nil, true
	case m.helping:
		return m, nil, true
	case m.filtering:
		m.clickSource(ev)
		return m, nil, true
	}

	resultsH, _ := m.paneHeights()
	resW, selW := m.paneWidths()
	y := ev.Y - m.bannerLines() // frame rows start below the banner

	switch {
	case left && y == 0: // the top border: tabs, "selected (2)"
		name, _, _ := strings.Cut(labelAt(m.screenLine(ev.Y), ev.X), " ")
		if name == "selected" && len(m.sel.order) > 0 && resultsH > 0 {
			m.flash = ""
			m.focusSel = true
			m.selCursor = len(m.sel.order) - 1
			return m, m.selectionChanged(), true
		}
		if !m.inst.on {
			return m, nil, true
		}
		for _, t := range m.installedTabList() {
			if t == 0 && name == "all" || t > 0 && name == sourceInfos[t-1].name {
				m.flash = ""
				m.focusSel = false
				m.showTab(t)
				return m, m.selectionChanged(), true
			}
		}
		return m, nil, true

	case y >= 1 && y <= resultsH && selW > 0 && ev.X >= resW+2: // the selected pane
		i, ok := m.selectedAt(y-1, resultsH)
		if !ok {
			return m, nil, true
		}
		m.flash = ""
		if right {
			m.sel.unmark(m.sel.order[i])
			if i < m.selCursor {
				m.selCursor--
			}
			m.resize()
			return m, m.selectionChanged(), true
		}
		m.focusSel = true
		m.selCursor = i
		return m, m.selectionChanged(), true

	case y >= 1 && y <= resultsH && ev.X >= 1 && ev.X <= resW: // the list
		i, ok := m.list.at(y - 1)
		if !ok {
			return m, nil, true
		}
		m.flash = ""
		m.focusSel = false
		m.list.selectIdx(i)
		m.cursorMoved = true
		it := m.list.items[i]
		if right {
			m.clicked = lastClick{}
			m.sel.toggle(it)
			m.resize() // the selected pane may have appeared/vanished
			return m, m.selectionChanged(), true
		}
		if m.clicked.name == it.name && time.Since(m.clicked.at) < doubleClick {
			m.clicked = lastClick{}
			model, cmd := m.Update(keyPress("enter"))
			return model, cmd, true
		}
		m.clicked = lastClick{it.name, time.Now()}
		return m, m.selectionChanged(), true

	case left && y == m.searchRow():
		m.focusSel = false
		m.placeCursor(ev.X - 1 - ansi.StringWidth(m.textInput.Prompt))
		return m, m.selectionChanged(), true

	case left && ev.Y == m.infoTop()-1: // the verdict above the info pane
		if _, v, ok := m.currentVulns(); ok && len(v) > 0 && labelAt(m.screenLine(ev.Y), ev.X) != "" {
			model, cmd := m.Update(keyPress("alt+w"))
			return model, cmd, true
		}
		return m, nil, true
	}

	if left {
		if u := m.vulnLinkAt(ev.X, ev.Y); u != "" {
			return m, openURL(u), true
		}
	}
	return m, nil, false
}

// searchRow is the frame row of the search box.
func (m model) searchRow() int {
	if resultsH, _ := m.paneHeights(); resultsH > 0 {
		return resultsH + 2
	}
	return 1
}

// placeCursor puts the text cursor at a cell of the search box. Text too
// long for the box is scrolled by the input itself, by an amount it keeps
// to itself: there the cursor stays.
func (m *model) placeCursor(cell int) {
	text := []rune(m.textInput.Value())
	if ansi.StringWidth(string(text)) > m.textInput.Width() {
		return
	}
	col, i := 0, 0
	for i < len(text) && col < cell {
		col += ansi.StringWidth(string(text[i]))
		i++
	}
	m.textInput.SetCursor(i)
}

// vulnLinkAt is the link under a screen cell of the vulnerabilities side.
func (m model) vulnLinkAt(x, y int) string {
	w := m.vulnPaneWidth()
	_, infoH := m.paneHeights()
	row, col := y-m.infoTop(), x-(m.width-1-w)
	if w == 0 || row < 0 || row >= infoH || col < 0 || col >= w {
		return ""
	}
	lines := m.vulnLines(w)
	i := min(m.vulnOffset, max(len(lines)-infoH, 0)) + row
	if i >= len(lines) {
		return ""
	}
	return linkAtCell(lines[i], col)
}

// linkAtCell is where the hyperlink (OSC 8) at a cell of a drawn line
// leads: what looks like a link is one, whatever its text says.
func linkAtCell(line string, cell int) string {
	const start = "\x1b]8;"
	col, url := 0, ""
	for len(line) > 0 {
		seq, width, n, _ := ansi.DecodeSequence(line, ansi.NormalState, nil)
		if strings.HasPrefix(seq, start) { // ESC ] 8 ; params ; url, then BEL or ESC \
			_, url, _ = strings.Cut(seq[len(start):], ";")
			url = strings.TrimSuffix(strings.TrimSuffix(url, "\a"), "\x1b\\")
		}
		if width > 0 && cell >= col && cell < col+width {
			return url
		}
		col += width
		line = line[n:]
	}
	return ""
}

// clickSource is a click on the sources screen: below the top border come
// sourcesHeader lines, then two per source.
func (m *model) clickSource(ev tea.Mouse) {
	row := ev.Y - 1 - sourcesHeader
	if row < 0 || row/2 >= int(numSources) {
		return
	}
	m.srcCursor = row / 2
	// "│ ▌ [x] dnf": the box is cells 4 to 6
	onBox := row%2 == 0 && ev.X >= 4 && ev.X <= 6
	if onBox || ev.Button == tea.MouseRight {
		m.srcOff[m.srcCursor] = !m.srcOff[m.srcCursor]
	}
}
