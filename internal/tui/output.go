package tui

import (
	"fmt"
	"regexp"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"frumentius/internal/run"
)

// The output pane at the bottom of the apply screen: everything the
// commands printed, long lines wrapped. It keeps to the newest line until
// scrolled up, and then stays where it is. alt+o makes it big, hides it,
// and makes it small again; text is selected by dragging, as in the info
// pane, and alt+c copies all of it.

type outputSize int

const (
	outputSmall outputSize = iota
	outputBig
	outputHidden
)

type output struct {
	size   outputSize
	sized  bool // the user picked the size
	paused bool // scrolled up: top stays, instead of following the end
	top    int  // first row shown while paused
	sel    infoSelection
	note   string // "copied", on the border until the next key
}

// outRow is one row of the pane: a piece of a line, from a rune column on.
type outRow struct {
	line, col int
	text      string
}

func wrapRows(lines []string, w int) []outRow {
	w = max(w, 1)
	rows := make([]outRow, 0, len(lines))
	for i, l := range lines {
		r := []rune(l)
		for at := 0; ; at += w {
			rows = append(rows, outRow{i, at, string(r[at:min(at+w, len(r))])})
			if at+w >= len(r) {
				break
			}
		}
	}
	return rows
}

// outputLines is everything printed, less the empty lines at the end.
func (a apply) outputLines() []string {
	l := a.snap.Lines
	for len(l) > 0 && l[len(l)-1] == "" {
		l = l[:len(l)-1]
	}
	out := make([]string, len(l))
	for i, s := range l {
		out[i] = tighten(s)
	}
	return out
}

var (
	gapRe     = regexp.MustCompile(`(\S) {3,}`)
	textBarRe = regexp.MustCompile(`\[[=> ]{5,}\] *`)
)

// tighten takes the padding and the drawn bar out of a progress line: they
// are made for a wide terminal and would only wrap.
func tighten(l string) string {
	switch {
	case len(l) > 40 && strings.Trim(l, "-") == "":
		return l[:40]
	case strings.Contains(l, "%") && run.IsProgress(l):
		return gapRe.ReplaceAllString(textBarRe.ReplaceAllString(l, ""), "$1  ")
	}
	return l
}

// lastSaid is the last line that is neither empty nor a password prompt.
func (a apply) lastSaid() string {
	for i := len(a.snap.Lines) - 1; i >= 0; i-- {
		if l := a.snap.Lines[i]; strings.TrimSpace(l) != "" && !run.IsPasswordPrompt(l) {
			return l
		}
	}
	return ""
}

const outIndent = 2 // left of the text, with the border 1 more

func (m model) outputRows() []outRow {
	return wrapRows(m.apply.outputLines(), m.width-2-outIndent-1)
}

// outputTop is the first of n rows shown in h.
func (o output) outputTop(n, h int) int {
	end := max(n-h, 0)
	if !o.paused {
		return end
	}
	return min(o.top, end)
}

// scrollOutput moves by step rows; reaching the end follows it again.
func (m *model) scrollOutput(step int) {
	_, h := m.applyHeights()
	n := len(m.outputRows())
	o := &m.apply.out
	o.top = min(max(o.outputTop(n, h)+step, 0), max(n-h, 0))
	o.paused = o.top < max(n-h, 0)
}

// outputKey handles the keys of the pane; they work at a question too.
func (m *model) outputKey(key string) (tea.Cmd, bool) {
	_, h := m.applyHeights()
	o := &m.apply.out
	const all = 1 << 30
	switch key {
	case "alt+o":
		m.setOutput((o.size + 1) % 3)
	case "alt+c":
		text := strings.Join(m.apply.outputLines(), "\n")
		if text == "" {
			return nil, true
		}
		o.note = "all of it copied"
		return copyText(text), true
	case "up", "alt+k":
		m.scrollOutput(-1)
	case "down", "alt+j":
		m.scrollOutput(1)
	case "pgup":
		m.scrollOutput(-max(h-1, 1))
	case "pgdown":
		m.scrollOutput(max(h-1, 1))
	case "home", "alt+g":
		m.scrollOutput(-all)
	case "end", "alt+G", "alt+shift+g", "shift+alt+g":
		m.scrollOutput(all)
	default:
		return nil, false
	}
	return nil, true
}

func (m *model) setOutput(s outputSize) {
	m.apply.out.size, m.apply.out.sized = s, true
	m.scrollOutput(0)
}

func copyText(text string) tea.Cmd {
	return tea.Batch(tea.SetClipboard(text), tea.SetPrimaryClipboard(text), copyLocal(text))
}

// outputPos is the spot in the output under a screen cell, clamped to what
// is shown. ok is false outside the pane.
func (m model) outputPos(x, y int) (p textPos, ok bool) {
	topH, h := m.applyHeights()
	rows := m.outputRows()
	if h == 0 || len(rows) == 0 {
		return p, false
	}
	first := topH + 2 // below the top border and the one of the pane
	ok = y >= first && y < first+h && x >= 1 && x < m.width-1
	i := m.apply.out.outputTop(len(rows), h) + min(max(y-first, 0), h-1)
	if i >= len(rows) { // below the last line: the end of it
		i, x = len(rows)-1, m.width
	}
	r := rows[i]
	return textPos{r.line, r.col + min(max(x-1-outIndent, 0), len([]rune(r.text)))}, ok
}

// applyMouse: a click on the pane's border is alt+o, dragging in the pane
// selects, letting go copies.
func (m model) applyMouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	ev := msg.Mouse()
	o := &m.apply.out
	topH, h := m.applyHeights()
	switch msg.(type) {
	case tea.MouseClickMsg:
		if ev.Button != tea.MouseLeft {
			return m, nil
		}
		o.note, o.sel = "", infoSelection{}
		if h > 0 && ev.Y == topH+1 {
			m.setOutput((o.size + 1) % 3)
			return m, nil
		}
		if p, ok := m.outputPos(ev.X, ev.Y); ok {
			// hold still: new output must not move the text being selected
			o.top, o.paused = o.outputTop(len(m.outputRows()), h), true
			o.sel = infoSelection{from: p, to: p, dragging: true}
		}
	case tea.MouseMotionMsg:
		if !o.sel.dragging {
			return m, nil
		}
		// past an edge it scrolls along
		if ev.Y < topH+2 {
			o.top = max(o.top-1, 0)
		} else if ev.Y >= topH+2+h {
			o.top = min(o.top+1, max(len(m.outputRows())-h, 0))
		}
		o.sel.to, _ = m.outputPos(ev.X, ev.Y)
	case tea.MouseReleaseMsg:
		if !o.sel.dragging {
			return m, nil
		}
		o.sel.dragging = false
		o.sel.to, _ = m.outputPos(ev.X, ev.Y)
		text := o.sel.text(m.apply.outputLines())
		if text == "" {
			o.sel = infoSelection{}
			m.scrollOutput(0) // follows again when it was at the end
			return m, nil
		}
		o.note = "copied"
		return m, copyText(text)
	}
	return m, nil
}

// outputView is the pane's border label and its h lines, full wide.
func (m model) outputView(full, h int) (label string, lines []string) {
	o := m.apply.out
	rows := m.outputRows()
	top := o.outputTop(len(rows), h)
	shown := rows[top:min(top+h, len(rows))]
	for _, r := range shown {
		t := []rune(r.text)
		a, b := o.sel.cols(r.line, r.col+len(t))
		a, b = max(a-r.col, 0), max(b-r.col, 0)
		s := dimStyle.Render(r.text)
		if a < b {
			s = dimStyle.Render(string(t[:a])) + lipgloss.NewStyle().Reverse(true).Render(string(t[a:b])) + dimStyle.Render(string(t[b:]))
		}
		lines = append(lines, strings.Repeat(" ", outIndent)+s)
	}

	label = " output "
	if len(rows) > h {
		label = fmt.Sprintf(" output · %d–%d of %d ", top+1, top+len(shown), len(rows))
	}
	label = dimStyle.Render(label)
	if o.paused && !m.apply.snap.Done {
		label += hLine + " " + keyStyle.Render("end") + " " + hintStyle.Render("follow") + " "
	}
	if o.note != "" {
		label += hLine + installedStyle.Render(" ✓ "+o.note+" ")
	}
	return label, lines
}
