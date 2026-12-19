// Package layout is what all candidates share: glyphs become lines of cells,
// and the program limits itself.
package layout

import (
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"runtime/debug"
	"runtime/metrics"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Glyph is in points, from the lower left corner of its page.
type Glyph struct {
	Page         int
	X0, X1, Y, H float64
	Text         string
	Hidden       bool // drawn invisibly, if the library tells
}

type Cell struct {
	Text   string
	X0, X1 float64
}

type Line struct {
	Page  int
	Y     float64
	Cells []Cell
}

type Result struct {
	Pages, Glyphs, Hidden, Unknown int
	Lines                          []Line
}

const maxGlyphs = 2_000_000

func Lines(glyphs []Glyph) []Line {
	glyphs = slices.DeleteFunc(slices.Clone(glyphs), func(g Glyph) bool { return g.Text == "" || g.Text < " " || g.Hidden })
	slices.SortStableFunc(glyphs, func(a, b Glyph) int { return cmp.Or(a.Page-b.Page, cmp.Compare(b.Y, a.Y)) })
	var out []Line
	for len(glyphs) > 0 {
		first, n := glyphs[0], 1
		for n < len(glyphs) && glyphs[n].Page == first.Page && math.Abs(glyphs[n].Y-first.Y) < 2 {
			n++
		}
		row := glyphs[:n]
		glyphs = glyphs[n:]
		slices.SortStableFunc(row, func(a, b Glyph) int { return cmp.Compare(a.X0, b.X0) })
		line := Line{Page: first.Page, Y: first.Y}
		var last *Glyph
		space := false
		for _, g := range row {
			if strings.TrimSpace(g.Text) == "" {
				space = true
				continue
			}
			gap := 0.0
			if last != nil {
				gap = g.X0 - last.X1
			}
			between := space || gap > 0.15*g.H
			space = false
			first := last == nil
			last = &g
			if first || gap > 0.9*g.H {
				line.Cells = append(line.Cells, Cell{g.Text, g.X0, g.X1})
				continue
			}
			c := &line.Cells[len(line.Cells)-1]
			if between {
				c.Text += " "
			}
			c.Text += g.Text
			c.X1 = g.X1
		}
		out = append(out, line)
	}
	return out
}

// Main reads a file from the standard input and ends the process if it needs
// too much memory. LIMIT_MB can change that.
func Main(extract func(data []byte) (pages int, glyphs []Glyph, err error)) {
	limit := uint64(256)
	if n, err := strconv.ParseUint(os.Getenv("LIMIT_MB"), 10, 64); err == nil {
		limit = n
	}
	debug.SetMaxStack(64 << 20)
	go func() {
		sample := []metrics.Sample{{Name: "/memory/classes/total:bytes"}, {Name: "/memory/classes/heap/released:bytes"}}
		for {
			metrics.Read(sample)
			if sample[0].Value.Uint64()-sample[1].Value.Uint64() > limit<<20 {
				fmt.Fprintln(os.Stderr, "limit: memory")
				os.Exit(3)
			}
			time.Sleep(2 * time.Millisecond)
		}
	}()
	data, err := io.ReadAll(io.LimitReader(os.Stdin, 20<<20))
	if err != nil {
		panic(err)
	}
	pages, glyphs, err := extract(data)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	if len(glyphs) > maxGlyphs {
		fmt.Fprintln(os.Stderr, "limit: glyphs")
		os.Exit(1)
	}
	r := Result{Pages: pages, Glyphs: len(glyphs)}
	for _, g := range glyphs {
		if g.Hidden {
			r.Hidden++
		}
		if g.Text == "" || strings.ContainsFunc(g.Text, func(c rune) bool { return c == 0xFFFD || c < 32 || c >= 0xE000 && c < 0xF900 }) {
			r.Unknown++
		}
	}
	r.Lines = Lines(glyphs)
	if err := json.NewEncoder(os.Stdout).Encode(r); err != nil {
		panic(err)
	}
}
