package tui

import (
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"frumentius/internal/packages/cargo"
	"frumentius/internal/packages/dnf"
	"frumentius/internal/packages/flatpak"
	"frumentius/internal/packages/npm"
	"frumentius/internal/run"
)

func TestSystemUpdate(t *testing.T) {
	m := clickModel(3)
	m.srcStatus[srcDnf].available = true
	m.sel.mark(item{name: "new", status: dnf.NotInstalled}, actInstall)
	m.sel.mark(item{name: "old", status: dnf.Upgradable}, actInstall)
	m.sel.mark(item{name: "gone", status: dnf.Upgradable}, actRemove)

	next, cmd := m.Update(keyPress("f5")) // cmd is not run: it would ask dnf
	m = next.(model)
	if cmd == nil || !m.reviewing || !m.rv.req.dnf.All || len(m.rv.req.dnf.Install) > 0 {
		t.Fatalf("f5 opened %+v", m.rv.req)
	}
	next, _ = m.Update(resolveResultMsg{id: m.rv.id, tx: dnf.Transaction{Sections: []dnf.TxSection{
		{Title: "Upgrading", Packages: []dnf.TxPackage{{Name: "a"}, {Name: "b"}}},
		{Title: "Skipping packages with broken dependencies", Packages: []dnf.TxPackage{{Name: "c"}}}}}})
	m = next.(model)
	if s := ansi.Strip(m.View().Content); !strings.Contains(s, "system update · 2 packages") {
		t.Error("wrong title:\n" + s)
	}
	if got := strings.Join(m.rv.commands()[0], " "); got != "sudo dnf upgrade --refresh -y" {
		t.Errorf("would run %q", got)
	}
	next, _ = m.installDone(installDoneMsg{req: m.rv.req})
	m = next.(model)
	if !slices.Equal(m.sel.order, []string{"new", "gone"}) {
		t.Errorf("marks left: %v", m.sel.order)
	}
}

// f5 before the tools have been looked for must not claim there is no dnf.
func TestSystemUpdateBeforeCheck(t *testing.T) {
	m := clickModel(3)
	next, cmd := m.Update(keyPress("f5"))
	if m = next.(model); cmd == nil || !m.reviewing {
		t.Error("f5 right after the start does nothing")
	}
	m = clickModel(3)
	m.srcStatus[srcDnf].checked = true
	next, _ = m.Update(keyPress("f5"))
	if m = next.(model); m.reviewing || !strings.Contains(m.flash, "no dnf") {
		t.Error("f5 without dnf opens a review")
	}
}

// While a source is still to answer, an empty list says so.
func TestSearchingShown(t *testing.T) {
	m := clickModel(3)
	m.lastQuery, m.pending = "nothing", 1
	m.list.setItems(nil)
	if s := ansi.Strip(m.View().Content); !strings.Contains(s, "searching…") {
		t.Error("not shown:\n" + s)
	}
	m.pending, m.noResults = 0, true
	if s := ansi.Strip(m.View().Content); strings.Contains(s, "searching…") || !strings.Contains(s, "no package found") {
		t.Error("still shown:\n" + s)
	}
}

// flatpak without its list of apps finds nothing: say how to get the list.
func TestNoFlatpakCatalogue(t *testing.T) {
	m := clickModel(3)
	m.lastQuery, m.noResults = "gimp", true
	m.srcErr[srcFlatpak] = flatpak.ErrNoCatalogue
	if s := ansi.Strip(m.View().Content); strings.Count(s, "flatpak update --appstream") != 2 || strings.Contains(s, "no network") {
		t.Error("not explained:\n" + s)
	}
}

func TestUnknownSizeLeftOut(t *testing.T) {
	m := clickModel(3)
	m.rv = review{ntx: npm.Transaction{Ops: []npm.Op{{Name: "http-server", Action: "update"}}}}
	sum := m.reviewSummary()
	if s := ansi.Strip(strings.Join(sum[:], "\n")); strings.Contains(s, "0 bytes") || !strings.Contains(s, "1 to update") {
		t.Error(s)
	}
}

// Code of a package being installed must not find sudo open.
func TestSudoForgotten(t *testing.T) {
	r := review{req: plan{dnf: dnf.Request{Install: []string{"htop"}},
		cargo: cargo.Request{Install: []cargo.Crate{{Name: "ripgrep", Version: "14.1.1"}}}},
		tx:  dnf.Transaction{Sections: []dnf.TxSection{{Title: "Installing"}}},
		ctx: cargo.Transaction{Ops: []cargo.Op{{Name: "ripgrep"}}}}
	cmds := r.commands()
	if len(cmds) != 3 || !isSudo(cmds[0]) || !slices.Equal(cmds[1], sudoForget) || cmds[2][0] != "cargo" {
		t.Errorf("with dnf: %v", cmds)
	}
	r.tx = dnf.Transaction{}
	if cmds = r.commands(); len(cmds) != 1 {
		t.Errorf("without: %v", cmds)
	}
}

func TestPasswordBoxNamesCommand(t *testing.T) {
	ask := func(cmd ...string) string {
		return ansi.Strip(apply{cmds: [][]string{cmd}, snap: run.Snapshot{Prompt: &run.Prompt{Text: "[sudo] password:", Secret: true}}}.asking(90))
	}
	if s := ask("sudo", "dnf", "upgrade"); !strings.Contains(s, "asked during: sudo dnf upgrade") || strings.Contains(s, "careful") {
		t.Error(s)
	}
	if s := ask("npm", "install", "-g", "x"); !strings.Contains(s, "careful: npm") {
		t.Error(s)
	}
}
