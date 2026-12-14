package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"frumentius/internal/packages/dnf"
	"frumentius/internal/packages/npm"
	"frumentius/internal/security"
)

func TestKeyPress(t *testing.T) {
	for _, k := range append([]string{"alt+right", "alt+s"}, hintKeys...) {
		if got := keyPress(k).Keystroke(); got != k {
			t.Errorf("keyPress(%q) sends %q", k, got)
		}
	}
}

func TestHintKey(t *testing.T) {
	for label, want := range map[string]string{
		"alt+x remove": "alt+x", "esc quit": "esc", "alt+←→ tabs": "alt+right", "↑↓ scroll": "",
		"▲ 2 vulnerable packages · alt+v": "alt+v", "updates only": "alt+u", "3 selected": "", "": "",
	} {
		if got := hintKey(label); got != want {
			t.Errorf("hintKey(%q) = %q, want %q", label, got, want)
		}
	}
}

// clickModel is a screen with n packages, the last next to the search box.
func clickModel(n int) model {
	m := initialModel()
	m.srcOff = [numSources]bool{}
	var items []item
	for i := range n {
		items = append(items, item{name: fmt.Sprintf("pkg%02d", i), repo: "fedora", status: dnf.Installed})
	}
	m.width, m.height = 160, 40
	m.list.setItems(items)
	m.resize()
	return m
}

// find is the screen cell where text is drawn.
func find(t *testing.T, m model, text string) (x, y int) {
	t.Helper()
	for y, l := range strings.Split(ansi.Strip(m.View().Content), "\n") {
		if i := strings.Index(l, text); i >= 0 {
			return ansi.StringWidth(l[:i]), y
		}
	}
	t.Fatalf("%q is not on screen", text)
	return 0, 0
}

func clickOn(t *testing.T, m model, text string, b tea.MouseButton) model {
	t.Helper()
	x, y := find(t, m, text)
	next, _ := m.Update(tea.MouseClickMsg{X: x, Y: y, Button: b})
	return next.(model)
}

func TestClickPackages(t *testing.T) {
	for _, n := range []int{3, 60} { // a short list hugs the search box, a long one scrolls
		m := clickModel(n)
		want := fmt.Sprintf("pkg%02d", n-3)
		m = clickOn(t, m, want, tea.MouseLeft)
		if m.highlighted() != want || len(m.sel.order) != 0 {
			t.Fatalf("click on %s went to %s, marked %v", want, m.highlighted(), m.sel.order)
		}
		other := fmt.Sprintf("pkg%02d", n-2)
		m = clickOn(t, m, other, tea.MouseRight)
		if m.highlighted() != other || m.sel.marked[other] != actInstall {
			t.Fatalf("right click on %s: at %s, marked %v", other, m.highlighted(), m.sel.order)
		}
		m = clickOn(t, m, "● "+other, tea.MouseLeft) // in the selected pane
		if !m.focusSel || m.highlighted() != other {
			t.Fatalf("click in the selected pane: focus %v at %s", m.focusSel, m.highlighted())
		}
		m = clickOn(t, m, "● "+other, tea.MouseRight)
		if len(m.sel.order) != 0 || m.focusSel {
			t.Fatalf("right click in the selected pane left %v marked", m.sel.order)
		}
	}
}

func TestDoubleClickReviews(t *testing.T) {
	m := clickModel(5)
	m = clickOn(t, m, "pkg02", tea.MouseLeft)
	m = clickOn(t, m, "pkg03", tea.MouseLeft)
	if m.reviewing {
		t.Fatal("two clicks on different packages opened the review")
	}
	if m = clickOn(t, m, "pkg03", tea.MouseLeft); !m.reviewing {
		t.Fatal("double click did not open the review")
	}
	if m = clickOn(t, m, "esc back", tea.MouseLeft); m.reviewing {
		t.Fatal("clicking esc did not leave the review")
	}
}

func TestClickTabsAndHints(t *testing.T) {
	m := clickModel(5)
	m.inst.per[srcDnf] = m.list.items
	m.inst.per[srcNpm] = []item{{name: "npm:x", src: srcNpm}}
	m = clickOn(t, m, "alt+i installed", tea.MouseLeft)
	if !m.inst.on {
		t.Fatal("clicking alt+i did not open the installed screen")
	}
	if m = clickOn(t, m, "npm 1", tea.MouseLeft); m.inst.tab != int(srcNpm)+1 || m.highlighted() != "npm:x" {
		t.Fatalf("clicking npm shows tab %d at %s", m.inst.tab, m.highlighted())
	}
	if m = clickOn(t, m, "all 6", tea.MouseLeft); m.inst.tab != 0 {
		t.Fatalf("clicking all shows tab %d", m.inst.tab)
	}
}

func TestClickSources(t *testing.T) {
	m := clickModel(1)
	m.filtering = true
	m = clickOn(t, m, "cargo", tea.MouseLeft)
	if m.srcCursor != int(srcCargo) || m.srcOff[srcCargo] {
		t.Fatalf("click on cargo: row %d, off %v", m.srcCursor, m.srcOff)
	}
	if m = clickOn(t, m, "cargo", tea.MouseRight); !m.srcOff[srcCargo] {
		t.Fatal("right click did not turn cargo off")
	}
	if m = clickOn(t, m, "[ ]", tea.MouseLeft); m.srcOff[srcCargo] {
		t.Fatal("clicking the box did not turn cargo on again")
	}
}

func TestClickSearchBox(t *testing.T) {
	m := clickModel(1)
	m.textInput.SetValue("ripgrep")
	if m = clickOn(t, m, "grep", tea.MouseLeft); m.textInput.Position() != 3 {
		t.Errorf("cursor at %d, want 3", m.textInput.Position())
	}
}

func TestLinkUnder(t *testing.T) {
	m := clickModel(1)
	m.current, m.info = m.highlighted(), "Name : x\nURL  : https://example.org/x"
	x, y := find(t, m, "https://")
	if got := m.linkUnder(x, y); got != "https://example.org/x" {
		t.Errorf("link = %q", got)
	}
	if got := m.linkUnder(x, y+3); got != "" {
		t.Errorf("a click below the text opens %q", got)
	}
}

func TestMarkingKeepsCursor(t *testing.T) {
	for _, k := range []string{"tab", "alt+x"} {
		m := clickModel(5)
		m.list.selectIdx(2)
		next, _ := m.Update(keyPress(k))
		m = next.(model)
		if m.highlighted() != "pkg02" || len(m.sel.order) != 1 {
			t.Errorf("%s: cursor at %s, marked %v", k, m.highlighted(), m.sel.order)
		}
	}
}

func TestCVELinks(t *testing.T) {
	many := []string{"CVE-2026-143951", "CVE-2026-143952", "CVE-2026-143953", "CVE-2026-143954", "CVE-2026-143955"}
	for _, c := range []struct {
		src  source
		v    security.Vuln
		want string
	}{
		{srcDnf, security.Vuln{ID: "FEDORA-2026-43f73eff38", CVEs: many, URL: "https://bodhi.fedoraproject.org/updates/FEDORA-2026-43f73eff38"},
			"https://access.redhat.com/security/cve/CVE-2026-143955"},
		{srcNpm, security.Vuln{ID: "GHSA-x", CVEs: many, URL: "https://osv.dev/vulnerability/GHSA-x"},
			"https://osv.dev/vulnerability/GHSA-x"},
	} {
		m := clickModel(1)
		m.inst.on = true
		m.list.items[0].src = c.src
		m.current = m.highlighted()
		m.inst.vulns[c.src] = vulnMap{"pkg00": {c.v}}
		x, y := find(t, m, "CVE-2026-143955") // the last one, wrapped but whole
		for _, dx := range []int{0, 14} {
			if got := m.vulnLinkAt(x+dx, y); got != c.want {
				t.Errorf("%s: link %q, want %q", c.v.ID, got, c.want)
			}
		}
		x, y = find(t, m, c.v.URL)
		if got := m.vulnLinkAt(x, y); got != c.v.URL {
			t.Errorf("advisory link %q, want %q", got, c.v.URL)
		}
	}
}

func TestReviewLinks(t *testing.T) {
	m := clickModel(1)
	m.reviewing = true
	m.rv.ntx.Ops = []npm.Op{{Name: "x", Action: "install", To: "1"}}
	m.rv.safe = safety{names: []string{"npm x 1"}, vulns: map[string][]security.Vuln{"npm x 1": {{ID: "GHSA-x",
		CVEs: []string{"CVE-2026-1111"}, URL: "https://osv.dev/vulnerability/GHSA-x"}}}}
	x, y := find(t, m, "CVE-2026-1111")
	if got := linkAtCell(m.screenLine(y), x); got != "https://osv.dev/vulnerability/GHSA-x" {
		t.Errorf("link %q", got)
	}
	if got := linkAtCell(m.screenLine(y), x-1); got != "" {
		t.Errorf("the cell before it links to %q", got)
	}
}
