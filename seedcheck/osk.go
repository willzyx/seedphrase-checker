package main

import (
	"io"
	"strings"
)

// On-screen keyboard. Secrets are never typed: the user moves a cursor over a
// grid with the arrow keys and selects a cell with Enter.
//
// The cells form a ring in a fixed, familiar order, and before every single
// selection the ring is rotated by a fresh uniformly random amount. Whatever
// symbol the user is after is therefore equally likely to sit in any cell,
// independently of the symbol, so the sequence of arrow presses (all that a
// keystroke logger gets) carries no information about it, no matter which
// route the user takes to the cell.

const cellWidth = 5 // every label is 1 to 3 characters

// Labels of the cells that are not characters.
const (
	lblEnd   = "END" // end of a 3-letter word
	lblDel   = "DEL" // remove the last letter / character
	lblSpace = "SP"  // the space character
	lblDone  = "OK"  // passphrase finished
	lblReset = "RST" // cancel, start over with a new seed phrase
)

type grid struct {
	labels []string // the ring, in display order
	cols   int
}

func (g grid) rows() int { return len(g.labels) / g.cols }

// center is the cell where the cursor starts.
func (g grid) center() int { return g.rows()/2*g.cols + g.cols/2 }

// at returns the index of the label shown in cell pos for a given rotation.
func (g grid) at(pos, shift int) int { return (pos + shift) % len(g.labels) }

// move returns the cell reached from pos; the grid wraps around on all sides.
func (g grid) move(pos int, k key) int {
	r, c := pos/g.cols, pos%g.cols
	switch k {
	case keyUp:
		r = (r + g.rows() - 1) % g.rows()
	case keyDown:
		r = (r + 1) % g.rows()
	case keyLeft:
		c = (c + g.cols - 1) % g.cols
	case keyRight:
		c = (c + 1) % g.cols
	}
	return r*g.cols + c
}

// render draws the grid with the cursor on cell cur. The cursor is marked
// with brackets (and colour), never with reverse video alone, so that it
// survives on any display and can be read back as plain text.
func (g grid) render(shift, cur int) []string {
	border := "    +" + strings.Repeat("-", g.cols*cellWidth) + "+"
	lines := []string{border}
	for r := 0; r < g.rows(); r++ {
		var b strings.Builder
		b.WriteString("    |")
		for c := 0; c < g.cols; c++ {
			pos := r*g.cols + c
			s := g.labels[g.at(pos, shift)]
			if pos == cur {
				s = "[" + s + "]"
			}
			left := (cellWidth - len(s)) / 2
			b.WriteString(strings.Repeat(" ", left))
			if pos == cur {
				b.WriteString(cGreen + s + cReset)
			} else {
				b.WriteString(s)
			}
			b.WriteString(strings.Repeat(" ", cellWidth-len(s)-left))
		}
		b.WriteString("|")
		lines = append(lines, b.String())
	}
	return append(lines, border)
}

func newWordGrid() grid {
	var l []string
	for c := 'a'; c <= 'z'; c++ {
		l = append(l, string(c))
	}
	return grid{labels: append(l, lblEnd, lblDel), cols: 7} // 28 cells, 4 rows
}

func newPassGrid() grid {
	var l []string
	add := func(from, to byte) {
		for c := from; c <= to; c++ {
			l = append(l, string(rune(c)))
		}
	}
	add('a', 'z')
	add('A', 'Z')
	add('0', '9')
	add('!', '/') // the 32 punctuation characters, in ASCII order
	add(':', '@')
	add('[', '`')
	add('{', '~')
	return grid{labels: append(l, lblSpace, lblDone, lblDel, lblReset), cols: 14} // 98 cells, 7 rows
}

var (
	wordGrid = newWordGrid()
	passGrid = newPassGrid()
)

// randIntn returns a uniformly distributed number in [0, n), n <= 256, using
// rejection sampling so that there is no modulo bias.
func randIntn(rnd io.Reader, n int) int {
	if n <= 0 || n > 256 {
		panic("randIntn: range out of bounds")
	}
	limit := 256 - 256%n
	var b [1]byte
	for {
		if _, err := io.ReadFull(rnd, b[:]); err != nil {
			panic("random number generator failed: " + err.Error())
		}
		if int(b[0]) < limit {
			return int(b[0]) % n
		}
	}
}

// randPerm returns a uniformly random permutation of 0..n-1 (Fisher-Yates).
func randPerm(rnd io.Reader, n int) []int {
	p := make([]int, n)
	for i := range p {
		p[i] = i
	}
	for i := n - 1; i > 0; i-- {
		j := randIntn(rnd, i+1)
		p[i], p[j] = p[j], p[i]
	}
	return p
}
