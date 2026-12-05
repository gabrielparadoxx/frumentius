package tui

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// The whole screen is one table drawn by hand instead of separate lipgloss
// boxes, so neighbouring panes share their edges (├ ┤ ┬ ┴) and labels can
// sit on the border itself, btop style:
//
//	┌──────────────────────────┬─ selected (2) ─┐
//	│ results                  │ marked pkgs    │
//	├──────────────────────────┴────────────────┤
//	│ search                                    │
//	├───────────────────────────────────────────┤
//	│ info                                      │
//	└─ tab select ─ enter install ─ esc quit ───┘

const (
	hLine = "─"
	vLine = "│"
)

// fit pads or cuts an ANSI-styled line to exactly w cells.
func fit(s string, w int) string {
	if w <= 0 {
		return ""
	}
	s = ansi.Truncate(s, w, "")
	return s + strings.Repeat(" ", max(w-ansi.StringWidth(s), 0))
}

// fitLines returns exactly h lines of exactly w cells from s.
func fitLines(s string, w, h int) []string {
	var lines []string
	if s != "" {
		lines = strings.Split(s, "\n")
	}
	out := make([]string, max(h, 0))
	for i := range out {
		l := ""
		if i < len(lines) {
			l = lines[i]
		}
		out[i] = fit(l, w)
	}
	return out
}

// rule draws a horizontal border: left, then one run of ─ per width joined
// by mid, then right. A run with a label shows it near its start, "─ label ─…",
// if it fits.
func rule(left, mid, right string, widths []int, labels ...string) string {
	var b strings.Builder
	b.WriteString(left)
	for i, w := range widths {
		if i > 0 {
			b.WriteString(mid)
		}
		label := ""
		if i < len(labels) {
			label = labels[i]
		}
		lw := ansi.StringWidth(label)
		if label == "" || lw+1 > w {
			b.WriteString(strings.Repeat(hLine, max(w, 0)))
			continue
		}
		b.WriteString(hLine + label + strings.Repeat(hLine, w-lw-1))
	}
	b.WriteString(right)
	return b.String()
}

// row joins already fitted cells with vertical borders.
func row(cells ...string) string {
	return vLine + strings.Join(cells, vLine) + vLine
}
