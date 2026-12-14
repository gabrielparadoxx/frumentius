package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"frumentius/internal/packages/cargo"
	"frumentius/internal/packages/gotool"
	"frumentius/internal/packages/npm"
	"frumentius/internal/packages/pipx"
	"frumentius/internal/packages/uv"
	"frumentius/internal/security"
)

// Vulnerabilities on the installed screen: once a package manager's list
// is in, its packages are checked (see package security) and every
// package with a known vulnerability gets a ▲ with how many, coloured by
// the worst. alt+v shows only those; alt+a then marks every one an update
// fixes. The info pane lists each vulnerability: advisory, CVEs,
// severity, what fixes it and a link. Supply chain attacks are found the
// same way, and checked for when frumentius starts too (see safety.go).

type vulnMap = map[string][]security.Vuln // by item name

type vulnMsg struct {
	id    int
	src   source
	vulns vulnMap
	err   error
}

// scanVulns checks one source's installed packages. Flatpak publishes no
// vulnerability data, so it isn't checked.
func scanVulns(id int, src source, items []item) tea.Cmd {
	if src == srcFlatpak {
		return nil
	}
	if len(items) == 0 { // nothing installed (or no such package manager here)
		return func() tea.Msg { return vulnMsg{id: id, src: src, vulns: vulnMap{}} }
	}
	if src == srcDnf {
		return func() tea.Msg {
			v, err := security.ScanDnf()
			return vulnMsg{id: id, src: src, vulns: v, err: err}
		}
	}
	return func() tea.Msg {
		targets := installedTargets(src, items)
		if len(targets) == 0 {
			return vulnMsg{id: id, src: src, vulns: vulnMap{}}
		}
		v, err := security.ScanOSV(targets)
		return vulnMsg{id: id, src: src, vulns: v, err: err}
	}
}

// installedTargets is what to ask OSV.dev about: each package and what
// is installed along with it. It reads folders and (for crates) asks
// crates.io, so it belongs in a command.
func installedTargets(src source, items []item) []security.Target {
	var targets []security.Target
	for _, it := range items {
		t := security.Target{Key: it.name, Version: it.version, Latest: it.version}
		if it.newVersion != "" {
			t.Latest = it.newVersion
		}
		switch src {
		case srcCargo:
			t.Ecosystem, t.Name = security.CratesIO, it.crate.Name
			// cargo keeps no record of what it built with, but it builds
			// with --locked here: the published lock file says
			if mods, err := cargo.LockedDeps(it.crate.Name, it.version); err == nil {
				t.Deps = depsOf(mods, crateDep)
			}
		case srcNpm:
			t.Ecosystem, t.Name = security.NPM, it.npm.Name
			t.Deps = depsOf(npm.Deps(it.npm.Name), npmDep)
		case srcUv:
			t.Ecosystem, t.Name = security.PyPI, it.uv.Name
			t.Deps = depsOf(uv.Deps(it.uv), pyDep)
		case srcPipx:
			t.Ecosystem, t.Name = security.PyPI, it.uv.Name
			t.Deps = depsOf(pipx.Deps(it.uv), pyDep)
		case srcGo:
			if it.gop.Module == "" {
				continue
			}
			t.Ecosystem, t.Name = security.Go, it.gop.Module
			t.GoVersion, t.Toolchain = it.gop.GoVersion, gotool.Toolchain()
			for _, d := range it.gop.Deps {
				t.Deps = append(t.Deps, security.Dep{Name: d.Path, Version: d.Version})
			}
		}
		targets = append(targets, t)
	}
	return targets
}

// vulnsOf is what is known to affect it; nil when nothing is (or it
// wasn't checked).
func (s *installedState) vulnsOf(it item) []security.Vuln {
	return s.vulns[it.src][it.name]
}

// vulnDone takes one source's check and, once every source is done,
// says what was found.
func (m model) vulnDone(msg vulnMsg) (tea.Model, tea.Cmd) {
	if msg.id != m.inst.id {
		return m, nil
	}
	m.inst.scanning[msg.src] = false
	m.inst.scanErr[msg.src] = msg.err
	if msg.err == nil {
		m.inst.vulns[msg.src] = msg.vulns
		m.inst.scanned[msg.src] = true
	}
	if !m.inst.on {
		return m, nil
	}
	m.rebuildInstalled()

	for s := range numSources {
		if m.inst.loading[s] || m.inst.scanning[s] {
			return m, nil // more to come
		}
	}
	if !m.inst.announced {
		m.inst.announced = true
		m.flash = m.vulnSummary()
	}
	return m, nil
}

// vulnSummary is the one-line verdict once everything is checked.
func (m model) vulnSummary() string {
	pkgs, fixable := 0, 0
	for s := range numSources {
		for _, it := range m.inst.per[s] {
			v := m.inst.vulnsOf(it)
			if len(v) == 0 {
				continue
			}
			pkgs++
			if security.AnyFixable(v) {
				fixable++
			}
		}
	}
	failed := 0
	for s := range numSources {
		if m.inst.scanErr[s] != nil {
			failed++
		}
	}
	switch {
	case pkgs > 0:
		s := fmt.Sprintf(" ▲ %d vulnerable package%s", pkgs, plural(pkgs))
		if fixable > 0 {
			s += fmt.Sprintf(" · %d fixed by updating", fixable)
		}
		return removeStyle.Render(s + " · alt+v ")
	case failed > 0:
		return errStyle.Render(" ✗ vulnerability check failed for some sources ")
	}
	return installedStyle.Render(" ✓ no known vulnerabilities ")
}

var (
	critStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("#E01B24")).Bold(true)
	highStyle = critStyle // red too: both are worth acting on now, the word beside it tells them apart
	modStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("#E5A50A")).Bold(true)
	lowStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("#77767B")).Bold(true)
)

func severityStyle(s security.Severity) lipgloss.Style {
	switch s {
	case security.Critical:
		return critStyle
	case security.High:
		return highStyle
	case security.Moderate:
		return modStyle
	}
	return lowStyle
}

// vulnTag is the "▲ 3" after a vulnerable package's version, in the
// colour of the worst one; "no fix" when no update gets rid of any.
func vulnTag(v []security.Vuln) string {
	if len(v) == 0 {
		return ""
	}
	worst := security.Worst(v)
	if len(security.Malicious(v)) > 0 {
		return critStyle.Render(fmt.Sprintf("▲ %d attack", len(v)))
	}
	tag := severityStyle(worst).Render(fmt.Sprintf("▲ %d %s", len(v), worst))
	if !security.AnyFixable(v) {
		tag += dimStyle.Render(" no fix")
	}
	return tag
}

func firstErrLine(err error) string {
	s, _, _ := strings.Cut(err.Error(), "\n")
	return s
}
