package tui

import (
	"fmt"
	"slices"
	"strings"
	"sync"

	tea "charm.land/bubbletea/v2"

	"frumentius/internal/packages/cargo"
	"frumentius/internal/packages/gotool"
	"frumentius/internal/packages/npm"
	"frumentius/internal/packages/uv"
	"frumentius/internal/security"
)

// The review screen checks what is about to be installed or updated, and
// what that brings along, before anything is downloaded and run: a
// hijacked npm or PyPI package does its harm the moment it is installed.
// A known supply chain attack blocks y; ordinary vulnerabilities are
// shown and left to the user. dnf packages are signed by Fedora and
// flatpaks have no vulnerability data, so neither is checked here.

// safety is the outcome of that check.
type safety struct {
	checking bool
	names    []string // what was checked, in order: "npm chalk 5.6.1"
	vulns    map[string][]security.Vuln
	deps     int      // how many dependencies were checked
	lockOnly int      // of those, only for attacks (security.Dep.MalwareOnly)
	notes    []string // what couldn't be checked
	err      error
}

type safetyMsg struct {
	id int
	safety
}

// check is one package to look at before installing.
type check struct {
	target security.Target
	deps   func() ([]security.Dep, error)
}

func depsOf[T any](mods []T, f func(T) security.Dep) []security.Dep {
	out := make([]security.Dep, len(mods))
	for i, m := range mods {
		out[i] = f(m)
	}
	return out
}

func pyDep(m uv.Module) security.Dep   { return security.Dep{Name: m.Name, Version: m.Version} }
func npmDep(m npm.Module) security.Dep { return security.Dep{Name: m.Name, Version: m.Version} }
func crateDep(m cargo.Module) security.Dep {
	return security.Dep{Name: m.Name, Version: m.Version, MalwareOnly: true}
}

// checksFor lists what a plan installs or updates.
func checksFor(req plan) []check {
	var out []check
	add := func(src source, eco, name, version string, deps func() ([]security.Dep, error)) {
		out = append(out, check{security.Target{Key: sourceInfos[src].name + " " + name + " " + version,
			Ecosystem: eco, Name: name, Version: version, Latest: version}, deps})
	}
	for _, c := range slices.Concat(req.cargo.Install, req.cargo.Update) {
		add(srcCargo, security.CratesIO, c.Name, c.Version, func() ([]security.Dep, error) {
			m, err := cargo.LockedDeps(c.Name, c.Version)
			return depsOf(m, crateDep), err
		})
	}
	for _, p := range slices.Concat(req.npm.Install, req.npm.Update) {
		add(srcNpm, security.NPM, p.Name, p.Version, func() ([]security.Dep, error) {
			m, err := npm.Plan(p.Name, p.Version)
			return depsOf(m, npmDep), err
		})
	}
	python := func(src source, pkgs []uv.Package) {
		for _, p := range pkgs {
			add(src, security.PyPI, p.Name, p.Version, func() ([]security.Dep, error) {
				m, err := uv.Plan(p.Name, p.Version)
				return depsOf(m, pyDep), err
			})
		}
	}
	python(srcUv, slices.Concat(req.uv.Install, req.uv.Update))
	python(srcPipx, slices.Concat(req.pipx.Install, req.pipx.Update))
	for _, p := range slices.Concat(req.gop.Install, req.gop.Update) {
		if p.Module == "" {
			continue
		}
		add(srcGo, security.Go, p.Module, p.Version, func() ([]security.Dep, error) {
			m, err := gotool.RequiredDeps(p.Module, p.Version)
			return depsOf(m, func(m gotool.Module) security.Dep {
				return security.Dep{Name: m.Path, Version: m.Version, MalwareOnly: true}
			}), err
		})
	}
	return out
}

// checkSafety works out every package's dependencies, a few at a time,
// and asks OSV.dev about all of it.
func checkSafety(id int, checks []check) tea.Cmd {
	if len(checks) == 0 {
		return nil
	}
	return func() tea.Msg {
		var s safety
		errs := make([]error, len(checks))
		targets := make([]security.Target, len(checks))
		sem := make(chan struct{}, 4)
		var wg sync.WaitGroup
		for i, c := range checks {
			targets[i] = c.target
			wg.Add(1)
			go func() {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				targets[i].Deps, errs[i] = c.deps()
			}()
		}
		wg.Wait()
		for i, t := range targets {
			s.names = append(s.names, t.Key)
			s.deps += len(t.Deps)
			for _, d := range t.Deps {
				if d.MalwareOnly {
					s.lockOnly++
				}
			}
			if errs[i] != nil {
				s.notes = append(s.notes, t.Key+": its dependencies were not checked ("+firstErrLine(errs[i])+")")
			}
		}
		s.vulns, s.err = security.ScanOSV(targets)
		return safetyMsg{id, s}
	}
}

// malicious: something in the plan is a known attack.
func (s safety) malicious() bool {
	for _, v := range s.vulns {
		if len(security.Malicious(v)) > 0 {
			return true
		}
	}
	return false
}

// vulnName is a vulnerability in one line: its CVE and GHSA ids (its own
// id when it has neither), each a link, and the dependency it comes through.
func vulnName(v security.Vuln) string {
	ids := v.OtherIDs()
	if len(ids) == 0 || strings.HasPrefix(v.ID, "GHSA-") {
		ids = append(ids, v.ID)
	}
	var parts []string
	for _, id := range ids {
		parts = append(parts, linkStyle.Hyperlink(v.IDURL(id)).Render(id))
	}
	n := strings.Join(parts, " ")
	if v.Via != "" {
		n += dimStyle.Render(" in " + v.Via)
	}
	return n
}

const safetyShown = 5 // vulnerabilities listed per package

// lines is the part of the review screen about the check; none when
// there was nothing to check.
func (s safety) lines() []string {
	switch {
	case s.checking:
		return []string{" " + dimStyle.Render("checking for supply chain attacks and vulnerabilities…")}
	case s.err != nil:
		return []string{" " + errStyle.Render("▲ not checked for attacks and vulnerabilities: "+firstErrLine(s.err))}
	case len(s.names) == 0:
		return nil
	}
	var lines []string
	if s.malicious() {
		lines = append(lines, " "+critStyle.Reverse(true).Render(" ▲ SUPPLY CHAIN ATTACK: not installing ")+
			" "+errStyle.Render("unmark what is listed here to go on"))
	}
	for _, n := range s.names {
		vulns := s.vulns[n]
		if len(vulns) == 0 {
			continue
		}
		bad := security.Malicious(vulns)
		for _, v := range bad {
			where := "it is itself malicious"
			if v.Via != "" {
				where = "brings along " + v.Via + ", which is malicious"
			}
			lines = append(lines, " "+critStyle.Render("✗ "+n)+" "+where+" "+linkStyle.Hyperlink(v.URL).Render(v.ID))
		}
		if len(vulns) == len(bad) {
			continue
		}
		rest := slices.DeleteFunc(slices.Clone(vulns), func(v security.Vuln) bool { return v.Malicious })
		worst := security.Worst(rest)
		lines = append(lines, " "+severityStyle(worst).Render(fmt.Sprintf("▲ %s: %d known vulnerabilit%s, worst %s",
			n, len(rest), map[bool]string{true: "y", false: "ies"}[len(rest) == 1], worst)))
		for i, v := range rest {
			if i == safetyShown {
				lines = append(lines, "   "+dimStyle.Render(fmt.Sprintf("and %d more", len(rest)-i)))
				break
			}
			lines = append(lines, "   "+severityStyle(v.Severity).Render(v.Severity.String())+" "+
				vulnName(v))
		}
	}
	if len(lines) == 0 {
		with := ""
		if s.deps > 0 {
			with = fmt.Sprintf(" · %d dependenc%s checked too", s.deps, map[bool]string{true: "y", false: "ies"}[s.deps == 1])
			if s.lockOnly > 0 {
				with += fmt.Sprintf(", %d of them only for attacks", s.lockOnly)
			}
		}
		lines = append(lines, " "+installedStyle.Render("✓ no known attack or vulnerability")+dimStyle.Render(with))
	}
	for _, n := range s.notes {
		lines = append(lines, " "+dimStyle.Render("▲ "+strings.TrimSpace(n)))
	}
	return lines
}

/* ---------- the check at startup ---------- */

// watched are the sources checked in the background when frumentius
// starts: the ones anybody can publish to. dnf waits for alt+i.
var watched = []source{srcCargo, srcNpm, srcUv, srcPipx, srcGo}

// attackNote is the warning kept on the bottom border, on every screen
// with the list, while something installed is a known supply chain attack.
func (m model) attackNote() string {
	var names []string
	for s := range numSources {
		for _, it := range m.inst.per[s] {
			if len(security.Malicious(m.inst.vulnsOf(it))) > 0 {
				names = append(names, it.label())
			}
		}
	}
	if len(names) == 0 {
		return ""
	}
	s := " ▲ SUPPLY CHAIN ATTACK in " + clip(names[0], 24)
	if len(names) > 1 {
		s += fmt.Sprintf(" +%d", len(names)-1)
	}
	if m.inst.on {
		return critStyle.Reverse(true).Render(s + " · alt+v ")
	}
	return critStyle.Reverse(true).Render(s + " · alt+i ")
}
