package pdftext

import (
	"bytes"
	"errors"
	"math"
	"strings"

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

const (
	maxForms     = 5000
	maxFormDepth = 8
)

var (
	errGlyphs = errors.New("too many letters")
	errForms  = errors.New("too many drawings")
)

// glyph is one letter at its position, in points.
type glyph struct {
	x0, x1, y, height float64
	text              string
}

// collector gathers the letters of one page after the other.
type collector struct {
	extractor *pdf.Extractor
	names     map[font.Instance]map[cid.CID]string
	glyphs    [4][]glyph // of the current page, by quarter turns to the left

	total, unknown, turned int
	forms, depth           int
}

// extract runs in the process of its own.
func extract(data []byte) answer {
	doc, err := pdf.NewReader(bytes.NewReader(data), int64(len(data)), nil)
	var locked *pdf.AuthenticationError
	if errors.As(err, &locked) {
		return answer{Problem: password}
	}
	if err != nil {
		return answer{Problem: damaged}
	}
	count, err := pagetree.NumPages(doc)
	switch {
	case err != nil || count <= 0:
		return answer{Problem: damaged}
	case count > maxPages:
		return answer{Problem: tooLong}
	}
	c := &collector{extractor: pdf.NewExtractor(doc), names: map[font.Instance]map[cid.CID]string{}}
	r := c.reader()
	check := checker{doc: doc, seen: map[pdf.Reference]bool{}, budget: maxContent}
	var a answer
	lines := 0
	for i := range int(count) {
		fail := func(detail string) answer { return answer{Problem: damaged, Detail: detail, Page: i + 1} }
		_, dict, err := pagetree.GetPage(doc, i)
		if err != nil {
			return fail(detailPage)
		}
		if detail := check.object(dict, 0); detail != "" {
			return fail(detail)
		}
		p, err := pdf.CursorAt(c.extractor, nil).Decode(dict, page.Decode)
		if err != nil {
			return fail(detailPage)
		}
		c.glyphs = [4][]glyph{}
		switch err := r.ProcessPage(p); {
		case errors.Is(err, errGlyphs), errors.Is(err, errForms):
			return answer{Problem: tooMuch}
		case err != nil:
			return fail(detailContent)
		}
		if p.MediaBox == nil {
			return fail(detailPage)
		}
		out := c.upright(p.MediaBox)
		a.Document.Pages = append(a.Document.Pages, out)
		lines += len(out.Lines)
	}
	a.Document.Turned = c.turned
	switch {
	case c.unknown > 0:
		return answer{Problem: unknown, Unknown: c.unknown, Glyphs: c.total}
	case lines == 0:
		return answer{Problem: noText}
	}
	return a
}

func (c *collector) reader() *reader.Reader {
	r := reader.New(c.extractor)
	r.Character = func(code font.Code) error { return c.character(r.State.GState, code) }
	// The library only tells about drawings. Their text would be missing
	// without any message.
	r.XObject = func(o graphics.XObject, ctm matrix.Matrix) error {
		f, ok := o.(*form.Form)
		if !ok {
			return nil
		}
		if c.forms++; c.forms > maxForms || c.depth >= maxFormDepth {
			return errForms
		}
		c.depth++
		defer func() { c.depth-- }()
		inner, resources := c.reader(), f.Res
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

func (c *collector) character(g *graphics.State, code font.Code) error {
	if c.total++; c.total > maxGlyphs {
		return errGlyphs
	}
	if g.TextRenderingMode == graphics.TextRenderingModeInvisible {
		return nil // for example the text that was recognized in a scan
	}
	text := code.Text
	if text == "" {
		names, ok := c.names[g.TextFont]
		if !ok { // finding no names takes long, too
			names = textextract.GlyphNameMapping(g.TextFont)
			c.names[g.TextFont] = names
		}
		text = names[code.CID]
	}
	if strings.TrimSpace(text) == "" && text != "" {
		text = " "
	}
	if text == "" || strings.ContainsFunc(text, unreadable) {
		c.unknown++
		return nil
	}
	m := g.TextRenderingMatrix()
	for turns := range c.glyphs {
		if m[0] > 0 && math.Abs(m[1]) < 0.01*m[0] {
			c.glyphs[turns] = append(c.glyphs[turns], glyph{x0: m[4], x1: m[4] + code.Width*m[0], y: m[5], height: math.Hypot(m[2], m[3]), text: text})
			return nil
		}
		m = m.Mul(quarter)
	}
	c.turned++ // at an angle
	return nil
}

// quarter turns a page to the right.
var quarter = matrix.Matrix{0, -1, 1, 0, 0, 0}

// upright turns the page so that most letters run from left to right, and
// counts the others.
func (c *collector) upright(box *pdf.Rectangle) Page {
	best := 0
	for turns, glyphs := range c.glyphs {
		if len(glyphs) > len(c.glyphs[best]) {
			best = turns
		}
	}
	for turns, glyphs := range c.glyphs {
		if turns != best {
			c.turned += len(glyphs)
		}
	}
	corner, other := matrix.Matrix{1, 0, 0, 1, box.LLx, box.LLy}, matrix.Matrix{1, 0, 0, 1, box.URx, box.URy}
	for range best {
		corner, other = corner.Mul(quarter), other.Mul(quarter)
	}
	left, low := min(corner[4], other[4]), min(corner[5], other[5])
	glyphs := c.glyphs[best]
	for i := range glyphs {
		glyphs[i].x0 -= left
		glyphs[i].x1 -= left
		glyphs[i].y -= low
	}
	return Page{Width: math.Abs(corner[4] - other[4]), Height: math.Abs(corner[5] - other[5]), Lines: layout(glyphs)}
}
