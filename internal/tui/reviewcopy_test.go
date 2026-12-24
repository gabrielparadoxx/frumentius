package tui

import (
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"frumentius/internal/packages/dnf"
)

func reviewModel(all bool, title string) model {
	m := clickModel(1)
	m.width = 60
	m.reviewing = true
	m.rv = review{req: plan{dnf: dnf.Request{All: all}}, tx: dnf.Transaction{Download: "2 MiB",
		Sections: []dnf.TxSection{{Title: title, Packages: []dnf.TxPackage{
			{Name: "htop", Version: "3.5.3-1.fc45", Repo: "fedora", Size: "520.8 KiB"},
			{Name: "a-package-with-a-name-far-too-long-for-the-screen", Version: "1.0.20260101gitabcdef-1.fc45", Repo: "updates", Size: "1.0 MiB"},
		}}}}}
	return m
}

func TestReviewCopyAll(t *testing.T) {
	for _, c := range []struct {
		all          bool
		title, first string
	}{{false, "Installing", "review · 2 packages"}, {true, "Upgrading", "system update · 2 packages"}} {
		m := reviewModel(c.all, c.title)
		text := m.reviewText()
		for _, want := range []string{c.title + " (2)", "htop", "3.5.3-1.fc45", "520.8 KiB", "2 MiB to download",
			"a-package-with-a-name-far-too-long-for-the-screen", "1.0.20260101gitabcdef-1.fc45"} {
			if !strings.Contains(text, want) {
				t.Errorf("%q is missing from:\n%s", want, text)
			}
		}
		if !strings.HasPrefix(text, c.first) || strings.Contains(text, "\x1b") {
			t.Errorf("copied %q", text)
		}
		next, cmd := m.Update(keyPress("alt+c"))
		m = next.(model)
		if cmd == nil || !strings.Contains(ansi.Strip(m.View().Content), "✓ all of it copied") {
			t.Error("alt+c did not copy, or does not say so")
		}
	}

	m := reviewModel(false, "Installing")
	m.rv.err = errors.New("no match for argument: x\nsecond line")
	if got := m.reviewText(); got != "dnf no match for argument: x\ndnf second line" {
		t.Errorf("error copied as %q", got)
	}
	m.rv = review{loading: true}
	if _, cmd := m.Update(keyPress("alt+c")); cmd != nil {
		t.Error("copied while still resolving")
	}
	m.rv = review{}
	if got := m.reviewText(); !strings.HasSuffix(got, "\nnothing to do, the system already looks like that") {
		t.Errorf("nothing to do copied as %q", got)
	}
}

func TestReviewDrag(t *testing.T) {
	m := reviewModel(false, "Installing")
	x, y := find(t, m, "Installing (2)")
	x2, y2 := find(t, m, "htop")
	var cmd tea.Cmd
	for _, msg := range []tea.Msg{
		tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft},
		tea.MouseMotionMsg{X: x2 + 2, Y: y2, Button: tea.MouseLeft},
		tea.MouseReleaseMsg{X: x2 + 4, Y: y2, Button: tea.MouseLeft},
	} {
		var next tea.Model
		next, cmd = m.Update(msg)
		m = next.(model)
	}
	if got := m.rv.sel.text(m.reviewPlain()); got != "Installing (2)\n    htop" {
		t.Errorf("selected %q", got)
	}
	s := m.View().Content
	if cmd == nil || !strings.Contains(ansi.Strip(s), "✓ copied") {
		t.Error("did not copy, or does not say so")
	}
	for _, l := range strings.Split(s, "\n") {
		if w := ansi.StringWidth(l); w != m.width {
			t.Errorf("a line is %d wide: %q", w, ansi.Strip(l))
		}
	}
	// other lines on screen: the selection is gone
	m.rv.safe.checking = true
	if got := m.rv.sel.highlight(m.reviewLines(58)); strings.Contains(strings.Join(got, ""), "\x1b[7m") {
		t.Error("still highlighted after the text changed")
	}
}
