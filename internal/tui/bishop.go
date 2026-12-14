package tui

import (
	"strings"

	"charm.land/lipgloss/v2"
)

// Saint Frumentius, first bishop of Aksum and the app's namesake, shrugs
// when a package can't be found: halo, turban, white beard and stole, his
// cross staff in one hand and a question mark over the other.
//
// One character per pixel, '.' is empty; a terminal cell holds two pixels,
// one above the other, so both keep their own colour.
const bishopArt = `
.............hhhh
...h.......htttttth
...h......htttttttth.....qqq
...h.....httlllttttth...qq.qq
.hhhhh..hotttttlllltoh.....qq
.hhhhh..hooseesseesooh....qq
...h....hooswessewsooh....q
...h....hoowssnnsswooh
...h....hoowwsnnswwooh....q
...h....hoowwwwwwwwooh
...h....hoowwweewwwooh
...h.....howwwwwwwwoh...s....s
...h......howwwwwwoh....ssssss
...h......rrwwwwwwrr.....ssss
...h....rrrrrwwwwrrrrr..rrr
..sss..rrrrrrtwwtrrrrrrrrr
..sssrrrrrrrrttttrrrrrrrr
...hrrrrrdrrrtddtrrrdrrr
...h..rrrdrrrddddrrrdrrr
...h..rrrdrrrtddtrrrdrrr
...h..rrrdrrrtddtrrrdrrr
...h.rrrrdrrrtddtrrrdrrrr
...h.rrrrdrrrttttrrrdrrrr
...h.rrrrdrrrttttrrrdrrrr
`

var bishopColors = map[byte]string{
	'h': "#DC8ADD", // halo rim, staff
	'o': "#613583", // halo
	't': "#F3E3F7", // turban, stole
	'l': "#D3B2DC", // folds of the turban
	's': "#7B4A6E", // skin
	'n': "#613656", // nose
	'e': "#1F0C29", // brows, eyes, mouth
	'w': "#F8EFFB", // beard, eyes
	'r': "#9141AC", // robe
	'd': "#4B2366", // folds of the robe, cross on the stole
	'q': "#F6A8FF", // question mark
}

// bishopMinH is the fewest rows that still show his face and both hands.
const bishopMinH = 8

var bishop = renderPixels(strings.Split(strings.Trim(bishopArt, "\n"), "\n"), bishopColors)

// renderPixels turns rows of pixels into lines of half blocks, all of the
// same width.
func renderPixels(px []string, colors map[byte]string) []string {
	width := 0
	for _, r := range px {
		width = max(width, len(r))
	}
	at := func(x, y int) string {
		if y >= len(px) || x >= len(px[y]) {
			return ""
		}
		return colors[px[y][x]]
	}
	var out []string
	for y := 0; y < len(px); y += 2 {
		var b strings.Builder
		for x := range width {
			top, bot := at(x, y), at(x, y+1)
			st := lipgloss.NewStyle()
			switch {
			case top == "" && bot == "":
				b.WriteString(" ")
			case bot == "":
				b.WriteString(st.Foreground(lipgloss.Color(top)).Render("▀"))
			case top == "":
				b.WriteString(st.Foreground(lipgloss.Color(bot)).Render("▄"))
			default:
				b.WriteString(st.Foreground(lipgloss.Color(top)).Background(lipgloss.Color(bot)).Render("▀"))
			}
		}
		out = append(out, b.String())
	}
	return out
}

// bishopSays draws him over a caption in at most h rows of w cells. Short
// of room his robe is cut off first, and then only the caption is left.
func bishopSays(w, h int, caption ...string) string {
	room := min(h-len(caption)-1, len(bishop)) // an empty row in between
	if room < bishopMinH || w < lipgloss.Width(bishop[0]) {
		return strings.Join(caption, "\n")
	}
	lines := append(append([]string{}, bishop[:room]...), "")
	return lipgloss.JoinVertical(lipgloss.Center, append(lines, caption...)...)
}
