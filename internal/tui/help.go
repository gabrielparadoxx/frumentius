package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// The help screen (f1, or alt+/) lists every key, grouped by where it
// works. It opens over whatever screen is up and goes back to it.

type helpBind struct{ keys, what string }

type helpSection struct {
	title string
	binds []helpBind
}

var helpSections = []helpSection{
	{"Everywhere", []helpBind{
		{"f1  alt+/", "this help"},
		{"ctrl+c  alt+q", "quit"},
	}},
	{"Search", []helpBind{
		{"type", "search every package manager at once"},
		{"↑ ↓  alt+k alt+j", "move in the results"},
		{"alt+g  alt+G", "first / last result"},
		{"tab", "mark to install (or update, if installed); again to unmark"},
		{"shift+tab", "mark and move down"},
		{"alt+x", "mark an installed package to remove; again to unmark"},
		{"enter", "review the marked packages (or the highlighted one)"},
		{"alt+s", "search descriptions too, not only names"},
		{"alt+l", "go to the selected pane"},
		{"alt+i", "installed packages and updates"},
		{"f5", "update the whole system, like sudo dnf upgrade; shown for review first"},
		{"alt+f", "choose which package managers a search asks"},
		{"alt+p", "hide / show info: the results get the room"},
		{"pgup  pgdn", "scroll info"},
		{"alt+z", "expand info to the whole screen / shrink it back"},
		{"esc", "quit"},
	}},
	{"Installed  (alt+i)", []helpBind{
		{"type", "filter the list"},
		{"alt+← alt+→", "switch tab: all, or one package manager"},
		{"alt+u", "updates only"},
		{"alt+v", "vulnerable packages only (▲), the worst at the bottom"},
		{"alt+w", "the highlighted package's vulnerabilities, full screen; again to go back"},
		{"pgup  pgdn", "scroll its vulnerabilities; ↑ ↓ too when they are full screen"},
		{"alt+pgup alt+pgdn", "scroll the info beside them (without any, pgup pgdn do)"},
		{"alt+c", "copy all its vulnerabilities"},
		{"f5", "update the whole system (dnf)"},
		{"alt+a", "mark every update in view; with alt+v every package an update fixes"},
		{"tab  alt+x", "mark to update / to remove"},
		{"enter", "review the marked packages"},
		{"alt+r", "ask the package managers again"},
		{"alt+s", "filter descriptions too"},
		{"esc  alt+i", "back to search"},
	}},
	{"Selected pane  (alt+l)", []helpBind{
		{"↑ ↓  alt+k alt+j", "move"},
		{"alt+g  alt+G", "first / last"},
		{"tab", "unmark"},
		{"shift+tab", "unmark and move up"},
		{"alt+x", "switch between install and remove"},
		{"enter", "review"},
		{"esc  alt+h", "back to the results"},
	}},
	{"Review  (enter)", []helpBind{
		{"y", "apply: install, update and remove as shown; refused when a known supply chain attack is in it"},
		{"↑ ↓  alt+k alt+j", "scroll"},
		{"alt+c", "copy all of it: packages, versions, sizes"},
		{"drag", "select text, copied on release"},
		{"esc  n  alt+h", "back, nothing changes"},
	}},
	{"Applying", []helpBind{
		{"type  enter", "answer when a password is asked for; it goes straight to sudo"},
		{"alt+o", "the output: bigger, hidden, small again; or click its border"},
		{"↑ ↓  pgup pgdn", "scroll the output, or use the wheel"},
		{"home  end", "its beginning / its end, following what is printed"},
		{"drag in output", "select text, copied on release"},
		{"alt+c", "copy the whole output"},
		{"ctrl+c", "cancel; refused while packages are being installed"},
	}},
	{"Sources  (alt+f)", []helpBind{
		{"↑ ↓  j k", "move"},
		{"space  x  tab", "turn on / off"},
		{"a", "all on, or (when they are) only the installed ones"},
		{"o", "only the highlighted one"},
		{"esc  enter  q", "back, saving the choice"},
	}},
	{"Mouse", []helpBind{
		{"click", "go to a package; in the selected pane too"},
		{"right click", "mark / unmark a package, like tab"},
		{"double click", "review, like enter"},
		{"click a tab", "on the installed screen: show that package manager"},
		{"click a key", "on the bottom border: the same as pressing it"},
		{"click a source", "on the sources screen: go to it; its box or right click turns it on / off"},
		{"wheel", "scroll whatever is under the mouse (each side of a split info pane on its own)"},
		{"drag a scrollbar", "info and vulnerabilities have one when there is more than fits; click it to jump"},
		{"drag in info", "select text (vulnerabilities too), copied on release"},
		{"click a link", "open it in the browser; CVE ids open Red Hat (dnf) or OSV.dev (the rest), GHSA ids GitHub"},
	}},
}

func isHelpKey(key string) bool { return key == "f1" || key == "alt+/" || key == "alt+?" }

// helpLines is the body of the help screen.
func helpLines() []string {
	keyW := 0
	for _, s := range helpSections {
		for _, b := range s.binds {
			keyW = max(keyW, lipgloss.Width(b.keys))
		}
	}
	var lines []string
	for i, s := range helpSections {
		if i > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, " "+countStyle.Render(s.title))
		for _, b := range s.binds {
			pad := strings.Repeat(" ", keyW-lipgloss.Width(b.keys))
			lines = append(lines, "   "+keyStyle.Render(b.keys)+pad+"   "+b.what)
		}
	}
	return lines
}

func (m model) helpBodyH() int { return max(m.height-2, 1) }

func (m model) maxHelpOffset() int { return max(len(helpLines())-m.helpBodyH(), 0) }

// updateHelp handles keys while the help is up; anything else is ignored.
func (m model) updateHelp(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "ctrl+c", "alt+q":
		return m, tea.Quit
	case "esc", "q", "enter", "f1", "alt+/", "alt+?":
		m.helping = false
	case "up", "k", "alt+k":
		m.helpOffset = max(m.helpOffset-1, 0)
	case "down", "j", "alt+j":
		m.helpOffset = min(m.helpOffset+1, m.maxHelpOffset())
	case "pgup":
		m.helpOffset = max(m.helpOffset-m.helpBodyH(), 0)
	case "pgdown", "space", " ":
		m.helpOffset = min(m.helpOffset+m.helpBodyH(), m.maxHelpOffset())
	case "home", "g", "alt+g":
		m.helpOffset = 0
	case "end", "G", "shift+g", "alt+G", "alt+shift+g", "shift+alt+g":
		m.helpOffset = m.maxHelpOffset()
	}
	return m, nil
}

func (m model) helpView() string {
	full := m.width - 2
	body := helpLines()
	off := min(m.helpOffset, m.maxHelpOffset())
	body = body[off:]

	lines := []string{rule("┌", "", "┐", []int{full}, brand+hLine+countStyle.Render(" keys "))}
	for _, l := range fitLines(strings.Join(body, "\n"), full, m.helpBodyH()) {
		lines = append(lines, row(l))
	}
	foot := " " + keyStyle.Render("esc") + " " + hintStyle.Render("back") + " "
	if m.maxHelpOffset() > 0 {
		foot += hLine + " " + keyStyle.Render("↑↓") + " " + hintStyle.Render("scroll") + " "
	}
	lines = append(lines, rule("└", "", "┘", []int{full}, foot))
	return strings.Join(lines, "\n")
}
