package tui

import (
	"image/color"
	"math/bits"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// The title banner is pixel art, drawn the way Claude Code draws its crab:
// every terminal cell holds a 2×2 block of square "pixels", drawn with the
// quadrant characters ▘▝▖▗▀▄▌▐▚▞▛▜▙▟. A quadrant shape can only take one
// colour, but a fully lit cell is drawn as ▀ over a background so it keeps
// both pixel rows' colours. That gives the letters a top-to-bottom gradient,
// and cells alternate light/dark shades for a boxy checker texture.

// glyphs is a tiny lowercase font, 4 pixels tall: an ascender row for f, t
// and i, then 3 rows of x-height. '#' is a lit pixel.
var glyphs = map[rune][]string{
	'f': {".##", "###", ".#.", ".#."},
	'r': {"...", "###", "#..", "#.."},
	'u': {"...", "#.#", "#.#", "###"},
	'm': {".....", "#####", "#.#.#", "#.#.#"},
	'e': {"...", "###", "##.", "###"},
	'n': {"...", "##.", "#.#", "#.#"},
	't': {".#.", "###", ".#.", ".##"},
	'i': {"#", ".", "#", "#"},
	's': {"...", ".##", ".#.", "##."},
}

// Colours: one per pixel row (light lilac down to the brand purple and
// deeper), and a darker twin of each for the checker dither.
var (
	bannerRows = []string{"#E7B8F0", "#D68FE2", "#C061CB", "#A347B3"}
	bannerDark = []string{"#D9A6E3", "#C77DD4", "#AE51BB", "#923CA2"}
)

// bannerText is the word the banner spells.
const bannerText = "frumentius"

// banner is rendered once; its size decides whether it fits on screen.
var banner = renderBanner(bannerText)

var (
	bannerW = ansi.StringWidth(strings.SplitN(banner, "\n", 2)[0])
	bannerH = strings.Count(banner, "\n") + 1
)

// renderBanner lays out the glyphs on a pixel grid and turns each 2×2 block
// of pixels into one terminal cell.
func renderBanner(text string) string {
	const gap = 1
	height := len(glyphs[[]rune(text)[0]])

	// pixel grid: 0 empty, 1 letter
	width := 0
	for i, r := range text {
		if i > 0 {
			width += gap
		}
		width += len(glyphs[r][0])
	}
	width += width % 2 // whole cells
	grid := make([][]byte, height)
	for y := range grid {
		grid[y] = make([]byte, width)
	}

	x0 := 0
	for _, r := range text {
		g := glyphs[r]
		for y, line := range g {
			for x, c := range line {
				if c == '#' {
					grid[y][x0+x] = 1
				}
			}
		}
		x0 += len(g[0]) + gap
	}
	lit := func(x, y int) bool {
		return y < height && x < width && grid[y][x] == 1
	}
	// shade is the colour of pixel row y in terminal cell (cx, cy); cells
	// alternate light and dark like a checkerboard for texture.
	shade := func(cx, cy, y int) color.Color {
		if (cx+cy)%2 == 1 {
			return lipgloss.Color(bannerDark[y])
		}
		return lipgloss.Color(bannerRows[y])
	}

	var rows []string
	for y, cy := 0, 0; y < height; y, cy = y+2, cy+1 {
		var b strings.Builder
		for x, cx := 0, 0; x < width; x, cx = x+2, cx+1 {
			var mask int
			for i, on := range []bool{lit(x, y), lit(x+1, y), lit(x, y+1), lit(x+1, y+1)} {
				if on {
					mask |= 1 << i
				}
			}
			top, bot := shade(cx, cy, y), shade(cx, cy, min(y+1, height-1))
			switch mask {
			case 0:
				b.WriteString(" ")
			case 0b1111: // full cell: keep both rows' colours with ▀ over a background
				b.WriteString(lipgloss.NewStyle().Foreground(top).Background(bot).Render("▀"))
			default: // a quadrant shape takes one colour: the row with more pixels lit
				fg := top
				if bits.OnesCount(uint(mask&0b1100)) > bits.OnesCount(uint(mask&0b0011)) {
					fg = bot
				}
				b.WriteString(lipgloss.NewStyle().Foreground(fg).Render(quadrants[mask]))
			}
		}
		rows = append(rows, b.String())
	}
	return strings.Join(rows, "\n")
}

// quadrants maps lit pixels of a 2×2 cell (bits: 1 top-left, 2 top-right,
// 4 bottom-left, 8 bottom-right) to the block character that draws them.
var quadrants = [16]string{
	" ", "▘", "▝", "▀", "▖", "▌", "▞", "▛",
	"▗", "▚", "▐", "▜", "▄", "▙", "▟", "█",
}

// The banner straddles the frame's top border, where the plain " frumentius "
// label used to be: its last row is the border label, the rows above it sit
// over the border, lined up with it.
//
//	   ▟▌▄▖▖▖▄▄▖▄▖▄ ▟▖▘▖▖▗▖
//	┌─ ▐ ▌ ▙▌▌▌▌▀▖▌▌▐▖▌▙▌▟ ─────┬─ selected (2) ─┐

// bannerIndent lines the rows above the border up with the label: "┌─ ".
const bannerIndent = "   "

// bannerLines is how many screen rows the banner adds above the frame: none
// when the window is too small, and the plain border label is used instead.
func (m model) bannerLines() int {
	resW, _ := m.paneWidths()
	if resW < bannerW+3 || m.height < bannerH+16 {
		return 0
	}
	return bannerH - 1
}

// bannerView returns the rows drawn above the frame and the label for the top
// border.
func (m model) bannerView() (above []string, label string) {
	lines := strings.Split(banner, "\n")
	for _, l := range lines[:len(lines)-1] {
		above = append(above, bannerIndent+l)
	}
	return above, " " + lines[len(lines)-1] + " "
}
