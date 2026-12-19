package main

import (
	"compress/zlib"
	"errors"
	"fmt"
	"io"

	"seehuhn.de/go/pdf"
)

var errDamaged = errors.New("damaged")

// check refuses a file if something that a page needs is missing or damaged.
// The library itself leaves out what it cannot read, without telling.
func check(doc *pdf.Reader, root pdf.Dict) error {
	seen := map[pdf.Reference]bool{}
	budget := int64(64 << 20)
	var visit func(o pdf.Object, depth int) error
	visit = func(o pdf.Object, depth int) error {
		if depth > 50 {
			return fmt.Errorf("%w: too deep", errDamaged)
		}
		switch o := o.(type) {
		case pdf.Reference:
			if seen[o] {
				return nil
			}
			if seen[o] = true; len(seen) > 20_000 {
				return fmt.Errorf("%w: too many objects", errDamaged)
			}
			value, err := doc.Get(o, true)
			if err != nil || value == nil {
				return fmt.Errorf("%w: object %v: %v", errDamaged, o, err)
			}
			return visit(value, depth+1)
		case pdf.Array:
			for _, v := range o {
				if err := visit(v, depth+1); err != nil {
					return err
				}
			}
		case pdf.Dict:
			for k, v := range o {
				// Neither other pages nor what does not draw
				if k == "Parent" || k == "Annots" || k == "StructParents" || k == "B" || k == "Metadata" || k == "PieceInfo" {
					continue
				}
				if err := visit(v, depth+1); err != nil {
					return err
				}
			}
		case *pdf.Stream:
			if err := visit(o.Dict, depth+1); err != nil {
				return err
			}
			if o.Dict["Subtype"] == pdf.Name("Image") {
				return nil
			}
			n, err := readAll(doc, o, budget)
			if budget -= n; err != nil || budget <= 0 {
				return fmt.Errorf("%w: stream: %v", errDamaged, err)
			}
		}
		return nil
	}
	return visit(root, 0)
}

func readAll(doc *pdf.Reader, s *pdf.Stream, limit int64) (int64, error) {
	if s.Dict["Filter"] == pdf.Name("FlateDecode") {
		// The library ignores the checksum.
		raw, err := pdf.RawStreamReader(doc, s)
		if err != nil {
			return 0, err
		}
		z, err := zlib.NewReader(raw)
		if err != nil {
			return 0, err
		}
		return io.Copy(io.Discard, io.LimitReader(z, limit))
	}
	r, err := pdf.DecodeStream(doc, nil, s)
	if err != nil {
		return 0, err
	}
	defer r.Close()
	return io.Copy(io.Discard, io.LimitReader(r, limit))
}
