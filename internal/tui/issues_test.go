package tui

import (
	"errors"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"frumentius/internal/packages/dnf"
	"frumentius/internal/packages/gotool"
)

func screen(t *testing.T, m model) string {
	t.Helper()
	s := ansi.Strip(m.View().Content)
	for _, l := range strings.Split(s, "\n") {
		if w := ansi.StringWidth(l); w > m.width { // the banner's lines are shorter
			t.Errorf("a line is %d wide, more than %d: %q", w, m.width, l)
		}
	}
	return s
}

func TestSearchSaysWhoDidNotAnswer(t *testing.T) {
	m := clickModel(1)
	m.lastQuery, m.searchID, m.pending = "htop", 1, 3
	for _, s := range []source{srcCargo, srcNpm, srcGo} {
		next, _ := m.Update(searchResultMsg{id: 1, src: s, query: "htop", err: errors.New("no route")})
		m = next.(model)
	}
	if s := screen(t, m); !strings.Contains(s, "no answer from cargo, npm +1") || !strings.Contains(s, "no answer from cargo, npm, go") {
		t.Error(s)
	}
	m.startSearch(2, "htop")
	if m.searchNote() != "" {
		t.Error("still there for the next search")
	}
}

func TestOldDnf(t *testing.T) {
	m := clickModel(1)
	m.lastQuery = "htop"
	m.srcStatus[srcDnf] = sourceStatus{checked: true, tooOld: true, version: "4.25.0"}
	if s := screen(t, m); !strings.Contains(s, "no dnf results: needs dnf5") {
		t.Error(s)
	}
	next, cmd := m.Update(keyPress("f5"))
	if m = next.(model); cmd != nil || m.reviewing || !strings.Contains(screen(t, m), "this is dnf 4.25.0") {
		t.Error("f5 with dnf 4")
	}
	m.filtering = true
	if s := screen(t, m); !strings.Contains(s, "too old: this is dnf 4.25.0, frumentius needs dnf5") {
		t.Error(s)
	}
	m.filtering, m.srcOff[srcDnf] = false, true
	if m.searchNote() != "" {
		t.Error("dnf is turned off, still complains")
	}
}

func TestReviewWrapsLongLines(t *testing.T) {
	long := strings.Repeat("some words ", 12) + "REASON"
	m := reviewModel(false, "Installing")
	m.rv.tx.Notes = []string{long}
	m.rv.safe.err = errors.New(long)
	if s := screen(t, m); strings.Count(s, "REASON") != 2 {
		t.Error(s)
	}
	m.rv.err = errors.New(long)
	if s := screen(t, m); !strings.Contains(s, "REASON") {
		t.Error(s)
	}
}

func TestRemovalDownload(t *testing.T) {
	m := reviewModel(false, "Removing")
	m.rv.tx.Download, m.rv.tx.Remove, m.rv.tx.Net, m.rv.tx.Freed = "", "3 MiB", "3 MiB", true
	if s := screen(t, m); !strings.Contains(s, "│ nothing to download") || !strings.Contains(s, "−3 MiB removed") {
		t.Error(s)
	}
}

func TestNarrowListKeepsNames(t *testing.T) {
	m := clickModel(0)
	m.width, m.height = 60, 15
	it := item{name: "httpie.noarch", repo: "updates", status: dnf.Upgradable, version: "3.2.4-1.fc45", newVersion: "3.2.5-1.fc45"}
	m.sel.mark(it, actInstall)
	for _, versions := range []bool{false, true} {
		m.list = results{versions: versions}
		m.list.setItems([]item{it})
		m.resize()
		if s := screen(t, m); strings.Count(s, "httpie.noarch") != 2 || !strings.Contains(s, "↑") {
			t.Errorf("versions %v:\n%s", versions, s)
		}
	}
	m = clickModel(3) // wide: everything
	if s := screen(t, m); !strings.Contains(s, "✓ installed") || !strings.Contains(s, "fedora") {
		t.Error(s)
	}
}

func TestGoPathIsBestMatch(t *testing.T) {
	var per [numSources][]item
	per[srcCargo] = []item{{name: "a", src: srcCargo}}
	per[srcGo] = []item{goItem(gotool.Program{Name: "my-tool", Path: "one.org/my-tool"})}
	got := mergeResults(per, "https://one.org/my-tool", false)
	if got[len(got)-1].src != srcGo {
		t.Errorf("best is %q", got[len(got)-1].name)
	}
}
