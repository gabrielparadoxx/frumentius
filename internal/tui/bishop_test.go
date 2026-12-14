package tui

import (
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
)

func TestBishopFits(t *testing.T) {
	for _, l := range bishop {
		if lipgloss.Width(l) != lipgloss.Width(bishop[0]) {
			t.Fatalf("rows of different widths: %d and %d", lipgloss.Width(l), lipgloss.Width(bishop[0]))
		}
	}
	for h := 1; h < 30; h++ {
		s := bishopSays(80, h, "not found")
		if got := lipgloss.Height(s); got > h {
			t.Errorf("%d rows drawn in %d", got, h)
		}
		if !strings.Contains(s, "not found") {
			t.Errorf("no caption in %d rows", h)
		}
	}
	if s := bishopSays(20, 30, "not found"); s != "not found" {
		t.Error("drawn wider than the pane")
	}
}
