// Package security finds the known vulnerabilities of installed packages
// and whether an update fixes them.
//
// Two sources of truth, one per kind of package:
//
//   - dnf: Fedora's own security advisories (dnf advisory), local repo
//     metadata. An advisory only exists once a fixed build is out, so
//     every dnf finding is fixed by updating. Its CVEs come from the bug
//     reports the advisory references.
//   - PyPI (uv, pipx), npm, crates.io (cargo) and Go: OSV.dev, the open
//     vulnerability database run by Google, which gathers GitHub's
//     advisories, PyPA's, RustSec's, the Go vulnerability database and
//     more. One request asks about every package at once. What a
//     package brings along is checked too (the modules and Go version
//     compiled into Go programs, the dependencies of Python, npm and
//     Rust ones): that is where most vulnerabilities are.
//
// OSV.dev also lists supply chain attacks: releases that were hijacked
// or uploaded to do harm (the OpenSSF's malicious-packages, MAL-…, and
// GitHub's malware advisories). Those are marked Malicious. Only attacks
// somebody has already found and reported are known.
//
// Flatpak publishes no vulnerability data, so flatpaks are not checked.
package security

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Severity of a vulnerability, as its advisory rates it.
type Severity int

const (
	Unknown Severity = iota
	Low
	Moderate
	High
	Critical
)

func (s Severity) String() string {
	switch s {
	case Low:
		return "low"
	case Moderate:
		return "moderate"
	case High:
		return "high"
	case Critical:
		return "critical"
	}
	return "unrated"
}

// parseSeverity reads the words advisories use: GitHub's LOW / MODERATE
// / HIGH / CRITICAL, Fedora's Low / Moderate / Important / Critical.
func parseSeverity(s string) Severity {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "low":
		return Low
	case "moderate", "medium":
		return Moderate
	case "high", "important":
		return High
	case "critical":
		return Critical
	}
	return Unknown
}

// Vuln is one known vulnerability of an installed package.
type Vuln struct {
	ID       string   // the advisory: FEDORA-2026-…, GHSA-…, GO-…, RUSTSEC-…, PYSEC-…
	CVEs     []string // the CVE ids it covers, if it has any
	Summary  string
	Details  []string // more lines worth showing (for dnf, the CVE titles)
	Severity Severity
	URL      string

	// Malicious: not a mistake in the code but code put there to do harm,
	// a supply chain attack. Always Critical, never Fixable: updating
	// doesn't undo what it already did.
	Malicious bool
	Aliases   []string // other ids of the same thing

	Via     string // the dependency or toolchain it comes through, "" for the package itself
	Fixed   string // the version that fixes it, "" when no fix is released
	Fixable bool   // updating (or for Go, reinstalling) the package now gets rid of it
}

// Worst is the highest severity among vulns.
func Worst(vulns []Vuln) Severity {
	w := Unknown
	for _, v := range vulns {
		w = max(w, v.Severity)
	}
	return w
}

// Malicious returns the supply chain attacks among vulns.
func Malicious(vulns []Vuln) []Vuln {
	var out []Vuln
	for _, v := range vulns {
		if v.Malicious {
			out = append(out, v)
		}
	}
	return out
}

// AllFixable reports whether an update gets rid of every one of vulns.
func AllFixable(vulns []Vuln) bool {
	for _, v := range vulns {
		if !v.Fixable {
			return false
		}
	}
	return len(vulns) > 0
}

// AnyFixable reports whether an update gets rid of at least one of vulns.
func AnyFixable(vulns []Vuln) bool {
	for _, v := range vulns {
		if v.Fixable {
			return true
		}
	}
	return false
}

var cveRe = regexp.MustCompile(`CVE-\d{4}-\d{4,}`)

var ghsaRe = regexp.MustCompile(`GHSA(-[0-9a-z]{4}){3}`)

var idRe = regexp.MustCompile(cveRe.String() + "|" + ghsaRe.String())

// FindIDs is where the CVE and GHSA ids in s are, as byte ranges.
func FindIDs(s string) [][]int { return idRe.FindAllStringIndex(s, -1) }

// OtherIDs is the CVE and GHSA ids v goes by besides its own ID, CVEs
// first.
func (v Vuln) OtherIDs() []string {
	var out []string
	for _, id := range append(slices.Clone(v.CVEs), v.Aliases...) {
		if id != v.ID && idRe.MatchString(id) && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// IDURL is the page explaining v under one of its ids:
//
//   - GHSA: GitHub's advisory
//   - CVE: Red Hat's page for a Fedora advisory, which also says how it
//     affects this family of systems; for everything else v's page on
//     OSV.dev (known to exist, while some CVE numbers have none there)
//   - anything else is v's own: Bodhi or OSV.dev
func (v Vuln) IDURL(id string) string {
	switch {
	case strings.HasPrefix(id, "GHSA-"):
		return "https://github.com/advisories/" + id
	case strings.HasPrefix(id, "CVE-") && strings.HasPrefix(v.ID, "FEDORA-"):
		return "https://access.redhat.com/security/cve/" + id
	}
	return v.URL
}

// absorb adds the ids of another record of the same flaw.
func (v *Vuln) absorb(o Vuln) {
	for _, c := range o.CVEs {
		if !slices.Contains(v.CVEs, c) {
			v.CVEs = append(v.CVEs, c)
		}
	}
	for _, a := range append([]string{o.ID}, o.Aliases...) {
		if a != v.ID && !slices.Contains(v.Aliases, a) {
			v.Aliases = append(slices.Clone(v.Aliases), a) // shared with the cached record
		}
	}
}

// newer reports whether version a is newer than b, number by number
// (1.10.0 > 1.9.3, v1.2 = 1.2, go1.24.1 > go1.24); a pre-release
// (1.0.0-rc1, 1.0rc1) counts as older than the release itself. Good
// enough for the version schemes of PyPI, npm, crates.io and Go.
func newer(a, b string) bool {
	return compare(a, b) > 0
}

var numRe = regexp.MustCompile(`^\d+`)

func compare(a, b string) int {
	// rank: -1 pre-release, 0 release, 1 post-release (PyPI's 1.0.post1)
	split := func(v string) ([]int, int) {
		v = strings.TrimPrefix(strings.TrimPrefix(v, "go"), "v")
		v = strings.SplitN(v, "+", 2)[0]
		v, pre, _ := strings.Cut(v, "-")
		var n []int
		rank := 0
		if pre != "" {
			rank = -1
		}
		for _, p := range strings.Split(v, ".") {
			d := numRe.FindString(p)
			if d == "" && strings.HasPrefix(p, "post") { // 1.0.post1
				rank = 1
				break
			}
			x, _ := strconv.Atoi(d)
			n = append(n, x)
			if d != p { // 1.0rc1, 1.0b2: a pre-release; 1.0post1 a post-release
				rank = -1
				if strings.HasPrefix(p[len(d):], "post") {
					rank = 1
				}
				break
			}
		}
		return n, rank
	}
	an, ar := split(a)
	bn, br := split(b)
	for i := range max(len(an), len(bn)) {
		var x, y int
		if i < len(an) {
			x = an[i]
		}
		if i < len(bn) {
			y = bn[i]
		}
		if x != y {
			if x > y {
				return 1
			}
			return -1
		}
	}
	switch {
	case ar < br:
		return -1
	case ar > br:
		return 1
	}
	return 0
}
