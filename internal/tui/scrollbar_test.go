package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestWrapInfo(t *testing.T) {
	lines := []string{"", "Summary : one two three four five", "http://" + strings.Repeat("x", 50), "    indented words going on and on", "short"}
	for w := 1; w < 60; w++ {
		got := make([]string, len(lines))
		for _, r := range wrapInfo(lines, w) {
			if r.col != len([]rune(got[r.line])) {
				t.Fatalf("width %d: row %+v leaves a gap", w, r)
			}
			got[r.line] += r.text
			if n := r.pad + ansi.StringWidth(r.text); n > w {
				t.Fatalf("width %d: row %+v is %d wide", w, r, n)
			}
		}
		if strings.Join(got, "\n") != strings.Join(lines, "\n") {
			t.Fatalf("width %d: text lost: %q", w, got)
		}
	}
	if r := wrapInfo(lines[1:2], 20); len(r) != 3 || r[1].pad != 10 || r[0].text != "Summary : one two " {
		t.Errorf("%+v", r)
	}
}

func TestInfoBar(t *testing.T) {
	m := vulnModel(0)
	bars := func() int {
		return strings.Count(ansi.Strip(strings.Join(m.infoPaneView(m.width-2, m.infoLines()), "\n")), "█")
	}
	if bars() != 0 {
		t.Error("a bar though all of it fits")
	}
	// few lines, but too long ones
	m.info = strings.Repeat("Description : "+strings.Repeat("word ", 400)+"\n", 2) + "THE END"
	if bars() == 0 {
		t.Fatal("no bar")
	}
	for range 30 {
		m, _ = pressKey(m, "pgdown")
	}
	find(t, m, "THE END")
	if m.infoOffset != m.maxInfoOffset() {
		t.Errorf("at %d of %d", m.infoOffset, m.maxInfoOffset())
	}
	for range 30 {
		m, _ = pressKey(m, "pgup")
	}
	if m.infoOffset != 0 {
		t.Errorf("pgup stops at %d", m.infoOffset)
	}

	m.inst.on = false // the search screen scrolls too
	if m, _ = pressKey(m, "pgdown"); m.infoOffset == 0 {
		t.Error("pgdown does nothing on the search screen")
	}
}

func TestDragBars(t *testing.T) {
	m := vulnModel(20)
	for i := range 100 {
		m.info += fmt.Sprintf("\nline %d", i)
	}
	_, h := m.paneHeights()
	top := m.infoTop()
	send := func(msg tea.Msg) {
		next, _ := m.Update(msg)
		m = next.(model)
	}
	for _, c := range []struct {
		x          int
		off, other *int
		end        int
	}{
		{m.infoWidth(), &m.infoOffset, &m.vulnOffset, m.maxInfoOffset()},
		{m.width - 2, &m.vulnOffset, &m.infoOffset, m.maxVulnOffset(m.vulnPaneWidth(), h)},
	} {
		if s := []rune(ansi.Strip(m.screenLine(top))); s[c.x] != '█' {
			t.Errorf("no bar at column %d: %q", c.x, string(s))
		}
		send(tea.MouseClickMsg{X: c.x, Y: top, Button: tea.MouseLeft})
		send(tea.MouseMotionMsg{X: c.x + 3, Y: top + h + 5, Button: tea.MouseLeft})
		if *c.off != c.end || *c.other != 0 {
			t.Errorf("dragged to the end: at %d of %d, the other at %d", *c.off, c.end, *c.other)
		}
		send(tea.MouseMotionMsg{X: c.x, Y: top - 5, Button: tea.MouseLeft})
		send(tea.MouseReleaseMsg{X: c.x, Y: top, Button: tea.MouseLeft})
		if *c.off != 0 || m.bar != noBar || m.infoSel.dragging || m.vulnSel.dragging {
			t.Errorf("dragged back: at %d, holding %v", *c.off, m.bar)
		}
	}
	if m, _ = pressKey(m, "alt+pgdown"); m.infoOffset == 0 || m.vulnOffset != 0 {
		t.Errorf("alt+pgdown: info at %d, vulnerabilities at %d", m.infoOffset, m.vulnOffset)
	}
}

// A link over two rows opens whole from either, and dragging over them
// copies the line as it is.
func TestWrappedLink(t *testing.T) {
	m := clickModel(1)
	url := "https://example.org/" + strings.Repeat("x", 200) + "END"
	m.current, m.info = m.highlighted(), "URL : "+url
	x, y := find(t, m, "https://")
	x2, y2 := find(t, m, "END")
	if y == y2 {
		t.Fatal("not wrapped")
	}
	if m.linkUnder(x, y) != url || m.linkUnder(x2, y2) != url || m.linkUnder(x2+3, y2) != "" {
		t.Errorf("links %q, %q, %q", m.linkUnder(x, y), m.linkUnder(x2, y2), m.linkUnder(x2+3, y2))
	}
	for _, msg := range []tea.Msg{tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft}, tea.MouseReleaseMsg{X: x2 + 3, Y: y2, Button: tea.MouseLeft}} {
		next, _ := m.Update(msg)
		m = next.(model)
	}
	if got := m.selectedInfoText(); got != url {
		t.Errorf("selected %q", got)
	}
}
