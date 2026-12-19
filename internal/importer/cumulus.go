package importer

import (
	"errors"
	"regexp"
	"slices"
	"strings"

	"github.com/pblumer/moolah/internal/money"
	"github.com/pblumer/moolah/internal/pdftext"
)

// Errors of PDF statements. They never quote the file.
var (
	ErrLayout = errors.New("the layout of this PDF file is not known")
	ErrTotals = errors.New("the rows of the PDF file do not add up to its totals")
)

// CumulusLayout names the bills of the Cumulus credit card of Migros Bank,
// which Viseca issues, as of December 2026.
const CumulusLayout = "migrosbank-cumulus"

const cumulusCurrency = "CHF"

// cumulusTitles are the words of the line above the rows.
var cumulusTitles = []string{"Datum", "Valuta", "Details", "Währung", "Betrag", "Betrag", "in", "CHF"}

var (
	shortDate   = regexp.MustCompile(`^\d{2}\.\d{2}\.\d{2}$`)
	billAmount  = regexp.MustCompile(`^\d{1,3}(?:['’]\d{3})*\.\d{2}$`)
	billOrder   = regexp.MustCompile(`^[A-Z]{3}$`)
	cardNumber  = regexp.MustCompile(`^\d{4} \d{2}XX XXXX (\d{4}) `)
	pageNumber  = regexp.MustCompile(`^Seite \d+/\d+( |$)`)
	billDate    = regexp.MustCompile(`(?:^| )Abrechnung vom (\d{2}\.\d{2}\.\d{4})$`)
	cumulusSums = []string{"Zwischensumme Total", "Übertrag Total", "Fälliger Mindestzahlungsbetrag"}
)

// billColumns has the left edges of the titles.
type billColumns struct{ date, value, details, currency, amount, total float64 }

// near allows for small differences between a title and what is below it.
const near = 3.0

// billLine is a line below the titles.
type billLine struct {
	date, value      string // as printed
	details          string
	currency, amount string // before conversion
	total            string // in francs; with a minus sign at the end for money to the card
	first            bool   // begins in the first column
}

func findColumns(l pdftext.Line) (c billColumns, ok bool) {
	var texts []string
	for _, w := range l.Words {
		texts = append(texts, w.Text)
	}
	if !slices.Equal(texts, cumulusTitles) {
		return c, false
	}
	x := func(i int) float64 { return l.Words[i].X0 }
	return billColumns{x(0), x(1), x(2), x(3), x(4), x(5)}, true
}

func (c billColumns) read(l pdftext.Line) (b billLine) {
	words := l.Words
	b.first = words[0].X0 < c.value-near
	last := func() pdftext.Word { return words[len(words)-1] }
	minus := ""
	if n := len(words); n > 1 && last().Text == "-" && words[n-2].X1 > c.total && billAmount.MatchString(words[n-2].Text) {
		minus, words = "-", words[:n-1]
	}
	if last().X1 > c.total && billAmount.MatchString(last().Text) {
		b.total, words = last().Text+minus, words[:len(words)-1]
	}
	// A minus sign of the amount before conversion says the same as the total.
	if n := len(words); n > 2 && last().Text == "-" && b.total != "" && billAmount.MatchString(words[n-2].Text) {
		words = words[:n-1]
	}
	if n := len(words); n > 1 && last().X1 > c.amount && last().X1 <= c.total && billAmount.MatchString(last().Text) &&
		billOrder.MatchString(words[n-2].Text) && words[n-2].X0 > c.currency-near {
		b.currency, b.amount, words = words[n-2].Text, last().Text, words[:n-2]
	}
	if len(words) > 0 && words[0].X0 < c.value-near && shortDate.MatchString(words[0].Text) {
		b.date, words = words[0].Text, words[1:]
	}
	if len(words) > 0 && words[0].X0 > c.value-near && words[0].X0 < c.details-near && shortDate.MatchString(words[0].Text) {
		b.value, words = words[0].Text, words[1:]
	}
	b.details = joinWords(words)
	return b
}

func joinWords(words []pdftext.Word) string {
	var texts []string
	for _, w := range words {
		texts = append(texts, w.Text)
	}
	return strings.Join(texts, " ")
}

// owed reads an amount of the bill as the change of the account: what a person
// owes is negative.
func owed(text string) (money.Amount, error) {
	a, err := amount(number(text, "."), cumulusCurrency)
	if err != nil {
		return a, ErrLayout
	}
	return a.Neg(), nil
}

// bill collects what stands on the pages.
type bill struct {
	Statement
	zero     money.Amount
	sum      money.Amount // of everything so far
	card     money.Amount // of the rows of the current card
	inCard   bool
	cards    []string // last digits
	current  *Row     // to which the next line can belong
	texts    []string // of the current row
	opening  bool
	finished bool
	total    money.Amount
}

// ParsePDF reads a statement with a known layout. Everything has to fit: each
// card to its total, and the balance of the last bill together with all rows
// to the total of this one. Otherwise something was not read or not understood,
// and the whole file is refused.
func ParsePDF(d pdftext.Document) (s Statement, err error) {
	zero, err := money.New(0, cumulusCurrency)
	if err != nil {
		return s, err
	}
	b := bill{Statement: Statement{Account: 1, Currency: cumulusCurrency}, zero: zero, sum: zero, card: zero}
	for _, p := range d.Pages {
		var c billColumns
		table := false
		for _, l := range p.Lines {
			text := joinWords(l.Words)
			if found, ok := findColumns(l); ok {
				if table || b.finished {
					return s, ErrLayout
				}
				c, table = found, true
				continue
			}
			if pageNumber.MatchString(text) {
				table = false
			}
			if !table {
				if m := billDate.FindStringSubmatch(text); m != nil && b.To == "" {
					b.To = parseDate(m[1], DayFirst)
				}
				continue
			}
			if err := b.add(c.read(l)); err != nil {
				return s, err
			}
		}
		b.endRow()
	}
	switch {
	case !b.finished || b.To == "":
		return s, ErrLayout
	case len(b.Rows) == 0:
		return s, ErrEmpty
	}
	b.Closing = &Balance{b.To, b.total}
	if len(b.cards) == 1 {
		b.AccountEnding = b.cards[0]
	}
	return b.Statement, nil
}

func (b *bill) add(l billLine) error {
	starts := func(text string) bool { return strings.HasPrefix(l.details, text) }
	if l.date == "" && l.value == "" && l.total == "" {
		switch {
		case l.first:
			b.endRow()
			if m := cardNumber.FindStringSubmatch(l.details); m != nil {
				if b.inCard || b.finished {
					// After a new page, the same card continues.
					if b.finished || b.cards[len(b.cards)-1] != m[1] {
						return ErrLayout
					}
					return nil
				}
				b.inCard, b.card, b.cards = true, b.zero, append(b.cards, m[1])
			}
		case b.current != nil && l.currency == "": // not the line with the exchange rate
			b.texts = append(b.texts, l.details)
		}
		return nil
	}
	b.endRow()
	if l.total == "" || b.finished && !starts("Fälliger Mindestzahlungsbetrag") {
		return ErrLayout
	}
	a, err := owed(l.total)
	if err != nil {
		return err
	}
	switch {
	case l.date != "" && l.value != "":
		return b.row(l, a)
	case l.value != "" && l.details == "Totalbetrag letzte Abrechnung" && !b.opening && len(b.Rows) == 0:
		day := parseDate(l.value, DayFirst)
		if day == "" {
			return ErrLayout
		}
		b.opening, b.Opening, b.sum = true, &Balance{day, a}, a
		return nil
	case l.date != "" || l.value != "":
		return ErrLayout
	case slices.Contains(cumulusSums, l.details):
		return nil
	case l.details == "Zwischensumme Karte", l.details == "Übertrag Karte":
		if !b.inCard || a != b.card {
			return ErrTotals
		}
		return nil
	case starts("Total Karte "):
		if !b.inCard || a != b.card {
			return ErrTotals
		}
		b.inCard = false
		return nil
	case l.details == "Total Rechnungsbetrag zu unseren Gunsten":
		if b.inCard || a != b.sum {
			return ErrTotals
		}
		b.finished, b.total = true, a
		return nil
	}
	return ErrLayout // an amount that nobody understands
}

// row begins a movement. Its day is the value date, because the bills are
// divided by it; the first date, mostly the day of the purchase, is kept in the
// text.
func (b *bill) row(l billLine, a money.Amount) (err error) {
	if len(b.Rows) == MaxRows {
		return ErrRows
	}
	r := Row{Position: len(b.Rows) + 1, Booked: parseDate(l.value, DayFirst), Amount: a}
	r.Value = r.Booked
	if r.Booked == "" || parseDate(l.date, DayFirst) == "" || l.details == "" {
		return ErrLayout
	}
	if a.Sign() == 0 {
		r.problem(ZeroAmount)
	}
	if l.amount != "" && l.currency != cumulusCurrency {
		o, err := amount(number(l.amount, "."), l.currency)
		switch {
		case err != nil || o.Sign() == 0:
			r.note(NoOriginal)
		case a.Sign() < 0:
			r.Original = o.Neg()
		default:
			r.Original = o
		}
	}
	if b.sum, err = b.sum.Add(a); err != nil {
		return ErrTotals
	}
	if b.inCard {
		if b.card, err = b.card.Add(a); err != nil {
			return ErrTotals
		}
		// The place follows the last comma.
		if i := strings.LastIndex(l.details, ", "); i > 0 {
			r.Counterparty = r.clean(l.details[:i])
		}
	}
	b.texts = []string{l.details}
	if l.date != l.value {
		b.texts = append(b.texts, l.date)
	}
	b.Rows = append(b.Rows, r)
	b.current = &b.Rows[len(b.Rows)-1]
	return nil
}

func (b *bill) endRow() {
	if b.current != nil {
		b.current.Text = b.current.clean(b.texts...)
		b.current = nil
	}
}
