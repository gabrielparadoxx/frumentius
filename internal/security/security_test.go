package security

import "testing"

func TestSplitNevra(t *testing.T) {
	for _, c := range []struct{ in, key, name, ver string }{
		{"cups-1:2.4.20-1.fc45.x86_64", "cups.x86_64", "cups", "2.4.20-1.fc45"},
		{"cups-filters-driverless-1:2.0.1-18.fc45.x86_64", "cups-filters-driverless.x86_64", "cups-filters-driverless", "2.0.1-18.fc45"},
		{"sstp-client-1.0.21-1.fc45.x86_64", "sstp-client.x86_64", "sstp-client", "1.0.21-1.fc45"},
		{"bogus", "", "", ""},
	} {
		k, n, v := splitNevra(c.in)
		if k != c.key || n != c.name || v != c.ver {
			t.Errorf("splitNevra(%q) = %q %q %q, want %q %q %q", c.in, k, n, v, c.key, c.name, c.ver)
		}
	}
}

func TestAboutPackage(t *testing.T) {
	title := "CVE-2026-87875 cups: OpenPrinting CUPS: Heap out-of-bounds read [fedora-all]"
	for name, want := range map[string]bool{"cups": true, "cups-libs": true, "cups-filters-driverless": true,
		"freerdp-libs": false, "libcups": false} {
		if got := aboutPackage(title, name); got != want {
			t.Errorf("aboutPackage(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestCompare(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{
		{"1.10.0", "1.9.3", 1}, {"v0.17.0", "0.10.0", 1}, {"1.2", "v1.2", 0},
		{"1.0.0-rc1", "1.0.0", -1}, {"1.0rc1", "1.0", -1}, {"1.0.post1", "1.0", 1},
		{"go1.24.1", "1.24", 1}, {"42.0.0", "46.0.0", -1},
	} {
		if got := compare(c.a, c.b); got != c.want {
			t.Errorf("compare(%q, %q) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestOSVVulnFixedAndSeverity(t *testing.T) {
	o := &osvVuln{ID: "GHSA-x", Aliases: []string{"CVE-2023-49083", "PYSEC-1"}, Summary: "NULL deref"}
	o.DatabaseSpecific.Severity = "MODERATE"
	o.Affected = make([]struct {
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
	}, 1)
	a := &o.Affected[0]
	a.Package.Name, a.Package.Ecosystem = "Cryptography", PyPI
	a.Ranges = make([]struct {
		Type   string `json:"type"`
		Events []struct {
			Introduced   string `json:"introduced"`
			Fixed        string `json:"fixed"`
			LastAffected string `json:"last_affected"`
		} `json:"events"`
	}, 1)
	a.Ranges[0].Type = "ECOSYSTEM"
	a.Ranges[0].Events = append(a.Ranges[0].Events,
		struct {
			Introduced   string `json:"introduced"`
			Fixed        string `json:"fixed"`
			LastAffected string `json:"last_affected"`
		}{Fixed: "39.0.1"},
		struct {
			Introduced   string `json:"introduced"`
			Fixed        string `json:"fixed"`
			LastAffected string `json:"last_affected"`
		}{Fixed: "41.0.6"},
		struct {
			Introduced   string `json:"introduced"`
			Fixed        string `json:"fixed"`
			LastAffected string `json:"last_affected"`
		}{Fixed: "42.0.0"})

	v := o.vuln(query{eco: PyPI, name: "cryptography", ver: "41.0.0"})
	if v.Fixed != "41.0.6" {
		t.Errorf("Fixed = %q, want the first fix after 41.0.0: 41.0.6", v.Fixed)
	}
	if v.Severity != Moderate {
		t.Errorf("Severity = %v, want moderate", v.Severity)
	}
	if len(v.CVEs) != 1 || v.CVEs[0] != "CVE-2023-49083" {
		t.Errorf("CVEs = %v", v.CVEs)
	}
}

func TestCVSSSeverity(t *testing.T) {
	o := &osvVuln{}
	o.Severity = append(o.Severity, struct {
		Type  string `json:"type"`
		Score string `json:"score"`
	}{"CVSS_V3", "CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:N/A:N"})
	if got := cvssSeverity(o); got != High {
		t.Errorf("network, high confidentiality = %v, want high", got)
	}
	o.Severity[0].Score = "CVSS:3.1/AV:L/AC:L/PR:N/UI:N/S:U/C:N/I:N/A:H"
	if got := cvssSeverity(o); got != Moderate {
		t.Errorf("local, high availability = %v, want moderate", got)
	}
}

func TestSameFlaw(t *testing.T) {
	a := Vuln{ID: "GHSA-1", CVEs: []string{"CVE-2023-39325"}}
	b := Vuln{ID: "GO-2023-2102", CVEs: []string{"CVE-2023-39325", "CVE-2023-44487"}}
	if !sameFlaw(a, b) {
		t.Error("GHSA and GO records of one CVE not merged")
	}
	if sameFlaw(a, Vuln{ID: "GHSA-2", CVEs: []string{"CVE-2024-1"}}) {
		t.Error("different flaws merged")
	}
}
