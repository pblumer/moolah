package importer

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/pblumer/moolah/internal/pdftext"
)

func TestMain(m *testing.M) {
	pdftext.RunIfAsked()
	os.Exit(m.Run())
}

func cumulus(t *testing.T) pdftext.Document {
	t.Helper()
	file, err := os.ReadFile(filepath.Join(fixtures, "cumulus.pdf"))
	if err != nil {
		t.Fatal(err)
	}
	d, err := pdftext.Read(t.Context(), file)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// TestCumulus compares with values that testdata/statements/cumulus.py writes
// without using code of the program.
func TestCumulus(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(fixtures, "cumulus.json"))
	if err != nil {
		t.Fatal(err)
	}
	var want expectation
	if err := json.Unmarshal(data, &want); err != nil {
		t.Fatal(err)
	}
	s, err := ParsePDF(cumulus(t))
	if err != nil {
		t.Fatal(err)
	}
	if s.Currency != "CHF" || s.AccountEnding != "1234" || s.To != "2026-02-14" || s.Account != 1 || len(s.Problems) > 0 ||
		s.Opening == nil || s.Opening.Date != "2026-01-14" || show(s.Opening.Amount) != want.Opening ||
		s.Closing == nil || s.Closing.Date != "2026-02-14" || show(s.Closing.Amount) != want.Closing {
		t.Errorf("%+v", s)
	}
	if len(s.Rows) != len(want.Rows) {
		t.Fatalf("%d rows, want %d", len(s.Rows), len(want.Rows))
	}
	for i, w := range want.Rows {
		r, original := s.Rows[i], ""
		if r.Original.Currency() != "" {
			original = show(r.Original) + " " + r.Original.Currency()
		}
		got := []string{r.Booked, r.Value, show(r.Amount), r.Counterparty, r.Text, original}
		if !slices.Equal(got, []string{w.Booked, w.Booked, w.Amount, w.Counterparty, w.Text, w.Original}) || r.Position != i+1 || len(r.Problems)+len(r.Notes) > 0 {
			t.Errorf("row %d: %q %v %v, want %+v", i+1, got, r.Problems, r.Notes, w)
		}
	}
}

// TestCumulusRefused changes one thing at a time. Nothing may be read then.
func TestCumulusRefused(t *testing.T) {
	// at finds the line that starts with the text.
	at := func(d pdftext.Document, page int, text string) *pdftext.Line {
		for i, l := range d.Pages[page].Lines {
			if strings.HasPrefix(joinWords(l.Words), text) {
				return &d.Pages[page].Lines[i]
			}
		}
		t.Fatalf("no line %q", text)
		return nil
	}
	without := func(page int, text string) func(pdftext.Document) {
		return func(d pdftext.Document) {
			l := at(d, page, text)
			d.Pages[page].Lines = slices.DeleteFunc(d.Pages[page].Lines, func(o pdftext.Line) bool { return o.Y == l.Y })
		}
	}
	last := func(page int, text, amount string) func(pdftext.Document) {
		return func(d pdftext.Document) { w := at(d, page, text).Words; w[len(w)-1].Text = amount }
	}
	word := func(page int, text string, n int, to string) func(pdftext.Document) {
		return func(d pdftext.Document) { at(d, page, text).Words[n].Text = to }
	}
	// The same line once more
	again := func(page int, text string) func(pdftext.Document) {
		return func(d pdftext.Document) {
			l := *at(d, page, text)
			l.Y -= 5
			i := slices.IndexFunc(d.Pages[page].Lines, func(o pdftext.Line) bool { return o.Y == l.Y+5 })
			d.Pages[page].Lines = slices.Insert(d.Pages[page].Lines, i+1, l)
		}
	}
	for name, c := range map[string]struct {
		change func(pdftext.Document)
		want   error
	}{
		"missing purchase":       {without(0, "16.01.26 17.01.26 Muster"), ErrTotals},
		"purchase twice":         {again(0, "16.01.26 17.01.26 Muster"), ErrTotals},
		"other amount":           {last(1, "25.01.26", "1'234.06"), ErrTotals},
		"missing payment":        {without(0, "17.01.26 16.01.26"), ErrTotals},
		"missing old balance":    {without(0, "14.01.26 Totalbetrag"), ErrTotals},
		"old balance twice":      {again(0, "14.01.26 Totalbetrag"), ErrLayout},
		"other card total":       {last(1, "Total Karte", "1.00"), ErrTotals},
		"other subtotal":         {last(0, "Zwischensumme Karte", "1.00"), ErrTotals},
		"other amount carried":   {last(1, "Übertrag Karte", "1.00"), ErrTotals},
		"missing card total":     {without(1, "Total Karte"), ErrTotals},
		"card total twice":       {again(1, "Total Karte"), ErrTotals},
		"other total":            {last(1, "Total Rechnungsbetrag", "1.00"), ErrTotals},
		"missing total":          {without(1, "Total Rechnungsbetrag"), ErrLayout},
		"total twice":            {again(1, "Total Rechnungsbetrag"), ErrLayout},
		"credit without sign":    {func(d pdftext.Document) { l := at(d, 1, "28.01.26"); l.Words = l.Words[:len(l.Words)-1] }, ErrTotals},
		"unknown total":          {word(1, "Total Rechnungsbetrag", 1, "Guthaben"), ErrLayout},
		"unknown amount":         {word(0, "Zwischensumme Karte", 1, "Gebühr"), ErrLayout},
		"other titles":           {word(0, "Datum", 0, "Date"), ErrTotals},
		"titles twice":           {again(0, "Datum"), ErrLayout},
		"no date of the bill":    {word(0, "Abrechnung vom", 0, "Rechnung"), ErrLayout},
		"impossible date":        {word(1, "25.01.26", 0, "31.02.26"), ErrLayout},
		"impossible value date":  {word(1, "25.01.26", 1, "31.02.26"), ErrLayout},
		"only one date":          {func(d pdftext.Document) { l := at(d, 1, "25.01.26"); l.Words = l.Words[1:] }, ErrLayout},
		"purchase without total": {func(d pdftext.Document) { l := at(d, 1, "25.01.26"); l.Words = l.Words[:len(l.Words)-1] }, ErrLayout},
		"other card in between":  {word(1, "9999", 3, "9876"), ErrLayout},
		"missing page":           {func(d pdftext.Document) { d.Pages[1].Lines = nil }, ErrLayout},
		"nothing":                {func(d pdftext.Document) { clear(d.Pages) }, ErrLayout},
	} {
		t.Run(name, func(t *testing.T) {
			d := cumulus(t)
			c.change(d)
			if s, err := ParsePDF(d); !errors.Is(err, c.want) || len(s.Rows) > 0 {
				t.Errorf("%v, %d rows", err, len(s.Rows))
			}
		})
	}
}

// TestCumulusSecondCard adds the rows of another card.
func TestCumulusSecondCard(t *testing.T) {
	d := cumulus(t)
	lines := d.Pages[1].Lines
	i := slices.IndexFunc(lines, func(l pdftext.Line) bool { return strings.HasPrefix(joinWords(l.Words), "Total Rechnungsbetrag") })
	line := func(words ...pdftext.Word) pdftext.Line { return pdftext.Line{Words: words} }
	name := line(pdftext.Word{Text: "8888", X0: 67}, pdftext.Word{Text: "88XX", X0: 80}, pdftext.Word{Text: "XXXX", X0: 90}, pdftext.Word{Text: "5678", X0: 110}, pdftext.Word{Text: "Alex", X0: 130})
	amount := func(text string) []pdftext.Word {
		return []pdftext.Word{{Text: text, X0: 550, X1: 571}, {Text: "-", X0: 574, X1: 577}}
	}
	row := line(append([]pdftext.Word{{Text: "01.02.26", X0: 67}, {Text: "02.02.26", X0: 101}, {Text: "Shop", X0: 135},
		{Text: "USD", X0: 405, X1: 420}, {Text: "2.00", X0: 499, X1: 514}, {Text: "-", X0: 516, X1: 519}}, amount("1.80")...)...)
	total := line(append([]pdftext.Word{{Text: "Total", X0: 135}, {Text: "Karte", X0: 150}, {Text: "Cumulus", X0: 170}}, amount("1.80")...)...)
	sum := lines[i].Words
	sum[len(sum)-1].Text = "1'381.10" // 1'382.90 - 1.80
	d.Pages[1].Lines = slices.Insert(lines, i, name, row, total)
	s, err := ParsePDF(d)
	if err != nil {
		t.Fatal(err)
	}
	r := s.Rows[len(s.Rows)-1]
	if s.AccountEnding != "" || len(s.Rows) != 9 || show(r.Amount) != "1.80" || show(r.Original) != "2.00" || r.Text != "Shop, 01.02.26" {
		t.Errorf("%q %+v", s.AccountEnding, r)
	}
}

// TestCumulusFooter checks that the end of a page does not belong to the last row.
func TestCumulusFooter(t *testing.T) {
	d := cumulus(t)
	d.Pages[0].Lines = slices.DeleteFunc(d.Pages[0].Lines, func(l pdftext.Line) bool { return strings.HasPrefix(joinWords(l.Words), "Zwischensumme") })
	s, err := ParsePDF(d)
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Rows[4].Text; got != "Librairie Exemple, Lyon FR, 20.01.26, Bücher" {
		t.Error(got)
	}
}
