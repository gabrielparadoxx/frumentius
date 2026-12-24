package tui

import (
	"os/exec"
	"regexp"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// The app turns on mouse reporting for wheel scrolling, which also stops the
// terminal from selecting text itself. So the info pane does its own:
//
//   - drag with the left button to select; on release the text is copied to
//     the clipboard and to the primary selection (middle-click paste), via
//     OSC 52 escapes (works over ssh) and, for terminals without OSC 52
//     such as GNOME Terminal / Ptyxis, wl-copy or xclip when installed
//   - links (http/https) are underlined; click one to open it in the
//     browser. They are also OSC 8 hyperlinks, for terminals that let you
//     click them past the app (often shift+click or ctrl+shift+click).

var (
	linkStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("#62A0EA")).Underline(true)

	urlRe = regexp.MustCompile(`https?://[^\s<>"'(){}\[\]]+`)
)

// textPos is a spot in the info text: line index and rune column.
type textPos struct{ line, col int }

func (a textPos) before(b textPos) bool {
	return a.line < b.line || a.line == b.line && a.col < b.col
}

// infoSelection is a dragged range in the info text. info is the text it was
// made on: once the pane shows something else the selection is dropped.
type infoSelection struct {
	info     string
	from, to textPos // as dragged; to may come before from
	dragging bool
}

// ordered returns the selection as [start, end).
func (s infoSelection) ordered() (textPos, textPos) {
	if s.to.before(s.from) {
		return s.to, s.from
	}
	return s.from, s.to
}

// infoLinesExpanded is the info text as the pane draws it, line by line.
func (m model) infoLinesExpanded() []string {
	return strings.Split(strings.ReplaceAll(m.info, "\t", "    "), "\n")
}

// infoSelectable says whether the pane shows plain package info, as opposed
// to the not-found cat or an error.
func (m model) infoSelectable() bool {
	_, infoH := m.paneHeights()
	return !m.reviewing && infoH > 0 && m.info != "" &&
		m.infoErr == nil && !(m.lastQuery != "" && m.noResults) && !m.showVulnsOnly()
}

// infoTop is the screen row of the info pane's first line.
func (m model) infoTop() int {
	resultsH, _ := m.paneHeights()
	// rows of the frame (see View): top border, results, separator,
	// search, separator, info
	top := resultsH + 4
	if resultsH == 0 {
		top = 3
	}
	return top + m.bannerLines()
}

// infoPos maps a screen cell to a spot in the info text, clamped to the text.
// ok is false when the cell is outside the info pane.
func (m model) infoPos(x, y int) (p textPos, ok bool) {
	_, infoH := m.paneHeights()
	top := m.infoTop()
	ok = y >= top && y < top+infoH && x >= 1 && x <= m.infoWidth() // the description side only

	rows := m.infoRows()
	i := min(m.infoOffset, m.maxInfoOffset()) + min(max(y-top, 0), max(infoH-1, 0))
	r := rows[min(i, len(rows)-1)]
	p.line = r.line
	p.col = r.col + min(max(x-1-len(textIndent)-r.pad, 0), len([]rune(r.text)))
	return p, ok
}

// linkAt returns the URL under a spot in the info text, if any.
func (m model) linkAt(p textPos) string {
	lines := m.infoLinesExpanded()
	if p.line < 0 || p.line >= len(lines) {
		return ""
	}
	for _, l := range findLinks(lines[p.line]) {
		if p.col >= l.from && p.col < l.to {
			return l.url
		}
	}
	return ""
}

// linkUnder is the URL at a screen cell. infoPos clamps to the text, for
// dragging; a click below the last line or beside a row is not on it.
func (m model) linkUnder(x, y int) string {
	p, ok := m.infoPos(x, y)
	rows := m.infoRows()
	i := min(m.infoOffset, m.maxInfoOffset()) + y - m.infoTop()
	if !ok || i >= len(rows) {
		return ""
	}
	if c := x - 1 - len(textIndent) - rows[i].pad; c < 0 || c >= len([]rune(rows[i].text)) {
		return ""
	}
	return m.linkAt(p)
}

type link struct {
	from, to int // rune columns, [from, to)
	url      string
}

// findLinks finds the URLs in a line, leaving off trailing punctuation that
// is more likely the sentence's than the URL's.
func findLinks(line string) []link {
	var out []link
	for _, loc := range urlRe.FindAllStringIndex(line, -1) {
		u := strings.TrimRight(line[loc[0]:loc[1]], ".,;:!?")
		from := len([]rune(line[:loc[0]]))
		out = append(out, link{from, from + len([]rune(u)), u})
	}
	return out
}

// mouse handles clicks (see click.go for those outside the info pane), and
// drags and releases in the info pane.
func (m model) mouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	ev := msg.Mouse()
	if _, ok := msg.(tea.MouseClickMsg); ok {
		if model, cmd, ok := m.click(ev); ok {
			return model, cmd
		}
	}
	if m.apply.job != nil {
		return m.applyMouse(msg)
	}
	if m.filtering || m.helping {
		return m, nil
	}
	if m.reviewing {
		return m.reviewMouse(msg)
	}
	if m.barMouse(msg) {
		return m, nil
	}
	if model, cmd, ok := m.vulnMouse(msg); ok {
		return model, cmd
	} else if _, press := msg.(tea.MouseClickMsg); press {
		m.vulnSel = infoSelection{}
	}
	if ev.Button != tea.MouseLeft && ev.Button != tea.MouseNone {
		return m, nil
	}

	switch msg.(type) {
	case tea.MouseClickMsg:
		if !m.infoSelectable() {
			return m, nil
		}
		p, ok := m.infoPos(ev.X, ev.Y)
		if !ok {
			m.infoSel = infoSelection{}
			return m, nil
		}
		if ev.Mod.Contains(tea.ModCtrl) {
			m.infoSel = infoSelection{} // links only, no dragging
			if u := m.linkUnder(ev.X, ev.Y); u != "" {
				return m, openURL(u)
			}
			return m, nil
		}
		m.infoSel = infoSelection{info: m.info, from: p, to: p, dragging: true}

	case tea.MouseMotionMsg:
		if !m.infoSel.dragging || m.infoSel.info != m.info {
			return m, nil
		}
		// dragging past the top or bottom edge scrolls the pane
		_, infoH := m.paneHeights()
		if top := m.infoTop(); ev.Y < top {
			m.scrollInfo(-1)
		} else if ev.Y >= top+infoH {
			m.scrollInfo(1)
		}
		m.infoSel.to, _ = m.infoPos(ev.X, ev.Y)

	case tea.MouseReleaseMsg:
		if !m.infoSel.dragging || m.infoSel.info != m.info {
			return m, nil
		}
		m.infoSel.dragging = false
		m.infoSel.to, _ = m.infoPos(ev.X, ev.Y)
		text := m.selectedInfoText()
		if text == "" { // a plain click: nothing to keep highlighted
			m.infoSel = infoSelection{}
			if u := m.linkUnder(ev.X, ev.Y); u != "" {
				return m, openURL(u)
			}
			return m, nil
		}
		return m, copyText(text)
	}
	return m, nil
}

// text is what the selection covers of lines, trailing spaces trimmed from
// each.
func (s infoSelection) text(lines []string) string {
	from, to := s.ordered()
	if from == to {
		return ""
	}
	var out []string
	for i := from.line; i <= to.line && i < len(lines); i++ {
		r := []rune(lines[i])
		a, b := s.cols(i, len(r))
		out = append(out, strings.TrimRight(string(r[a:b]), " "))
	}
	return strings.Join(out, "\n")
}

// cols returns the selected rune columns [a, b) of line i, or a == b when
// none of it is selected.
func (s infoSelection) cols(i, lineLen int) (a, b int) {
	from, to := s.ordered()
	if from == to || i < from.line || i > to.line {
		return 0, 0
	}
	a, b = 0, lineLen
	if i == from.line {
		a = from.col
	}
	if i == to.line {
		b = to.col
	}
	a = min(a, lineLen)
	return a, min(max(b, a), lineLen)
}

func (m model) selectedInfoText() string { return m.infoSel.text(m.infoLinesExpanded()) }

// selectedCols is cols for the info text as it is now.
func (m model) selectedCols(i, lineLen int) (a, b int) {
	if m.infoSel.info != m.info {
		return 0, 0
	}
	return m.infoSel.cols(i, lineLen)
}

// styleInfoRow draws a row of the info (full is the whole line it is from):
// links underlined and hyperlinked, the selection reversed.
// ok is false when the row has neither, so the caller can draw it as usual.
func (m model) styleInfoRow(ir infoRow, full string) (string, bool) {
	r := []rune(ir.text)
	var links []link // those in this row, by its columns
	for _, l := range findLinks(full) {
		l.from, l.to = max(l.from-ir.col, 0), min(l.to-ir.col, len(r))
		if l.from < l.to {
			links = append(links, l)
		}
	}
	sa, sb := m.selectedCols(ir.line, len([]rune(full)))
	sa, sb = min(max(sa-ir.col, 0), len(r)), min(max(sb-ir.col, 0), len(r))
	if len(links) == 0 && sa == sb {
		return ir.text, false
	}

	// what each column is: index into links (or -1), and whether selected
	linkOf := make([]int, len(r))
	for c := range linkOf {
		linkOf[c] = -1
	}
	for li, l := range links {
		for c := l.from; c < l.to && c < len(r); c++ {
			linkOf[c] = li
		}
	}

	var b strings.Builder
	for c := 0; c < len(r); {
		e := c + 1
		sel := c >= sa && c < sb
		for e < len(r) && linkOf[e] == linkOf[c] && (e >= sa && e < sb) == sel {
			e++
		}
		st := lipgloss.NewStyle()
		if li := linkOf[c]; li >= 0 {
			st = linkStyle.Hyperlink(links[li].url)
		}
		if sel {
			st = st.Reverse(true)
		}
		b.WriteString(st.Render(string(r[c:e])))
		c = e
	}
	return b.String(), true
}

// openURL opens a link with the desktop's default handler (the browser).
func openURL(u string) tea.Cmd {
	return func() tea.Msg {
		cmd := exec.Command("xdg-open", u)
		if cmd.Start() == nil {
			go cmd.Wait() // reap it; the browser outlives us anyway
		}
		return nil
	}
}

// copyLocal puts text on the desktop clipboard and primary selection with
// wl-copy (Wayland) or xclip (X11), whichever is installed.
func copyLocal(text string) tea.Cmd {
	return func() tea.Msg {
		var tools [][]string
		if _, err := exec.LookPath("wl-copy"); err == nil {
			tools = [][]string{{"wl-copy"}, {"wl-copy", "--primary"}}
		} else if _, err := exec.LookPath("xclip"); err == nil {
			tools = [][]string{{"xclip", "-selection", "clipboard"}, {"xclip", "-selection", "primary"}}
		}
		for _, t := range tools {
			cmd := exec.Command(t[0], t[1:]...)
			cmd.Stdin = strings.NewReader(text)
			_ = cmd.Run()
		}
		return nil
	}
}
