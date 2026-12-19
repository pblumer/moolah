package structure

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/pblumer/moolah/internal/pdftext"
)

func TestMain(m *testing.M) {
	pdftext.RunIfAsked()
	os.Exit(m.Run())
}

func TestPDF(t *testing.T) {
	data, err := os.ReadFile("../../testdata/pdf/browser.pdf")
	if err != nil {
		t.Fatal(err)
	}
	report, err := Describe(t.Context(), strings.NewReader(string(data)))
	if err != nil {
		t.Fatal(err)
	}
	contains(t, report, "Format: PDF\n", "Page 1: 595 x 842, ", "Dates: [day first]", " [Datum] ", " [Betrag CHF]\n", " [99.99.9999] ", "- [x x, x] ", "[x 9.99] ")
	for _, s := range []string{"Café", "Zürichsee", "Markt", "Fiktiva", "02.11.2026", "13.17", "20.47"} {
		if strings.Contains(report, s) {
			t.Errorf("the report contains %q", s)
		}
	}
	data, err = os.ReadFile("../../testdata/pdf/scan.pdf")
	if err != nil {
		t.Fatal(err)
	}
	if report, err := Describe(t.Context(), strings.NewReader(string(data))); !errors.Is(err, pdftext.ErrNoText) || report != "" {
		t.Errorf("%q %v", report, err)
	}
}

// TestPDFSecrets puts secret values at many places of a document.
func TestPDFSecrets(t *testing.T) {
	var d pdftext.Document
	for range firstPages + lastPages + 2 {
		var p pdftext.Page
		for _, s := range secrets {
			p.Lines = append(p.Lines, pdftext.Line{Words: []pdftext.Word{{Text: s}, {Text: "Datum " + s, X0: 1}, {Text: s + "-" + s, X0: 2}}})
		}
		d.Pages = append(d.Pages, p)
	}
	var b strings.Builder
	describePDF(&b, d)
	noSecrets(t, b.String())
	if n := strings.Count(b.String(), "not shown"); n != 2 {
		t.Errorf("%d pages are not shown", n)
	}
}

// TestEdges checks that the width of a text does not appear.
func TestEdges(t *testing.T) {
	for text, want := range map[string]string{
		"Anna Müller": "50-", "Datum": "50-91", "17.03.2026": "50-91", "1'234.55": "50-91", "1234567.55": "-91",
		"RF18": "50-", "CHF 20.00": "50-", "20.00 €": "50-", "Ⅻ": "50-", strings.Repeat("1.", 60): "50-",
	} {
		if got := edges(pdftext.Cell{Text: text, X0: 50.2, X1: 90.7}, mask(text)); got != want {
			t.Errorf("%s: %s, want %s", text, got, want)
		}
	}
}
