package main

import (
	"context"
	"errors"
	"os"
	"time"

	"example.invalid/spike-pdf/layout"
	"github.com/klippa-app/go-pdfium/requests"
	"github.com/klippa-app/go-pdfium/webassembly"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/experimental"
)

func main() {
	layout.Main(func(data []byte) (int, []layout.Glyph, error) {
		config := wazero.NewRuntimeConfig()
		if os.Getenv("INTERPRET") != "" {
			config = wazero.NewRuntimeConfigInterpreter()
		}
		pool, err := webassembly.Init(webassembly.Config{Context: context.Background(), MinIdle: 0, MaxIdle: 1, MaxTotal: 1,
			FSConfig:      wazero.NewFSConfig(), // otherwise PDFium sees the whole disk
			RuntimeConfig: config.WithCoreFeatures(api.CoreFeaturesV2 | experimental.CoreFeaturesExceptionHandling).WithMemoryLimitPages(128 << 20 >> 16).WithCloseOnContextDone(true)})
		if err != nil {
			return 0, nil, err
		}
		p, err := pool.GetInstance(time.Minute)
		if err != nil {
			return 0, nil, err
		}
		doc, err := p.OpenDocument(&requests.OpenDocument{File: &data})
		if err != nil {
			return 0, nil, err
		}
		count, err := p.FPDF_GetPageCount(&requests.FPDF_GetPageCount{Document: doc.Document})
		if err != nil {
			return 0, nil, err
		}
		var out []layout.Glyph
		for n := range min(count.PageCount, 200) {
			loaded, err := p.FPDFText_LoadPage(&requests.FPDFText_LoadPage{Page: requests.Page{ByIndex: &requests.PageByIndex{Document: doc.Document, Index: n}}})
			if err != nil {
				return 0, nil, err
			}
			chars, err := p.FPDFText_CountChars(&requests.FPDFText_CountChars{TextPage: loaded.TextPage})
			if err != nil {
				return 0, nil, err
			}
			if len(out)+chars.Count > 2_000_000 {
				return 0, nil, errors.New("too many glyphs")
			}
			for i := range chars.Count {
				letter, err1 := p.FPDFText_GetUnicode(&requests.FPDFText_GetUnicode{TextPage: loaded.TextPage, Index: i})
				origin, err2 := p.FPDFText_GetCharOrigin(&requests.FPDFText_GetCharOrigin{TextPage: loaded.TextPage, Index: i})
				box, err3 := p.FPDFText_GetLooseCharBox(&requests.FPDFText_GetLooseCharBox{TextPage: loaded.TextPage, Index: i})
				if err := errors.Join(err1, err2, err3); err != nil {
					return 0, nil, err
				}
				out = append(out, layout.Glyph{Page: n + 1, X0: float64(box.Rect.Left), X1: float64(box.Rect.Right), Y: origin.Y, H: float64(box.Rect.Top - box.Rect.Bottom), Text: string(rune(letter.Unicode))})
			}
		}
		return count.PageCount, out, nil
	})
}
