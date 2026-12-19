package pdftext

import (
	"cmp"
	"math"
	"slices"
)

const (
	sameLine = 2.0  // points between letters of one line
	wordGap  = 0.15 // of the height of a letter
	cellGap  = 0.9
)

// layout turns the letters of a page into lines from top to bottom and cells
// from left to right.
func layout(glyphs []glyph) []Line {
	slices.SortStableFunc(glyphs, func(a, b glyph) int { return cmp.Compare(b.y, a.y) })
	var out []Line
	for len(glyphs) > 0 {
		n := 1
		for n < len(glyphs) && math.Abs(glyphs[n].y-glyphs[0].y) < sameLine {
			n++
		}
		if cells := split(glyphs[:n]); len(cells) > 0 {
			out = append(out, Line{Y: glyphs[0].y, Cells: cells})
		}
		glyphs = glyphs[n:]
	}
	return out
}

func split(row []glyph) []Cell {
	slices.SortStableFunc(row, func(a, b glyph) int { return cmp.Compare(a.x0, b.x0) })
	var cells []Cell
	space := false
	for _, g := range row {
		if g.text == " " {
			space = true
			continue
		}
		last := len(cells) - 1
		if last < 0 || g.x0-cells[last].X1 > cellGap*g.height {
			cells = append(cells, Cell{g.text, g.x0, g.x1})
		} else {
			if space || g.x0-cells[last].X1 > wordGap*g.height {
				cells[last].Text += " "
			}
			cells[last].Text += g.text
			cells[last].X1 = g.x1
		}
		space = false
	}
	return cells
}
