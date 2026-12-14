package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"frumentius/internal/run"
)

func applyModel(n int) model {
	m := clickModel(0)
	m.width, m.height = 80, 30
	var lines []string
	for i := range n {
		lines = append(lines, fmt.Sprintf("line %03d", i))
	}
	m.apply = apply{job: &run.Job{}, cmds: [][]string{{"sudo", "dnf"}}, snap: run.Snapshot{Lines: lines}}
	return m
}

func press(m model, keys ...string) model {
	for _, k := range keys {
		code := map[string]rune{"home": tea.KeyHome, "end": tea.KeyEnd, "up": tea.KeyUp}[k]
		msg := keyPress(k)
		if code != 0 {
			msg = tea.KeyPressMsg{Code: code}
		}
		next, _ := m.Update(msg)
		m = next.(model)
	}
	return m
}

func TestOutputScroll(t *testing.T) {
	m := applyModel(200)
	has := func(s string) bool { return strings.Contains(ansi.Strip(m.View().Content), s) }
	if !has("line 199") {
		t.Error("not at the end")
	}
	m = press(m, "home")
	if !has("line 000") || has("line 199") {
		t.Error("home is not the beginning")
	}
	m.apply.snap.Lines = append(m.apply.snap.Lines, "new one")
	if !has("line 000") || has("new one") {
		t.Error("new output moved it")
	}
	if m = press(m, "end"); !has("new one") {
		t.Error("end does not follow")
	}
	m.apply.snap.Lines = append(m.apply.snap.Lines, "newer")
	if !has("newer") {
		t.Error("stopped following")
	}
}

func TestOutputSizes(t *testing.T) {
	m := applyModel(200)
	for _, h := range []int{4, 5, 8, 12, 30, 60} {
		m.height = h
		for _, prompt := range []*run.Prompt{nil, {Text: "Password:", Secret: true}} {
			m.apply.snap.Prompt = prompt
			for range 3 {
				if got := len(strings.Split(m.View().Content, "\n")); got != h {
					t.Errorf("size %d on %d rows draws %d", m.apply.out.size, h, got)
				}
				m = press(m, "alt+o")
			}
		}
	}
	m.height, m.apply.snap.Prompt = 30, nil
	_, small := m.applyHeights()
	_, big := press(m, "alt+o").applyHeights()
	_, none := press(m, "alt+o", "alt+o").applyHeights()
	if small > 8 || big < 15 || none != 0 {
		t.Errorf("heights %d %d %d", small, big, none)
	}
}

func TestOutputSelect(t *testing.T) {
	m := applyModel(50)
	long := strings.Repeat("abcdefghij", 12) // wraps at 75
	m.apply.snap.Lines = append(m.apply.snap.Lines, long, "last")
	x, y := find(t, m, "line 049")
	_, y2 := find(t, m, "last")
	for _, msg := range []tea.Msg{
		tea.MouseClickMsg{X: x + 5, Y: y, Button: tea.MouseLeft},
		tea.MouseMotionMsg{X: x + 2, Y: y2, Button: tea.MouseLeft},
		tea.MouseReleaseMsg{X: x + 2, Y: y2, Button: tea.MouseLeft},
	} {
		next, _ := m.Update(msg)
		m = next.(model)
	}
	if got, want := m.apply.out.sel.text(m.apply.outputLines()), "049\n"+long+"\nla"; got != want {
		t.Errorf("selected %q, want %q", got, want)
	}
	if !strings.Contains(ansi.Strip(m.View().Content), "✓ copied") {
		t.Error("does not say it was copied")
	}
}

func TestTighten(t *testing.T) {
	for in, want := range map[string]string{
		"[  8/103] vim-common-2:9.2.1129-1.fc45.x86_64             40% [=======           ] |   2.2 MiB/s |   3.4 MiB |  00m02s": "[  8/103] vim-common-2:9.2.1129-1.fc45.x86_64  40% |  2.2 MiB/s |  3.4 MiB |  00m02s",
		" pkgconf-m4                     noarch       0:2.5.1":                                                                   " pkgconf-m4                     noarch       0:2.5.1",
	} {
		if got := tighten(in); got != want {
			t.Errorf("%q", got)
		}
	}
}

// The main bar is as high for one package as for many, at any output size.
func TestBarHeight(t *testing.T) {
	for _, items := range []int{0, 1, 3, 12} {
		for _, size := range []outputSize{outputSmall, outputBig, outputHidden} {
			for _, h := range []int{20, 34, 70} {
				m := applyModel(50)
				m.height = h
				m.apply.out.size = size
				m.apply.prog = run.Progress{Known: true, Part: .5, What: "Downloading", N: 1, Of: max(items, 1), Detail: "1 MiB/s"}
				for i := range items {
					m.apply.prog.Items = append(m.apply.prog.Items, run.Item{Name: fmt.Sprintf("pkg%d", i), Part: .5})
				}
				n := 0
				for _, l := range strings.Split(ansi.Strip(m.View().Content), "\n") {
					if strings.HasPrefix(l, "│  ▌") {
						n++
					}
				}
				if n != barThick {
					t.Errorf("%d packages, output %d, %d rows: bar is %d high", items, size, h, n)
				}
			}
		}
	}
}
