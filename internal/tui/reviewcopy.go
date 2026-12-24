package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// Copying from the review screen: alt+c copies all of it as plain text,
// dragging copies the part dragged over, as in the info and output panes.

// copyWidth is how wide the text of alt+c is laid out: enough that no name
// or version is cut short to fit the screen.
const copyWidth = 1000

// reviewText is the whole review as plain text: title, packages and sizes,
// or the errors. Empty while it is still resolving.
func (m model) reviewText() string {
	if m.rv.loading {
		return ""
	}
	var lines []string
	if errs := m.rv.errLines(); len(errs) > 0 {
		lines = errs // without the bishop
	} else {
		lines = append([]string{m.reviewTitle(), ""}, m.reviewLines(copyWidth)...)
		sum := m.reviewSummary()
		lines = append(append(lines, ""), sum[:]...)
	}
	centered := m.rv.sources() == 0 // padded to the middle of the screen
	var out []string
	for _, l := range lines {
		l = strings.TrimRight(ansi.Strip(l), " ")
		if centered {
			l = strings.TrimSpace(l)
		} else {
			l = strings.TrimPrefix(l, " ") // the margin to the border
		}
		if l == "" && (len(out) == 0 || out[len(out)-1] == "") {
			continue
		}
		out = append(out, l)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

// reviewPlain is the body as drawn, without its colours.
func (m model) reviewPlain() []string {
	return plainLines(m.reviewLines(m.width - 2))
}

// plainLines is lines without colours and links.
func plainLines(lines []string) []string {
	return strings.Split(ansi.Strip(strings.Join(lines, "\n")), "\n")
}

// reviewPos is the spot in lines under a screen cell, clamped to what is
// shown. ok is false outside the body and below its last line.
func (m model) reviewPos(lines []string, x, y int) (p textPos, ok bool) {
	h := m.reviewBodyH()
	off := min(m.rv.offset, max(len(lines)-h, 0))
	p.line = off + min(max(y-1, 0), h-1)
	ok = y >= 1 && y <= h && x >= 1 && x < m.width-1 && p.line < len(lines)
	if p.line >= len(lines) { // below the last line: the end of it
		p.line, x = len(lines)-1, m.width
	}
	p.col = min(max(x-1, 0), len([]rune(lines[p.line])))
	return p, ok
}

// reviewMouse: dragging selects, letting go copies; a plain click on a
// vulnerability opens it.
func (m model) reviewMouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	ev := msg.Mouse()
	sel := &m.rv.sel
	if _, ok := msg.(tea.MouseClickMsg); !ok && !sel.dragging {
		return m, nil
	}
	lines := m.reviewPlain()
	text := strings.Join(lines, "\n")

	switch msg.(type) {
	case tea.MouseClickMsg:
		if ev.Button != tea.MouseLeft {
			return m, nil
		}
		m.rv.note, *sel = "", infoSelection{}
		if p, ok := m.reviewPos(lines, ev.X, ev.Y); ok && !m.rv.loading {
			*sel = infoSelection{info: text, from: p, to: p, dragging: true}
		}

	case tea.MouseMotionMsg:
		if sel.info != text { // the safety check came in: other lines now
			*sel = infoSelection{}
			return m, nil
		}
		// past an edge it scrolls along
		if ev.Y < 1 {
			m.rv.offset = max(m.rv.offset-1, 0)
		} else if ev.Y > m.reviewBodyH() {
			m.rv.offset = min(m.rv.offset+1, m.maxReviewOffset())
		}
		sel.to, _ = m.reviewPos(lines, ev.X, ev.Y)

	case tea.MouseReleaseMsg:
		if sel.info != text {
			*sel = infoSelection{}
			return m, nil
		}
		sel.dragging = false
		sel.to, _ = m.reviewPos(lines, ev.X, ev.Y)
		picked := sel.text(lines)
		if strings.TrimSpace(picked) == "" {
			*sel = infoSelection{}
			if u := linkAtCell(m.screenLine(ev.Y), ev.X); u != "" {
				return m, openURL(u)
			}
			return m, nil
		}
		m.rv.note = "copied"
		return m, copyText(picked)
	}
	return m, nil
}

// highlight reverses the selected part of drawn lines, unless they changed
// since it was selected.
func (sel infoSelection) highlight(lines []string) []string {
	if sel.from == sel.to || sel.info != ansi.Strip(strings.Join(lines, "\n")) {
		return lines
	}
	out := make([]string, len(lines))
	for i, l := range lines {
		r := []rune(ansi.Strip(l))
		if a, b := sel.cols(i, len(r)); a < b {
			ca, cb := ansi.StringWidth(string(r[:a])), ansi.StringWidth(string(r[:b]))
			l = ansi.Cut(l, 0, ca) + lipgloss.NewStyle().Reverse(true).Render(string(r[a:b])) +
				ansi.Cut(l, cb, ansi.StringWidth(l))
		}
		out[i] = l
	}
	return out
}
