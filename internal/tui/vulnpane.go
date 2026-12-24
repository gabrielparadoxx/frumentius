package tui

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"frumentius/internal/packages/dnf"
	"frumentius/internal/security"
)

// On the installed screen the info pane splits when the highlighted
// package has known vulnerabilities: what the package manager says on the
// left, the vulnerabilities on the right, each scrolling on its own (the
// wheel scrolls the side under the mouse). The verdict sits on the pane's
// top border; alt+w gives the vulnerabilities the whole screen.
//
//	├──────────────────────────────┬─ ▲ 2 vulnerabilities · updating fixes all ─┤
//	│ Secure Socket Tunneling …    │ ● high  FEDORA-2026-b35ba7f977              │
//	│                              │   CVE-2026-138700                           │
//	│ ✓ Installed packages         │   stack-based buffer overflow in …          │
//	│ Name : sstp-client           │   ↑ fixed in 1.0.21-1.fc45, updating gets it│

// splitMinWidth is the narrowest info pane that is split; below it the
// vulnerabilities are behind alt+w.
const splitMinWidth = 70

// currentVulns is the highlighted package and what affects it, when the
// installed screen is up and it has been checked.
func (m model) currentVulns() (item, []security.Vuln, bool) {
	if !m.inst.on || m.current == "" {
		return item{}, nil, false
	}
	it, ok := m.itemOf(m.current)
	if !ok {
		return item{}, nil, false
	}
	return it, m.inst.vulnsOf(it), true
}

// infoSplit is the width of the description side when the info pane is
// split (the vulnerabilities get the rest, after a │), else 0.
func (m model) infoSplit(full int) int {
	_, v, ok := m.currentVulns()
	if !ok || len(v) == 0 || m.vulnZoom || full < splitMinWidth {
		return 0
	}
	return (full - 1) / 2
}

// showVulnsOnly: alt+w, and there is something to show.
func (m model) showVulnsOnly() bool {
	_, v, ok := m.currentVulns()
	return ok && len(v) > 0 && m.vulnZoom
}

// infoRule is the border above the info pane, carrying the verdict about
// the highlighted package's vulnerabilities on the installed screen.
func (m model) infoRule(full int) string {
	it, vulns, ok := m.currentVulns()
	if !ok {
		return rule("├", "", "┤", []int{full})
	}
	title := m.vulnTitle(it, vulns)
	// which lines are on screen, when there are more; alone when there is
	// no room for both
	if at := m.vulnRange(m.vulnPaneWidth()); at != "" {
		if both := title + hLine + at; lipgloss.Width(both) < m.vulnPaneWidth() {
			title = both
		} else if lipgloss.Width(title) >= m.vulnPaneWidth() {
			title = at
		}
	}
	if left := m.infoSplit(full); left > 0 {
		return rule("├", "┬", "┤", []int{left, full - 1 - left}, "", title)
	}
	if len(vulns) > 0 && !m.vulnZoom { // too narrow to split
		title += dimStyle.Render(" alt+w ")
	}
	return rule("├", "", "┤", []int{full}, title)
}

// vulnTitle is the verdict: "▲ 2 vulnerabilities · updating fixes all",
// "✓ no known vulnerabilities", or why there is none.
func (m model) vulnTitle(it item, vulns []security.Vuln) string {
	switch {
	case it.src == srcFlatpak:
		return dimStyle.Render(" vulnerabilities not checked: flatpak publishes no data ")
	case m.inst.scanErr[it.src] != nil:
		return errStyle.Render(" vulnerability check failed: " + firstErrLine(m.inst.scanErr[it.src]) + " ")
	case !m.inst.scanned[it.src]:
		return dimStyle.Render(" checking vulnerabilities… ")
	case len(vulns) == 0 && it.src == srcDnf:
		return installedStyle.Render(" ✓ no security update waiting ")
	case len(vulns) == 0:
		return installedStyle.Render(" ✓ no known vulnerabilities ")
	}
	if n := len(security.Malicious(vulns)); n > 0 {
		return critStyle.Reverse(true).Render(" ▲ SUPPLY CHAIN ATTACK: remove it (alt+x) ")
	}
	fix := 0
	for _, v := range vulns {
		if v.Fixable {
			fix++
		}
	}
	s := fmt.Sprintf(" ▲ %d vulnerabilit%s", len(vulns), map[bool]string{true: "y", false: "ies"}[len(vulns) == 1])
	if len(vulns) == 1 {
		s += " · " + vulns[0].Severity.String()
	} else {
		s += " · worst " + security.Worst(vulns).String()
	}
	switch {
	case fix == len(vulns) && it.status != dnf.Upgradable:
		s += " · reinstalling fixes all"
	case fix == len(vulns):
		s += " · updating fixes all"
	case fix > 0:
		s += fmt.Sprintf(" · updating fixes %d", fix)
	default:
		s += " · no fix yet"
	}
	return severityStyle(security.Worst(vulns)).Render(s + " ")
}

// infoPaneView is the info pane's h lines, each full wide: the
// description, the description and the vulnerabilities side by side, or
// (alt+w) the vulnerabilities alone.
func (m model) infoPaneView(full, h int) []string {
	if m.showVulnsOnly() {
		return m.vulnView(full, h)
	}
	left := m.infoSplit(full)
	if left == 0 {
		return m.infoView(full, h)
	}
	l := m.infoView(left, h)
	r := m.vulnView(full-1-left, h)
	out := make([]string, h)
	for i := range out {
		out[i] = l[i] + vLine + r[i]
	}
	return out
}

// linkIDs draws s in st, with every CVE and GHSA id in it a link (see IDURL).
func linkIDs(st lipgloss.Style, s string, v security.Vuln) string {
	var b strings.Builder
	at := 0
	text := func(t string) {
		if t != "" {
			b.WriteString(st.Render(t))
		}
	}
	for _, r := range security.FindIDs(s) {
		text(s[at:r[0]])
		id := s[r[0]:r[1]]
		b.WriteString(linkStyle.Hyperlink(v.IDURL(id)).Render(id))
		at = r[1]
	}
	text(s[at:])
	return b.String()
}

// vulnLines is the vulnerabilities of the highlighted package, wrapped to w.
func (m model) vulnLines(w int) []string {
	_, vulns, _ := m.currentVulns()
	textW := max(w-len(textIndent)-3, 10)
	var lines []string
	var cur security.Vuln
	add := func(st lipgloss.Style, indent, s string) {
		for _, l := range strings.Split(ansi.Wrap(s, textW, " /-"), "\n") {
			lines = append(lines, textIndent+indent+linkIDs(st, l, cur))
		}
	}
	plain := lipgloss.NewStyle()
	for i, v := range vulns {
		cur = v
		if i > 0 {
			lines = append(lines, "")
		}
		sev := severityStyle(v.Severity)
		what := v.Severity.String()
		if v.Malicious {
			what = "supply chain attack"
		}
		lines = append(lines, textIndent+sev.Render("● "+what)+"  "+linkStyle.Hyperlink(v.IDURL(v.ID)).Render(v.ID))
		// wrapped by hand: Wordwrap would split an id at its dashes
		line := ""
		for _, c := range v.OtherIDs() {
			if line != "" && len(line)+1+len(c) > textW {
				lines = append(lines, textIndent+"  "+linkIDs(dimStyle, line, v))
				line = ""
			}
			line = strings.TrimSpace(line + " " + c)
		}
		if line != "" {
			lines = append(lines, textIndent+"  "+linkIDs(dimStyle, line, v))
		}
		if v.Summary != "" {
			add(plain, "  ", v.Summary)
		}
		if v.Via != "" {
			add(dimStyle, "  ", "in "+v.Via)
		}
		for _, d := range v.Details {
			if d != v.Summary {
				add(dimStyle, "  ", d)
			}
		}
		switch {
		case v.Malicious:
			add(errStyle, "  ", "✗ remove it (alt+x). If it ever ran, treat this computer as compromised: "+
				"change the passwords, tokens and keys it could read, from another one")
		case v.Fixed == "":
			add(errStyle, "  ", "✗ no fix released yet")
		case v.Fixable:
			add(updateStyle, "  ", "↑ fixed in "+v.Fixed+", which updating gets")
		case v.Via != "":
			add(errStyle, "  ", "✗ fixed in "+v.Fixed+" of that dependency, no newer release of this program yet")
		default:
			add(errStyle, "  ", "✗ fixed in "+v.Fixed+", not available here yet")
		}
		for _, l := range strings.Split(ansi.Hardwrap(v.URL, textW, false), "\n") { // each piece leads to all of it
			lines = append(lines, textIndent+"  "+linkStyle.Hyperlink(v.URL).Render(l))
		}
	}
	return lines
}

func (m model) maxVulnOffset(w, h int) int {
	return max(len(m.vulnLines(w))-h, 0)
}

// vulnView is the vulnerabilities side: h lines, each w wide.
func (m model) vulnView(w, h int) []string {
	lines := m.vulnSel.highlight(m.vulnLines(w))
	off := min(m.vulnOffset, max(len(lines)-h, 0))
	return withBar(fitLines(strings.Join(lines[off:], "\n"), w, h), w, off, len(lines))
}

// vulnPaneWidth is how wide the vulnerabilities side is on screen now,
// 0 when it isn't.
func (m model) vulnPaneWidth() int {
	full := m.width - 2
	if m.showVulnsOnly() {
		return full
	}
	if left := m.infoSplit(full); left > 0 {
		return full - 1 - left
	}
	return 0
}
