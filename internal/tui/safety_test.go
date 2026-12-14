package tui

import (
	"testing"

	"frumentius/internal/packages/npm"
	"frumentius/internal/security"
)

func TestCanApply(t *testing.T) {
	r := review{ntx: npm.Transaction{Ops: []npm.Op{{Name: "x", Action: "install"}}}}
	r.safe = safety{checking: true}
	if r.canApply() {
		t.Error("y allowed before the check answered")
	}
	r.safe = safety{names: []string{"npm x 1"}, vulns: map[string][]security.Vuln{"npm x 1": {{ID: "GHSA-1", Severity: security.High}}}}
	if !r.canApply() {
		t.Error("an ordinary vulnerability must not block y")
	}
	r.safe.vulns["npm x 1"] = append(r.safe.vulns["npm x 1"], security.Vuln{ID: "MAL-1", Malicious: true})
	if r.canApply() {
		t.Error("y allowed with a known attack in the plan")
	}
}
