package run

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// screen keeps what was printed as lines of plain text, following the few
// escape sequences progress displays are made of: back to the start of
// the line, some lines up, clear from here. Colours are dropped.
type screen struct {
	lines    [][]rune
	row, col int
	pending  []byte // an unfinished escape sequence or character
	step     int    // see stepMark
	from     int    // the line the current step started on
}

const maxLines = 20000 // older ones go

func (s *screen) line() *[]rune {
	for s.row >= len(s.lines) {
		s.lines = append(s.lines, nil)
	}
	return &s.lines[s.row]
}

func (s *screen) put(r rune) {
	l := s.line()
	for len(*l) < s.col {
		*l = append(*l, ' ')
	}
	if s.col < len(*l) {
		(*l)[s.col] = r
	} else {
		*l = append(*l, r)
	}
	s.col++
}

func (s *screen) newline() {
	s.line()
	s.row++
	s.col = 0
	s.line()
	if over := len(s.lines) - maxLines; over > 0 && s.row >= over {
		s.lines = append([][]rune(nil), s.lines[over:]...)
		s.row -= over
		s.from = max(s.from-over, 0)
	}
}

// current is the line the cursor is on.
func (s *screen) current() string { return string(*s.line()) }

func (s *screen) text() []string {
	out := make([]string, len(s.lines))
	for i, l := range s.lines {
		out[i] = strings.TrimRight(string(l), " ")
	}
	return out
}

func (s *screen) write(b []byte) {
	if len(s.pending) > 0 {
		b = append(s.pending, b...)
		s.pending = nil
	}
	for len(b) > 0 {
		n := s.next(b)
		if n == 0 { // cut off in the middle: wait for the rest
			s.pending = append([]byte(nil), b...)
			return
		}
		b = b[n:]
	}
}

// next handles one character or escape sequence and returns its length, 0
// when it isn't complete.
func (s *screen) next(b []byte) int {
	switch b[0] {
	case '\n':
		s.newline()
		return 1
	case '\r':
		s.col = 0
		return 1
	case '\b':
		s.col = max(s.col-1, 0)
		return 1
	case '\t':
		s.col = s.col/8*8 + 8
		return 1
	case 0x1b:
		return s.escape(b)
	}
	if b[0] < 0x20 || b[0] == 0x7f {
		return 1
	}
	if !utf8.FullRune(b) {
		return 0
	}
	r, n := utf8.DecodeRune(b)
	s.put(r)
	return n
}

func (s *screen) escape(b []byte) int {
	if len(b) < 2 {
		return 0
	}
	switch b[1] {
	case '[':
		for i := 2; i < len(b); i++ {
			if b[i] >= 0x40 && b[i] <= 0x7e {
				s.csi(string(b[2:i]), b[i])
				return i + 1
			}
		}
		return 0
	case ']', 'P', '_', '^': // a string, up to BEL or ESC \
		for i := 2; i < len(b); i++ {
			if b[i] == 7 {
				s.osc(string(b[2:i]))
				return i + 1
			}
			if b[i] == 0x1b {
				if i+1 == len(b) {
					return 0
				}
				s.osc(string(b[2:i]))
				return i + 2
			}
		}
		if len(b) > 64<<10 { // never ends: not one after all
			return 2
		}
		return 0
	case '(', ')':
		if len(b) < 3 {
			return 0
		}
		return 3
	}
	return 2
}

func (s *screen) osc(text string) {
	if n, ok := strings.CutPrefix(text, stepMark); ok {
		if i, err := strconv.Atoi(n); err == nil {
			if s.col > 0 {
				s.newline()
			}
			s.step, s.from = i, s.row
		}
	}
}

func (s *screen) csi(params string, final byte) {
	n, err := strconv.Atoi(params)
	count := max(n, 1)
	if err != nil {
		n, count = 0, 1
	}
	switch final {
	case 'A':
		s.row = max(s.row-count, 0)
	case 'B':
		s.row += count
		s.line()
	case 'C':
		s.col += count
	case 'D':
		s.col = max(s.col-count, 0)
	case 'E':
		s.row, s.col = s.row+count, 0
		s.line()
	case 'F':
		s.row, s.col = max(s.row-count, 0), 0
	case 'G':
		s.col = count - 1
	case 'K', 'J':
		l := s.line()
		switch n {
		case 0:
			*l = (*l)[:min(s.col, len(*l))]
			if final == 'J' {
				s.lines = s.lines[:s.row+1]
			}
		case 2:
			*l = nil
		}
	}
}
