package structure

import (
	"regexp"
	"strings"
	"unicode"
)

// maxPattern limits the characters of one masked value in the report.
const maxPattern = 60

// vocabulary holds the only words of a file that a report may show. They are
// common column titles and currency codes; names must never be added.
var vocabulary = set(`
	account amount balance booked booking card category closing code credit currency date debit description details
	end entry exchange fee fees from iban id information merchant no number of opening original payment period purchase
	rate reference sector start statement status text time to total trade transaction type until value

	abschluss am an anfangssaldo auftrag avisierungstext belastung belastungsdatum beschreibung betrag bewertungsdatum
	bezeichnung bis buchung buchungsdatum buchungsnr buchungstext datum der des einkaufsdatum einzelbetrag endsaldo
	fremdwährung gebühr gutschrift gutschriftsdatum haben in kategorie karte kartennummer konto kontonummer kurs label
	kartenabrechnung kreditkarte limite mitteilung nr nummer originalbetrag originalwährung rechnung rechnungsbetrag rechnungsdatum referenz saldo schlusssaldo seite soll status summe text total transaktion
	transaktionsdatum transaktionstyp typ übertrag valuta valutadatum verwendungszweck von währung wechselkurs wert zahlung zwischensumme zwischentotal

	compte crédit date débit description libellé monnaie montant solde valeur
	addebito accredito conto data descrizione importo moneta saldo valuta

	chf eur gbp usd`)

// codes are fixed values of ISO 20022, shown only in its code elements.
var codes = set(`CRDT DBIT BOOK PDNG INFO FUTR OPBD CLBD PRCD CLAV FWAV ITBD OPAV ITAV
	PMNT CAMT ACMT SECU FORX LDAS TRAD XTND RCDT ICDT RDDT IDDT CCRD MCRD CNTR RRCT IRCT DRFT MCOP MDOP
	DMCT XBCT ESCT AUTT STDO SALA POSD XBCW CWDL CDPT OTHR CHRG INTR FEES COMM NTAV RIMB TAXE PMDD BBDD UPDD
	SHAR OUR DEBT CRED true false`)

func set(words string) map[string]bool {
	m := map[string]bool{}
	for w := range strings.FieldsSeq(words) {
		m[w] = true
	}
	return m
}

// mask replaces a value by its pattern: a run of letters becomes x, every
// digit 9 and five or more digits 9… . A value that consists of nothing but
// known words stays readable. Nothing else of the value is kept, except
// punctuation that separates dates, numbers and parts of a text.
func mask(value string) string {
	value = strings.TrimSpace(value)
	if known(value) {
		return value
	}
	var b strings.Builder
	digits, letters, size := 0, false, 0
	put := func(s string) {
		if size++; size <= maxPattern {
			b.WriteString(s)
		}
	}
	endDigits := func() {
		if digits >= 5 {
			put("9…")
		} else {
			for range digits {
				put("9")
			}
		}
		digits = 0
	}
	for _, r := range value {
		if unicode.IsDigit(r) {
			digits++
			letters = false
			continue
		}
		endDigits()
		if unicode.IsLetter(r) || unicode.IsMark(r) {
			if !letters {
				put("x")
			}
			letters = true
			continue
		}
		letters = false
		switch {
		case strings.ContainsRune(".,:;'’-−+/()*\"|", r):
			put(string(r))
		case r == ' ':
			put(" ")
		case r == '\u00a0', r == '\u202f':
			put("<hard space>")
		case r == '\n', r == '\r':
			put("<line break>")
		default:
			put("?")
		}
	}
	endDigits()
	if size > maxPattern {
		b.WriteString(" (cut)")
	}
	return b.String()
}

// known reports whether a value has at least one word and no other content
// than words of the vocabulary and simple punctuation.
func known(value string) bool {
	if len(value) > 100 {
		return false
	}
	words := strings.FieldsFunc(value, func(r rune) bool { return strings.ContainsRune(" /-:.()", r) })
	for _, w := range words {
		if !vocabulary[strings.ToLower(w)] {
			return false
		}
	}
	return len(words) > 0
}

var dayMonth = regexp.MustCompile(`^(\d{1,2})[./-](\d{1,2})[./-](\d{4}|\d{2})$`)

// order says whether a date can only be day first or only month first. It
// looks at 13 and above and does not reveal the date.
func order(value string) string {
	m := dayMonth.FindStringSubmatch(strings.TrimSpace(value))
	switch {
	case m == nil:
		return ""
	case len(m[1]) == 2 && m[1] > "12":
		return "day first"
	case len(m[2]) == 2 && m[2] > "12":
		return "month first"
	}
	return ""
}
