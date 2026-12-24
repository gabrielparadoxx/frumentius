package tui

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"frumentius/internal/packages/dnf"
)

// The sources screen (alt+f) lists every package manager frumentius knows,
// whether it is installed on this system (and its version), and lets the
// user pick which ones a search asks. The choice is kept in
// ~/.config/frumentius/sources.json.
//
//	┌─ frumentius ─ sources · 5 of 6 searched ────────────────────┐
//	│                                                              │
//	│ ▌ [x] dnf      ✓ dnf5 5.2.13                                 │
//	│   [x] flatpak  ✓ Flatpak 1.16.1                              │
//	│   [ ] cargo    ✗ not installed: sudo dnf install cargo       │
//	└─ space toggle ─ a all ─ esc done ────────────────────────────┘

// sourceInfo is what the sources screen says about one package manager.
type sourceInfo struct {
	name    string   // as shown, and as saved
	bin     string   // the command it needs
	version []string // command printing its version
	pkg     string   // the Fedora package that provides it
	what    string   // one line on what it installs
}

var sourceInfos = [numSources]sourceInfo{
	srcDnf:     {"dnf", "dnf", []string{"dnf", "--version"}, "dnf5", "Fedora's packages and repos (COPR, RPM Fusion…)"},
	srcFlatpak: {"flatpak", "flatpak", []string{"flatpak", "--version"}, "flatpak", "sandboxed desktop apps from Flathub"},
	srcCargo:   {"cargo", "cargo", []string{"cargo", "--version"}, "cargo", "Rust programs from crates.io, built from source"},
	srcNpm:     {"npm", "npm", []string{"npm", "--version"}, "nodejs-npm", "Node.js command line tools from npmjs.com"},
	srcUv:      {"uv", "uv", []string{"uv", "--version"}, "uv", "Python tools from PyPI, each in its own environment"},
	srcPipx:    {"pipx", "pipx", []string{"pipx", "--version"}, "pipx", "the same Python tools as uv, installed with pipx"},
	srcGo:      {"go", "go", []string{"go", "version"}, "golang", "Go programs from pkg.go.dev, built from source"},
}

// sourceStatus is whether a source's tool is on this system.
type sourceStatus struct {
	checked   bool
	available bool
	version   string // its version number, e.g. 1.18.6
	tooOld    bool   // it is there, but frumentius can't use it: dnf 4
}

// versionRe finds the version number in a tool's --version output, which
// every tool words differently ("dnf5 version 5.4.9.0", "go version
// go1.27.4 linux/amd64", "cargo 1.100.0 (3acc79c0c 2026-11-05)").
var versionRe = regexp.MustCompile(`\d+(\.\d+)+`)

type sourcesCheckedMsg [numSources]sourceStatus

// checkSources looks for every tool and asks each for its version, side by
// side (npm takes a moment to answer).
func checkSources() tea.Cmd {
	return func() tea.Msg {
		var out [numSources]sourceStatus
		done := make(chan struct{}, numSources)
		for s := range numSources {
			go func() {
				defer func() { done <- struct{}{} }()
				info := sourceInfos[s]
				st := sourceStatus{checked: true}
				if _, err := exec.LookPath(info.bin); err == nil {
					st.available = true
					if v, err := exec.Command(info.version[0], info.version[1:]...).Output(); err == nil {
						st.version = versionRe.FindString(string(v))
						if s == srcDnf && !dnf.Supported(string(v)) {
							st.available, st.tooOld = false, true
						}
					}
				}
				out[s] = st
			}()
		}
		for range numSources {
			<-done
		}
		return sourcesCheckedMsg(out)
	}
}

/* ---------- saved choice ---------- */

func sourcesPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "frumentius", "sources.json")
}

// loadSourcesOff reads which sources the user turned off; by default
// every source is searched.
func loadSourcesOff() [numSources]bool {
	var off [numSources]bool
	p := sourcesPath()
	if p == "" {
		return off
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return off
	}
	var saved struct {
		Off []string `json:"off"`
	}
	if json.Unmarshal(b, &saved) != nil {
		return off
	}
	for _, name := range saved.Off {
		for s, info := range sourceInfos {
			if info.name == name {
				off[s] = true
			}
		}
	}
	return off
}

func saveSourcesOff(off [numSources]bool) {
	p := sourcesPath()
	if p == "" {
		return
	}
	saved := struct {
		Off []string `json:"off"`
	}{Off: []string{}}
	for s, o := range off {
		if o {
			saved.Off = append(saved.Off, sourceInfos[s].name)
		}
	}
	b, err := json.MarshalIndent(saved, "", "  ")
	if err != nil || os.MkdirAll(filepath.Dir(p), 0o755) != nil {
		return
	}
	tmp := p + ".tmp"
	if os.WriteFile(tmp, append(b, '\n'), 0o644) == nil {
		_ = os.Rename(tmp, p)
	}
}

// sourcesOn counts the sources a search asks.
func (m model) sourcesOn() int {
	n := 0
	for _, o := range m.srcOff {
		if !o {
			n++
		}
	}
	return n
}

/* ---------- screen ---------- */

// openSources shows the sources screen and checks the tools again (one
// may have been installed since).
func (m *model) openSources() tea.Cmd {
	m.filtering = true
	m.srcCursor = min(m.srcCursor, int(numSources)-1)
	m.srcOffBefore = m.srcOff
	m.flash = ""
	return checkSources()
}

// closeSources leaves the sources screen; when the choice changed it is
// saved and the current search is asked again.
func (m model) closeSources() (tea.Model, tea.Cmd) {
	m.filtering = false
	if m.srcOff == m.srcOffBefore {
		return m, nil
	}
	saveSourcesOff(m.srcOff)
	if m.lastQuery == "" {
		return m, nil
	}
	m.searchID++
	return m, m.startSearch(m.searchID, m.lastQuery)
}

// updateSources handles keys on the sources screen.
func (m model) updateSources(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "ctrl+c", "alt+q":
		return m, tea.Quit
	case "esc", "enter", "alt+f", "alt+h", "q":
		return m.closeSources()
	case "up", "alt+k", "k", "shift+tab":
		m.srcCursor = max(m.srcCursor-1, 0)
	case "down", "alt+j", "j":
		m.srcCursor = min(m.srcCursor+1, int(numSources)-1)
	case "space", " ", "tab", "x":
		m.srcOff[m.srcCursor] = !m.srcOff[m.srcCursor]
	case "a": // everything on, or (when it already is) only what is installed
		all := m.sourcesOn() == int(numSources)
		for s := range m.srcOff {
			m.srcOff[s] = all && m.srcStatus[s].checked && !m.srcStatus[s].available
		}
	case "o": // only the highlighted one
		for s := range m.srcOff {
			m.srcOff[s] = s != m.srcCursor
		}
	}
	return m, nil
}

var (
	availStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("#26A269"))
	missingStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("#E01B24"))
)

// sourcesHeader is how many lines come before the first source.
const sourcesHeader = 3

// sourcesLines is the body of the sources screen, w cells wide.
func (m model) sourcesLines(w int) []string {
	lines := []string{"", " " + dimStyle.Render("Which package managers a search asks. Turned off ones are skipped entirely."), ""}
	nameW := 0
	for _, info := range sourceInfos {
		nameW = max(nameW, len(info.name))
	}
	for s := range numSources {
		info, st := sourceInfos[s], m.srcStatus[s]
		pointer := "  "
		if s == source(m.srcCursor) {
			pointer = cursorStyle.Render("▌ ")
		}
		box := cursorStyle.Render("[x]")
		if m.srcOff[s] {
			box = dimStyle.Render("[ ]")
		}
		name := fmt.Sprintf("%-*s", nameW, info.name)
		if m.srcOff[s] {
			name = dimStyle.Render(name)
		} else {
			name = sourceTag(s) + strings.Repeat(" ", nameW-len(info.name))
		}

		var state string
		switch {
		case !st.checked:
			state = dimStyle.Render("checking…")
		case st.tooOld:
			state = missingStyle.Render("✗ too old") + dimStyle.Render(fmt.Sprintf(": this is %s %s, frumentius needs %s", info.name, st.version, info.pkg))
		case st.available:
			v := st.version
			state = availStyle.Render("✓ installed") + " " + dimStyle.Render(v)
		default:
			state = missingStyle.Render("✗ not installed") + dimStyle.Render(": ") +
				keyStyle.Render("sudo dnf install "+info.pkg)
		}
		lines = append(lines, " "+pointer+box+" "+name+"  "+state)
		// under the state: " " + pointer (2) + box (3) + " " + name + "  "
		lines = append(lines, strings.Repeat(" ", 7+nameW+2)+dimStyle.Render(info.what))
	}
	if m.sourcesOn() == 0 {
		lines = append(lines, "", " "+missingStyle.Render("every source is off: searches will find nothing"))
	}
	for i, l := range lines {
		lines[i] = ansi.Truncate(l, w, "…")
	}
	return lines
}

func (m model) sourcesView() string {
	full := m.width - 2
	h := max(m.height-2, 1)
	title := countStyle.Render(fmt.Sprintf(" sources · %d of %d searched ", m.sourcesOn(), numSources))
	lines := []string{rule("┌", "", "┐", []int{full}, brand+hLine+title)}
	for _, l := range fitLines(strings.Join(m.sourcesLines(full), "\n"), full, h) {
		lines = append(lines, row(l))
	}
	help := ""
	for _, k := range [][2]string{{"space", "toggle"}, {"o", "only this"}, {"a", "all / installed"}, {"esc", "done"}, {"f1", "help"}} {
		item := " " + keyStyle.Render(k[0]) + " " + hintStyle.Render(k[1]) + " "
		if help != "" {
			item = hLine + item
		}
		if lipgloss.Width(help+item) > full-2 {
			break
		}
		help += item
	}
	lines = append(lines, rule("└", "", "┘", []int{full}, help))
	return strings.Join(lines, "\n")
}
