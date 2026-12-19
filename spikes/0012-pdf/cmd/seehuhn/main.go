package main

import (
	"bytes"
	"errors"
	"math"
	"os"

	"example.invalid/spike-pdf/layout"
	"seehuhn.de/go/geom/matrix"
	"seehuhn.de/go/pdf"
	"seehuhn.de/go/pdf/font"
	"seehuhn.de/go/pdf/font/textextract"
	"seehuhn.de/go/pdf/graphics"
	"seehuhn.de/go/pdf/graphics/content"
	"seehuhn.de/go/pdf/graphics/form"
	"seehuhn.de/go/pdf/page"
	"seehuhn.de/go/pdf/pagetree"
	"seehuhn.de/go/pdf/reader"
	"seehuhn.de/go/postscript/cid"
)

var (
	errGlyphs = errors.New("too many glyphs")
	errForms  = errors.New("too many forms inside of each other, or altogether")
)

func main() {
	layout.Main(func(data []byte) (int, []layout.Glyph, error) {
		doc, err := pdf.NewReader(bytes.NewReader(data), int64(len(data)), nil)
		if err != nil {
			return 0, nil, err
		}
		pages, err := pagetree.NumPages(doc)
		if err != nil {
			return 0, nil, err
		}
		x := pdf.NewExtractor(doc)
		forms, depth := 0, 0
		names := map[font.Instance]map[cid.CID]string{}
		var out []layout.Glyph
		number := 0
		// The library only tells about forms. Their texts would silently be missing.
		var read func() *reader.Reader
		read = func() *reader.Reader {
			r := reader.New(x)
			r.Character = func(c font.Code) error {
				if len(out) >= 500_000 {
					return errGlyphs
				}
				g := r.State.GState
				text := c.Text
				if text == "" {
					if names[g.TextFont] == nil {
						names[g.TextFont] = textextract.GlyphNameMapping(g.TextFont)
					}
					text = names[g.TextFont][c.CID]
				}
				m := g.TextRenderingMatrix()
				out = append(out, layout.Glyph{Page: number, X0: m[4], X1: m[4] + c.Width*m[0], Y: m[5], H: math.Hypot(m[2], m[3]),
					Text: text, Hidden: g.TextRenderingMode == graphics.TextRenderingModeInvisible})
				return nil
			}
			r.XObject = func(o graphics.XObject, ctm matrix.Matrix) error {
				f, ok := o.(*form.Form)
				if !ok {
					return nil
				}
				if forms++; forms > 5000 || depth >= 8 {
					return errForms
				}
				depth++
				defer func() { depth-- }()
				inner := read()
				resources := f.Res
				if resources == nil {
					resources = r.State.Resources
				}
				inner.State = content.NewState(content.Form, resources)
				state := *r.State.GState
				inner.State.GState = &state
				if f.Matrix != (matrix.Matrix{}) {
					ctm = f.Matrix.Mul(ctm)
				}
				inner.State.GState.CTM = ctm
				return inner.ProcessIter(f.Content.NewIter())
			}
			return r
		}
		r := read()
		for number = 1; number <= min(int(pages), 200); number++ {
			_, dict, err := pagetree.GetPage(doc, number-1)
			if err != nil {
				return 0, nil, err
			}
			if os.Getenv("LENIENT") == "" {
				if err := check(doc, dict); err != nil {
					return 0, nil, err
				}
			}
			p, err := pdf.CursorAt(x, nil).Decode(dict, page.Decode)
			if err != nil {
				return 0, nil, err
			}
			if err := r.ProcessPage(p); err != nil {
				return 0, nil, err
			}
		}
		return int(pages), out, nil
	})
}
