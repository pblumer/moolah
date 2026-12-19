package main

import (
	"bytes"

	"example.invalid/spike-pdf/layout"
	"github.com/ledongthuc/pdf"
)

func main() {
	layout.Main(func(data []byte) (int, []layout.Glyph, error) {
		r, err := pdf.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return 0, nil, err
		}
		var out []layout.Glyph
		for n := 1; n <= min(r.NumPage(), 200); n++ {
			for _, t := range r.Page(n).Content().Text {
				out = append(out, layout.Glyph{Page: n, X0: t.X, X1: t.X + t.W, Y: t.Y, H: t.FontSize, Text: t.S})
			}
		}
		return r.NumPage(), out, nil
	})
}
