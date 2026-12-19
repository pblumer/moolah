package pdftext

import (
	"compress/zlib"
	"io"

	"seehuhn.de/go/pdf"
)

// Details of damage. They are fixed words, so they reveal nothing.
const (
	detailPage    = "the page cannot be read"
	detailContent = "its content cannot be read"
	detailMissing = "a part is missing"
	detailStream  = "a compressed part is damaged"
	detailComplex = "it has too many parts"
)

var details = []string{detailPage, detailContent, detailMissing, detailStream, detailComplex}

const (
	maxContent = 64 << 20 // bytes of all parts after unpacking
	maxObjects = 20_000
	maxDepth   = 50
)

// checker finds what is missing or damaged among the parts that pages need.
// The library itself leaves out such parts without telling.
type checker struct {
	doc    *pdf.Reader
	seen   map[pdf.Reference]bool
	budget int64
}

// unneeded parts lead to other pages or are not drawn by the content.
var unneeded = map[pdf.Name]bool{"Parent": true, "Annots": true, "StructParents": true, "B": true, "Metadata": true, "PieceInfo": true}

// object returns an empty text if nothing is wrong.
func (c *checker) object(o pdf.Object, depth int) string {
	if depth > maxDepth {
		return detailComplex
	}
	switch o := o.(type) {
	case pdf.Reference:
		if c.seen[o] {
			return ""
		}
		if c.seen[o] = true; len(c.seen) > maxObjects {
			return detailComplex
		}
		value, err := c.doc.Get(o, true)
		if err != nil || value == nil {
			return detailMissing
		}
		return c.object(value, depth+1)
	case pdf.Array:
		for _, v := range o {
			if detail := c.object(v, depth+1); detail != "" {
				return detail
			}
		}
	case pdf.Dict:
		for k, v := range o {
			if unneeded[k] {
				continue
			}
			if detail := c.object(v, depth+1); detail != "" {
				return detail
			}
		}
	case *pdf.Stream:
		if detail := c.object(o.Dict, depth+1); detail != "" {
			return detail
		}
		if o.Dict["Subtype"] == pdf.Name("Image") {
			return ""
		}
		n, err := c.unpack(o)
		if err != nil {
			return detailStream
		}
		if c.budget -= n; c.budget <= 0 {
			return detailComplex
		}
	}
	return ""
}

func (c *checker) unpack(s *pdf.Stream) (int64, error) {
	filter := s.Dict["Filter"]
	if list, ok := filter.(pdf.Array); ok && len(list) == 1 {
		filter = list[0]
	}
	if filter == pdf.Name("FlateDecode") {
		// The library ignores a wrong checksum.
		raw, err := pdf.RawStreamReader(c.doc, s)
		if err != nil {
			return 0, err
		}
		defer func() { _ = raw.Close() }()
		z, err := zlib.NewReader(raw)
		if err != nil {
			return 0, err
		}
		return io.Copy(io.Discard, io.LimitReader(z, c.budget))
	}
	r, err := pdf.DecodeStream(c.doc, nil, s)
	if err != nil {
		return 0, err
	}
	defer func() { _ = r.Close() }()
	return io.Copy(io.Discard, io.LimitReader(r, c.budget))
}
