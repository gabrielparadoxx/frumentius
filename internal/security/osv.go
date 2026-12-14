package security

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// OSV ecosystems, as OSV.dev names them.
const (
	PyPI     = "PyPI"
	NPM      = "npm"
	CratesIO = "crates.io"
	Go       = "Go"
)

// Target is one installed package to check on OSV.dev.
type Target struct {
	Key       string // the caller's id for it; results are keyed by it
	Ecosystem string
	Name      string
	Version   string // installed
	Latest    string // what an update would install, "" when unknown

	Deps []Dep // what comes with it: libraries, compiled in modules

	// Go programs only
	GoVersion string // the toolchain it was built with, e.g. go1.24.0
	Toolchain string // the toolchain a reinstall would build with
}

// Dep is a package that comes with a Target.
type Dep struct {
	Name, Version string

	// MalwareOnly: it is only known from a lock file, which also lists
	// what is never built here (tests, Windows). Its ordinary
	// vulnerabilities would be mostly noise; an attack is still worth
	// knowing about.
	MalwareOnly bool
}

const osvAPI = "https://api.osv.dev/v1"

const userAgent = "frumentius (terminal package manager)"

var client = &http.Client{Timeout: 30 * time.Second}

// query is one package@version asked about, and where it came from.
type query struct {
	target int    // index into the targets
	via    string // "" for the package itself, else the dependency / "Go 1.24.0"
	stdlib bool   // the Go standard library: a reinstall fixes it
	eco    string
	name   string
	ver    string

	malwareOnly bool // see Dep
}

// ScanOSV checks every target and what comes with it
// against OSV.dev, and returns the vulnerabilities found by Key. Targets
// with none are absent.
func ScanOSV(targets []Target) (map[string][]Vuln, error) {
	var qs []query
	for i, t := range targets {
		if t.Version == "" || t.Version == "(devel)" {
			continue
		}
		qs = append(qs, query{target: i, eco: t.Ecosystem, name: t.Name, ver: t.Version})
		if gv := goVersion(t.GoVersion); gv != "" && t.Ecosystem == Go {
			qs = append(qs, query{target: i, via: "Go " + gv, stdlib: true, eco: Go, name: "stdlib", ver: gv})
		}
		for _, d := range t.Deps {
			if d.Version != "" && d.Version != "(devel)" {
				qs = append(qs, query{target: i, via: d.Name + " " + d.Version, eco: t.Ecosystem, name: d.Name, ver: d.Version, malwareOnly: d.MalwareOnly})
			}
		}
	}

	ids, err := queryBatch(qs)
	if err != nil {
		return nil, err
	}

	// the details of each vulnerability, a few at a time
	var all []string
	for _, l := range ids {
		all = append(all, l...)
	}
	slices.Sort(all)
	all = slices.Compact(all)
	details := make(map[string]*osvVuln, len(all))
	var mu sync.Mutex
	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for _, id := range all {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			if v, err := vulnDetails(id); err == nil {
				mu.Lock()
				details[id] = v
				mu.Unlock()
			}
		}()
	}
	wg.Wait()

	out := map[string][]Vuln{}
	for qi, l := range ids {
		q := qs[qi]
		t := targets[q.target]
		for _, id := range l {
			d := details[id]
			v := Vuln{ID: id, URL: "https://osv.dev/vulnerability/" + id, Via: q.via}
			if d != nil {
				v = d.vuln(q)
			} else if strings.HasPrefix(id, "MAL-") { // the id says enough
				v.Malicious, v.Severity = true, Critical
			}
			if q.malwareOnly && !v.Malicious {
				continue
			}
			switch {
			case v.Malicious:
				v.Fixable = false
			case v.Fixed == "":
				v.Fixable = false
			case q.stdlib: // a reinstall builds with the Go here
				v.Fixable = t.Toolchain != "" && !newer(v.Fixed, goVersion(t.Toolchain))
			case q.via != "": // a newer release may well be built with it
				v.Fixable = t.Latest != "" && newer(t.Latest, t.Version)
			default:
				v.Fixable = t.Latest != "" && !newer(v.Fixed, t.Latest)
			}
			// the same flaw is often in OSV twice (GHSA-… and GO-…,
			// PYSEC-…) under one CVE: keep it once
			if i := slices.IndexFunc(out[t.Key], func(x Vuln) bool { return sameFlaw(x, v) }); i >= 0 {
				old := &out[t.Key][i]
				if v.Malicious && !old.Malicious { // the record that says what it really is
					v, *old = *old, v
				}
				old.absorb(v)
				continue
			}
			out[t.Key] = append(out[t.Key], v)
		}
	}
	for k := range out {
		slices.SortStableFunc(out[k], func(a, b Vuln) int { return int(b.Severity) - int(a.Severity) })
	}
	return out, nil
}

func sameFlaw(a, b Vuln) bool {
	if a.ID == b.ID || slices.Contains(a.Aliases, b.ID) || slices.Contains(b.Aliases, a.ID) {
		return true
	}
	for _, c := range a.CVEs {
		if slices.Contains(b.CVEs, c) {
			return true
		}
	}
	return false
}

// goVersion is "1.24.0" for "go1.24.0" (and "go1.24.0 X:boringcrypto").
func goVersion(s string) string {
	f := strings.Fields(s)
	if len(f) == 0 || !strings.HasPrefix(f[0], "go1") {
		return ""
	}
	return strings.TrimPrefix(f[0], "go")
}

/* ---------- API ---------- */

func post(u string, body, v any) error {
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequest("POST", u, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Content-Type", "application/json")
	return do(req, v)
}

func get(u string, v any) error {
	req, err := http.NewRequest("GET", u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", userAgent)
	return do(req, v)
}

func do(req *http.Request, v any) error {
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("osv.dev: %s", resp.Status)
	}
	return json.NewDecoder(resp.Body).Decode(v)
}

// queryBatch asks OSV.dev which vulnerabilities affect each query, up to
// 1000 queries per request (its limit); the answer is ids only.
func queryBatch(qs []query) ([][]string, error) {
	ids := make([][]string, len(qs))
	type page struct {
		query int
		token string
	}
	var todo []page
	for i := range qs {
		todo = append(todo, page{query: i})
	}
	for len(todo) > 0 {
		batch := todo[:min(1000, len(todo))]
		todo = todo[len(batch):]
		type pkg struct {
			Name      string `json:"name"`
			Ecosystem string `json:"ecosystem"`
		}
		type q struct {
			Package pkg    `json:"package"`
			Version string `json:"version"`
			Token   string `json:"page_token,omitempty"`
		}
		var body struct {
			Queries []q `json:"queries"`
		}
		for _, p := range batch {
			x := qs[p.query]
			body.Queries = append(body.Queries, q{Package: pkg{x.name, x.eco}, Version: x.ver, Token: p.token})
		}
		var resp struct {
			Results []struct {
				Vulns []struct {
					ID string `json:"id"`
				} `json:"vulns"`
				Next string `json:"next_page_token"`
			} `json:"results"`
		}
		if err := post(osvAPI+"/querybatch", body, &resp); err != nil {
			return nil, err
		}
		for i, r := range resp.Results {
			if i >= len(batch) {
				break
			}
			n := batch[i].query
			for _, v := range r.Vulns {
				ids[n] = append(ids[n], v.ID)
			}
			if r.Next != "" { // a long answer comes in pages
				todo = append(todo, page{n, r.Next})
			}
		}
	}
	return ids, nil
}

type osvVuln struct {
	ID       string   `json:"id"`
	Summary  string   `json:"summary"`
	Details  string   `json:"details"`
	Aliases  []string `json:"aliases"`
	Severity []struct {
		Type  string `json:"type"`
		Score string `json:"score"`
	} `json:"severity"`
	DatabaseSpecific struct {
		Severity string   `json:"severity"`
		CWEs     []string `json:"cwe_ids"`
	} `json:"database_specific"`
	Affected []struct {
		Package struct {
			Name      string `json:"name"`
			Ecosystem string `json:"ecosystem"`
		} `json:"package"`
		Ranges []struct {
			Type   string `json:"type"`
			Events []struct {
				Introduced   string `json:"introduced"`
				Fixed        string `json:"fixed"`
				LastAffected string `json:"last_affected"`
			} `json:"events"`
		} `json:"ranges"`
		EcosystemSpecific struct {
			Severity string `json:"severity"`
		} `json:"ecosystem_specific"`
		DatabaseSpecific struct {
			Severity string `json:"severity"`
		} `json:"database_specific"`
	} `json:"affected"`
}

var (
	detMu    sync.Mutex
	detCache = map[string]*osvVuln{} // for this run: advisories change, rarely within one
)

func vulnDetails(id string) (*osvVuln, error) {
	detMu.Lock()
	v, ok := detCache[id]
	detMu.Unlock()
	if ok {
		return v, nil
	}
	v = &osvVuln{}
	if err := get(osvAPI+"/vulns/"+url.PathEscape(id), v); err != nil {
		return nil, err
	}
	detMu.Lock()
	detCache[id] = v
	detMu.Unlock()
	return v, nil
}

var pypiNorm = regexp.MustCompile(`[-_.]+`)

func samePackage(eco, a, b string) bool {
	if eco == PyPI {
		return pypiNorm.ReplaceAllString(strings.ToLower(a), "-") == pypiNorm.ReplaceAllString(strings.ToLower(b), "-")
	}
	return a == b
}

// vuln turns OSV's record into a Vuln for the package q asked about:
// its CVEs, severity, and the first version after q's that fixes it.
func (o *osvVuln) vuln(q query) Vuln {
	v := Vuln{ID: o.ID, URL: "https://osv.dev/vulnerability/" + o.ID, Via: q.via, Aliases: o.Aliases}
	for _, a := range append([]string{o.ID}, o.Aliases...) {
		if cveRe.MatchString(a) && !slices.Contains(v.CVEs, a) {
			v.CVEs = append(v.CVEs, a)
		}
	}
	v.Summary = strings.TrimSpace(o.Summary)
	if v.Summary == "" {
		v.Summary = firstLine(o.Details)
	}
	v.Severity = parseSeverity(o.DatabaseSpecific.Severity)
	for _, a := range o.Affected {
		if a.Package.Ecosystem != q.eco || !samePackage(q.eco, a.Package.Name, q.name) {
			continue
		}
		if v.Severity == Unknown {
			v.Severity = max(parseSeverity(a.EcosystemSpecific.Severity), parseSeverity(a.DatabaseSpecific.Severity))
		}
		for _, r := range a.Ranges {
			if r.Type == "GIT" {
				continue // commit hashes, not versions
			}
			for _, e := range r.Events {
				if e.Fixed != "" && newer(e.Fixed, q.ver) && (v.Fixed == "" || newer(v.Fixed, e.Fixed)) {
					v.Fixed = e.Fixed
				}
			}
		}
	}
	if v.Severity == Unknown {
		v.Severity = cvssSeverity(o)
	}
	if o.malicious() {
		v.Malicious, v.Severity = true, Critical
	}
	return v
}

// malicious: the record is about a supply chain attack, not a flaw. The
// OpenSSF's records say so in their id; GitHub's carry CWE-506 (embedded
// malicious code), older ones only a title worded like one of these.
func (o *osvVuln) malicious() bool {
	for _, id := range append([]string{o.ID}, o.Aliases...) {
		if strings.HasPrefix(id, "MAL-") {
			return true
		}
	}
	if slices.Contains(o.DatabaseSpecific.CWEs, "CWE-506") {
		return true
	}
	s := strings.ToLower(strings.TrimSpace(o.Summary))
	for _, p := range []string{"malicious code in ", "embedded malicious code in ", "malicious package in ", "malware in "} {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

// cvssSeverity rates a vulnerability from its CVSS v3 vector when the
// advisory gives no rating in words. Only the impact metrics are read, a
// rough stand-in for the full score: high impact on confidentiality or
// integrity reachable over the network is high, other high impact
// moderate, the rest low.
func cvssSeverity(o *osvVuln) Severity {
	for _, s := range o.Severity {
		if !strings.HasPrefix(s.Type, "CVSS_V3") && !strings.HasPrefix(s.Type, "CVSS_V4") {
			continue
		}
		m := map[string]string{}
		for _, part := range strings.Split(s.Score, "/") {
			if k, val, ok := strings.Cut(part, ":"); ok {
				m[k] = val
			}
		}
		highCI := m["C"] == "H" || m["I"] == "H" || m["VC"] == "H" || m["VI"] == "H"
		highA := m["A"] == "H" || m["VA"] == "H"
		switch {
		case highCI && m["AV"] == "N":
			return High
		case highCI || highA:
			return Moderate
		default:
			return Low
		}
	}
	return Unknown
}
