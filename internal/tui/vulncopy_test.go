package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"frumentius/internal/security"
)

func vulnModel(n int) model {
	m := clickModel(3)
	m.inst.on = true
	m.current = m.highlighted()
	m.info = "Name : pkg"
	var v []security.Vuln
	for i := range n {
		v = append(v, security.Vuln{ID: fmt.Sprintf("GHSA-%02d", i), Summary: fmt.Sprintf("summary %02d ", i) + strings.Repeat("long words ", 20) + "end",
			URL: fmt.Sprintf("https://osv.dev/vulnerability/GHSA-%02d", i)})
	}
	m.inst.vulns[srcDnf], m.inst.scanned[srcDnf] = vulnMap{m.current: v}, true
	return m
}

func pressKey(m model, key string) (model, tea.Cmd) {
	var k tea.KeyPressMsg
	switch key {
	case "pgup":
		k = tea.KeyPressMsg{Code: tea.KeyPgUp}
	case "alt+pgdown":
		k = tea.KeyPressMsg{Code: tea.KeyPgDown, Mod: tea.ModAlt}
	case "pgdown":
		k = tea.KeyPressMsg{Code: tea.KeyPgDown}
	case "up":
		k = tea.KeyPressMsg{Code: tea.KeyUp}
	case "down":
		k = tea.KeyPressMsg{Code: tea.KeyDown}
	default:
		k = keyPress(key)
	}
	next, cmd := m.Update(k)
	return next.(model), cmd
}

func TestVulnScroll(t *testing.T) {
	m := vulnModel(20)
	at := m.highlighted()
	if s := ansi.Strip(m.View().Content); !strings.Contains(s, fmt.Sprintf("of %d ", len(m.vulnLines(m.vulnPaneWidth())))) {
		t.Error("does not say there is more:\n" + s)
	}
	m, _ = pressKey(m, "pgdown")
	if m.vulnOffset == 0 || m.infoOffset != 0 {
		t.Errorf("pgdown: vulnerabilities at %d, info at %d", m.vulnOffset, m.infoOffset)
	}
	for range 50 {
		m, _ = pressKey(m, "pgdown")
	}
	find(t, m, "GHSA-19") // the end
	for range 50 {
		m, _ = pressKey(m, "pgup")
	}
	if m.vulnOffset != 0 {
		t.Errorf("pgup stops at %d", m.vulnOffset)
	}
	x, y := find(t, m, "GHSA-00")
	next, _ := m.Update(tea.MouseWheelMsg{X: x, Y: y, Button: tea.MouseWheelDown})
	if m = next.(model); m.vulnOffset != 1 {
		t.Errorf("the wheel went to %d", m.vulnOffset)
	}
	m, _ = pressKey(m, "alt+w")
	if m, _ = pressKey(m, "down"); m.vulnOffset != 1 || m.highlighted() != at {
		t.Errorf("full screen, down: at %d of %s", m.vulnOffset, m.highlighted())
	}
	m, _ = pressKey(m, "alt+w")
	if m, _ = pressKey(m, "up"); m.highlighted() == at {
		t.Error("beside the list, up does not move in it")
	}
}

func TestVulnCopy(t *testing.T) {
	m := vulnModel(20)
	text := m.vulnText()
	if !strings.HasPrefix(text, "pkg02\n▲ 20 vulnerabilities") || strings.Contains(text, "\x1b") ||
		!strings.Contains(text, "summary 19 "+strings.Repeat("long words ", 20)+"end\n") {
		t.Errorf("copied:\n%s", text)
	}
	m, cmd := pressKey(m, "alt+c")
	if cmd == nil || !strings.Contains(ansi.Strip(m.View().Content), "✓ vulnerabilities copied") {
		t.Error("alt+c did not copy, or does not say so")
	}

	for _, zoom := range []bool{false, true} {
		m := vulnModel(20)
		if zoom {
			m, _ = pressKey(m, "alt+w")
		}
		x, y := find(t, m, "GHSA-00")
		x2, y2 := find(t, m, "summary 00")
		var cmd tea.Cmd
		for _, msg := range []tea.Msg{
			tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft},
			tea.MouseMotionMsg{X: x2, Y: y2, Button: tea.MouseLeft},
			tea.MouseReleaseMsg{X: x2 + 7, Y: y2, Button: tea.MouseLeft},
		} {
			var next tea.Model
			next, cmd = m.Update(msg)
			m = next.(model)
		}
		if got := m.vulnSel.text(plainLines(m.vulnLines(m.vulnPaneWidth()))); got != "GHSA-00\n    summary" {
			t.Errorf("zoom %v: selected %q", zoom, got)
		}
		s := m.View().Content
		if cmd == nil || !strings.Contains(ansi.Strip(s), "✓ copied") {
			t.Error("did not copy, or does not say so")
		}
		for _, l := range strings.Split(s, "\n") {
			if w := ansi.StringWidth(l); w != m.width && strings.HasPrefix(ansi.Strip(l), vLine) {
				t.Errorf("a line is %d wide: %q", w, ansi.Strip(l))
			}
		}
	}

	if m = vulnModel(0); m.vulnText() != "" {
		t.Error("copies something without vulnerabilities")
	}
}
