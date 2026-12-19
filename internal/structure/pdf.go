package structure

import (
	"fmt"
	"math"
	"strings"

	"github.com/pblumer/moolah/internal/pdftext"
)

// Pages whose lines are shown one by one.
const (
	firstPages = 6
	lastPages  = 3
)

func describePDF(b *strings.Builder, d pdftext.Document) {
	fmt.Fprintf(b, "Format: PDF\nPages: %d\nLetters in other directions, left out: %d\n", len(d.Pages), d.Turned)
	dates := &counter{}
	for _, p := range d.Pages {
		for _, l := range p.Lines {
			for _, c := range l.Cells() {
				if o := order(c.Text); o != "" {
					dates.add(o)
				}
			}
		}
	}
	if len(dates.names) > 0 {
		fmt.Fprintf(b, "Dates: %s\n", dates)
	}
	b.WriteString(`
Positions are in points: the height of a line from the lower edge, then for
each cell its left and right edge. The right edge is missing where it would
tell the length of a text, the left edge where it would tell the number of
digits.
`)
	for i, p := range d.Pages {
		fmt.Fprintf(b, "\nPage %d: %.0f x %.0f, %d lines\n", i+1, p.Width, p.Height, len(p.Lines))
		if i >= firstPages && i < len(d.Pages)-lastPages {
			b.WriteString("  not shown\n")
			continue
		}
		for _, l := range p.Lines {
			fmt.Fprintf(b, "  %.1f:", l.Y)
			for _, c := range l.Cells() {
				pattern := mask(c.Text)
				fmt.Fprintf(b, " %s [%s]", edges(c, pattern), pattern)
			}
			b.WriteString("\n")
		}
	}
}

// edges leaves out what the pattern hides: somebody who knows the font could
// otherwise compare the width of a name with a guess.
func edges(c pdftext.Cell, pattern string) string {
	left, right := fmt.Sprintf("%.0f", math.Round(c.X0)), fmt.Sprintf("%.0f", math.Round(c.X1))
	switch {
	case known(strings.TrimSpace(c.Text)):
	case strings.ContainsAny(pattern, "x?") || strings.HasSuffix(pattern, "(cut)"):
		right = ""
	case strings.Contains(pattern, "…"):
		left = ""
	}
	return left + "-" + right
}
