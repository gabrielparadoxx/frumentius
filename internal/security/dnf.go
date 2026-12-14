package security

import (
	"encoding/json"
	"os/exec"
	"slices"
	"strings"
)

// dnfJSON runs dnf with --json and decodes what it prints. dnf may print
// a question first (importing a repo's key) on the same output, so
// decoding starts at the first [.
func dnfJSON(v any, args ...string) error {
	cmd := exec.Command("dnf", append([]string{"-q"}, args...)...)
	out, err := cmd.Output()
	if err != nil {
		return err
	}
	if i := strings.IndexByte(string(out), '['); i > 0 {
		out = out[i:]
	}
	return json.Unmarshal(out, v)
}

type advisoryRow struct {
	Name     string `json:"name"`
	Severity string `json:"severity"`
	Nevra    string `json:"nevra"`
}

type advisoryInfo struct {
	Name        string `json:"Name"`
	Title       string `json:"Title"`
	Severity    string `json:"Severity"`
	Description string `json:"Description"`
	References  []struct {
		Title string `json:"Title"`
		ID    string `json:"Id"`
		Type  string `json:"Type"`
		URL   string `json:"Url"`
	} `json:"references"`
}

// splitNevra turns "cups-1:2.4.20-1.fc45.x86_64" into "cups.x86_64",
// "cups" and "2.4.20-1.fc45".
func splitNevra(nevra string) (nameArch, name, version string) {
	dot := strings.LastIndexByte(nevra, '.')
	if dot < 0 {
		return "", "", ""
	}
	arch, rest := nevra[dot+1:], nevra[:dot]
	rel := strings.LastIndexByte(rest, '-')
	if rel < 0 {
		return "", "", ""
	}
	ver := strings.LastIndexByte(rest[:rel], '-')
	if ver < 0 {
		return "", "", ""
	}
	name, version = rest[:ver], rest[ver+1:]
	if _, v, ok := strings.Cut(version, ":"); ok { // the epoch only matters to dnf
		version = v
	}
	return name + "." + arch, name, version
}

// ScanDnf returns the security advisories waiting for installed packages,
// by name.arch. Every one comes with the update that fixes it.
func ScanDnf() (map[string][]Vuln, error) {
	var rows []advisoryRow
	if err := dnfJSON(&rows, "advisory", "list", "--security", "--updates", "--json"); err != nil {
		return nil, err
	}
	out := map[string][]Vuln{}
	if len(rows) == 0 {
		return out, nil
	}

	// the CVEs of each advisory, asked once for all of them
	var names []string
	for _, r := range rows {
		names = append(names, r.Name)
	}
	slices.Sort(names)
	names = slices.Compact(names)
	var infos []advisoryInfo
	_ = dnfJSON(&infos, append([]string{"advisory", "info", "--json"}, names...)...) // without it: no CVE ids
	info := map[string]advisoryInfo{}
	for _, in := range infos {
		info[in.Name] = in
	}

	for _, r := range rows {
		key, name, version := splitNevra(r.Nevra)
		if key == "" {
			continue
		}
		v := Vuln{ID: r.Name, Severity: parseSeverity(r.Severity), Fixed: version, Fixable: true,
			URL: "https://bodhi.fedoraproject.org/updates/" + r.Name}
		in := info[r.Name]
		v.Summary = firstLine(in.Description)
		// an advisory often updates dozens of packages at once (a cups fix
		// rebuilds everything printing), and its CVE bugs are titled
		// "CVE-… cups: …": keep the ones about this package (or the one
		// it is split from: freerdp for freerdp-libs)
		bugs := false
		for _, ref := range in.References {
			cves := cveRe.FindAllString(ref.Title+" "+ref.ID, -1)
			bugs = bugs || len(cves) > 0
			if len(cves) == 0 || !aboutPackage(ref.Title, name) {
				continue
			}
			for _, c := range cves {
				if !slices.Contains(v.CVEs, c) {
					v.CVEs = append(v.CVEs, c)
				}
			}
			v.Details = append(v.Details, ref.Title)
		}
		if !bugs { // no bug names a CVE: the advisory's text may (dbus)
			for _, c := range cveRe.FindAllString(in.Title+" "+in.Description, -1) {
				if !slices.Contains(v.CVEs, c) {
					v.CVEs = append(v.CVEs, c)
				}
			}
		}
		if bugs && len(v.CVEs) == 0 && v.Summary != "" {
			v.Summary = "rebuilt in a security update: " + v.Summary
		}
		if slices.ContainsFunc(out[key], func(x Vuln) bool { return x.ID == v.ID }) {
			continue
		}
		out[key] = append(out[key], v)
	}
	return out, nil
}

// aboutPackage: a bug titled "CVE-… cups: …" is about cups, and about
// cups-libs and cups-client too.
func aboutPackage(title, name string) bool {
	t := strings.ToLower(title)
	n := strings.ToLower(name)
	for {
		if strings.Contains(t, " "+n+":") {
			return true
		}
		i := strings.LastIndexByte(n, '-')
		if i <= 0 {
			return false
		}
		n = n[:i]
	}
}

func firstLine(s string) string {
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "---") {
			continue
		}
		return strings.TrimSpace(strings.TrimLeft(l, "-*• ")) // a list item: "- Update to 1.0.21"
	}
	return ""
}
