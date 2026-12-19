package importer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/pblumer/moolah/internal/money"
)

const fixtures = "../../testdata/statements"

type expectation struct {
	Opening, Closing string
	AccountEnding    string `json:"account_ending"`
	Ignored          []int
	Profile          *Profile
	Rows             []struct {
		Booked, Value, Amount, Counterparty, Text, Original string
		BankReference                                       string `json:"bank_reference"`
	}
}

func show(a money.Amount) string {
	if a.Currency() == "" {
		return ""
	}
	return a.Decimal()
}

// TestFixtures compares with values that testdata/statements/generate.py
// writes without using code of the program.
func TestFixtures(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(fixtures, "expected.json"))
	if err != nil {
		t.Fatal(err)
	}
	var all map[string]expectation
	if err := json.Unmarshal(data, &all); err != nil {
		t.Fatal(err)
	}
	if len(all) != 9 {
		t.Fatalf("%d fixtures", len(all))
	}
	for name, want := range all {
		t.Run(name, func(t *testing.T) {
			file, err := os.ReadFile(filepath.Join(fixtures, name))
			if err != nil {
				t.Fatal(err)
			}
			var s Statement
			if want.Profile == nil {
				list, err := ParseCAMT(t.Context(), file)
				if err != nil || len(list) != 1 {
					t.Fatal(len(list), err)
				}
				if s = list[0]; s.From != "2026-01-01" || s.To != "2026-01-31" {
					t.Error("period", s.From, s.To)
				}
			} else if s, _, err = ParseCSV(t.Context(), file, *want.Profile); err != nil {
				t.Fatal(err)
			}
			if len(s.Problems) > 0 || s.Currency != "CHF" || s.AccountEnding != want.AccountEnding || !slices.Equal(s.Ignored, want.Ignored) {
				t.Errorf("statement %+v", s)
			}
			if (s.Opening != nil) != (want.Opening != "") || s.Opening != nil && (show(s.Opening.Amount) != want.Opening || show(s.Closing.Amount) != want.Closing) {
				t.Errorf("balances %v %v, want %s %s", s.Opening, s.Closing, want.Opening, want.Closing)
			}
			if len(s.Rows) != len(want.Rows) {
				t.Fatalf("%d rows, want %d", len(s.Rows), len(want.Rows))
			}
			for i, w := range want.Rows {
				r := s.Rows[i]
				original := ""
				if r.Original.Currency() != "" {
					original = show(r.Original) + " " + r.Original.Currency()
				}
				got := []string{r.Booked, r.Value, show(r.Amount), r.Counterparty, r.Text, original, r.BankReference}
				if !slices.Equal(got, []string{w.Booked, w.Value, w.Amount, w.Counterparty, w.Text, w.Original, w.BankReference}) || len(r.Problems)+len(r.Notes) > 0 {
					t.Errorf("row %d: %q %v %v, want %+v", i+1, got, r.Problems, r.Notes, w)
				}
			}
		})
	}
}

func camt(content string) string {
	return `<Document xmlns="` + isoPrefix + `camt.053.001.08"><BkToCstmrStmt><Stmt>` + content + `</Stmt></BkToCstmrStmt></Document>`
}

const (
	booked = `<Sts><Cd>BOOK</Cd></Sts><BookgDt><Dt>2026-01-05</Dt></BookgDt>`
	ten    = `<Amt Ccy="CHF">10.00</Amt><CdtDbtInd>DBIT</CdtDbtInd>`
)

func TestEntries(t *testing.T) {
	part := func(amount string) string {
		return `<TxDtls><Amt Ccy="CHF">` + amount + `</Amt><CdtDbtInd>DBIT</CdtDbtInd></TxDtls>`
	}
	for name, c := range map[string]struct {
		entry           string
		amounts         string
		problems, notes []Code
	}{
		"good":              {ten + booked, "-10.00", nil, nil},
		"more zeros":        {`<Amt Ccy="CHF">10.00000</Amt><CdtDbtInd>CRDT</CdtDbtInd>` + booked, "10.00", nil, nil},
		"no amount":         {`<CdtDbtInd>DBIT</CdtDbtInd>` + booked, "", []Code{NoAmount}, nil},
		"empty amount":      {`<Amt Ccy="CHF"/><CdtDbtInd>DBIT</CdtDbtInd>` + booked, "", []Code{NoAmount}, nil},
		"too precise":       {`<Amt Ccy="CHF">10.001</Amt><CdtDbtInd>DBIT</CdtDbtInd>` + booked, "", []Code{BadAmount}, nil},
		"signed":            {`<Amt Ccy="CHF">-10</Amt><CdtDbtInd>DBIT</CdtDbtInd>` + booked, "", []Code{BadAmount}, nil},
		"huge":              {`<Amt Ccy="CHF">99999999999999999999</Amt><CdtDbtInd>DBIT</CdtDbtInd>` + booked, "", []Code{BadAmount}, nil},
		"zero":              {`<Amt Ccy="CHF">0</Amt><CdtDbtInd>DBIT</CdtDbtInd>` + booked, "0.00", []Code{ZeroAmount}, nil},
		"no direction":      {`<Amt Ccy="CHF">10</Amt>` + booked, "", []Code{BadDirection}, nil},
		"unknown currency":  {`<Amt Ccy="XXX">10</Amt><CdtDbtInd>DBIT</CdtDbtInd>` + booked, "", []Code{UnknownMoney}, nil},
		"other currency":    {`<Amt Ccy="EUR">10</Amt><CdtDbtInd>DBIT</CdtDbtInd>` + booked, "-10.00", []Code{OtherCurrency}, nil},
		"pending":           {ten + `<Sts><Cd>PDNG</Cd></Sts>`, "-10.00", []Code{NotBooked}, nil},
		"no date":           {ten + `<Sts>BOOK</Sts>`, "-10.00", []Code{NoDate}, nil},
		"impossible date":   {ten + `<Sts>BOOK</Sts><BookgDt><Dt>2026-02-30</Dt></BookgDt>`, "-10.00", []Code{BadDate}, nil},
		"parts add up":      {ten + booked + `<NtryDtls>` + part("4.00") + part("6.00") + `</NtryDtls>`, "-4.00 -6.00", nil, nil},
		"parts do not":      {ten + booked + `<NtryDtls>` + part("4.00") + part("5.00") + `</NtryDtls>`, "-10.00", nil, []Code{DetailsDropped}},
		"parts of nothing":  {ten + booked + `<NtryDtls><TxDtls/><TxDtls/></NtryDtls>`, "-10.00", nil, []Code{DetailsDropped}},
		"foreign namespace": {ten + booked + `<x:Amt xmlns:x="urn:x" Ccy="CHF">99</x:Amt>`, "-10.00", nil, nil},
		"bad original":      {ten + booked + `<AmtDtls><InstdAmt><Amt Ccy="EUR">?</Amt></InstdAmt></AmtDtls>`, "-10.00", nil, []Code{NoOriginal}},
	} {
		list, err := ParseCAMT(t.Context(), []byte(camt(`<Acct><Ccy>CHF</Ccy></Acct><Ntry>`+c.entry+`</Ntry>`)))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		var amounts []string
		for _, r := range list[0].Rows {
			amounts = append(amounts, show(r.Amount))
			if !slices.Equal(r.Problems, c.problems) || !slices.Equal(r.Notes, c.notes) {
				t.Errorf("%s: %v %v", name, r.Problems, r.Notes)
			}
		}
		if got := strings.Join(amounts, " "); got != c.amounts {
			t.Errorf("%s: %q, want %q", name, got, c.amounts)
		}
	}
}

// TestReversal: money comes back, but the other side stays the payee.
func TestReversal(t *testing.T) {
	parties := `<NtryDtls><TxDtls><RltdPties><Dbtr><Pty><Nm>Ich</Nm></Pty></Dbtr><Cdtr><Pty><Nm>Laden` + "\u202e\n" + `Muster</Nm></Pty></Cdtr></RltdPties></TxDtls></NtryDtls>`
	list, err := ParseCAMT(t.Context(), []byte(camt(`<Ntry><Amt Ccy="CHF">10</Amt><CdtDbtInd>CRDT</CdtDbtInd><RvslInd>true</RvslInd>`+booked+parties+`</Ntry>`)))
	if err != nil {
		t.Fatal(err)
	}
	if r := list[0].Rows[0]; !r.Reversal || show(r.Amount) != "10.00" || r.Counterparty != "Laden Muster" {
		t.Errorf("%+v", r)
	}
}

func TestStatementBalances(t *testing.T) {
	balance := func(kind, amount string) string {
		return `<Bal><Tp><CdOrPrtry><Cd>` + kind + `</Cd></CdOrPrtry></Tp><Amt Ccy="CHF">` + amount + `</Amt><CdtDbtInd>CRDT</CdtDbtInd></Bal>`
	}
	entry := `<Ntry>` + ten + booked + `</Ntry>`
	pending := `<Ntry>` + ten + `<Sts><Cd>PDNG</Cd></Sts></Ntry>`
	for name, c := range map[string]struct {
		content string
		want    []Code
	}{
		"fits":            {balance("OPBD", "100") + entry + pending + balance("CLBD", "90"), nil},
		"previous":        {balance("PRCD", "100") + entry + balance("CLBD", "90"), nil},
		"differs":         {balance("OPBD", "100") + entry + balance("CLBD", "100"), []Code{BalanceDiffers}},
		"only one":        {balance("OPBD", "100") + entry, nil},
		"invalid":         {balance("OPBD", "x") + entry + balance("CLBD", "90"), []Code{BadBalance}},
		"available money": {balance("CLAV", "x") + entry, nil},
	} {
		list, err := ParseCAMT(t.Context(), []byte(camt(c.content)))
		if err != nil || !slices.Equal(list[0].Problems, c.want) {
			t.Errorf("%s: %+v %v", name, list, err)
		}
	}
}

func TestRefusedXML(t *testing.T) {
	other := func(name string) string { return `<Document xmlns="` + isoPrefix + name + `"/>` }
	for name, c := range map[string]struct {
		file string
		want error
	}{
		"other message":  {other("camt.054.001.08"), VersionError{"camt.054.001.08"}},
		"other version":  {other("camt.053.001.99"), VersionError{"camt.053.001.99"}},
		"strange name":   {other("geheim"), ErrFormat},
		"other document": {`<html/>`, ErrFormat},
		"empty":          {``, ErrEmpty},
		"no statement":   {other("camt.053.001.08"), ErrEmpty},
		"cut":            {camt("")[:100], ErrDamaged},
		"two documents":  {camt("") + camt(""), ErrDamaged},
		"entity":         {`<!DOCTYPE a [<!ENTITY b SYSTEM "file:///etc/passwd">]>` + camt("<Ntry>&b;</Ntry>"), ErrDamaged},
		"deep":           {camt(strings.Repeat("<Ntry>", 50) + strings.Repeat("</Ntry>", 50)), ErrDamaged},
		"long text":      {camt("<Ntry>" + strings.Repeat("x", maxField+1) + "</Ntry>"), ErrDamaged},
		"many elements":  {camt("<Ntry>" + strings.Repeat("<a/>", maxNodes) + "</Ntry>"), ErrDamaged},
		"many rows":      {camt(strings.Repeat("<Ntry/>", MaxRows+1)), ErrRows},
		"large":          {strings.Repeat(" ", MaxBytes+1), ErrTooLarge},
	} {
		if list, err := ParseCAMT(t.Context(), []byte(c.file)); !errors.Is(err, c.want) || list != nil {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := ParseCAMT(ctx, []byte(camt(""))); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
	if _, _, err := ParseCSV(ctx, []byte("a;b"), simple); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
}

// simple has the columns date, amount, text and balance.
var simple = Profile{Separator: ";", Currency: "CHF", Booked: Column{Number: 1}, Amount: Column{Number: 2}, Texts: []Column{{Number: 3}}, Balance: Column{Number: 4}}

func TestInference(t *testing.T) {
	for name, c := range map[string]struct {
		file    string
		dates   DateOrder
		decimal string
		err     error
	}{
		"day first":          {"13.01.2026;1.50\n01.02.2026;2", DayFirst, ".", nil},
		"month first":        {"01/13/26;1,50\n02/01/26;2", MonthFirst, ",", nil},
		"year first":         {"2026-02-01;1'000,5", YearFirst, ",", nil},
		"same either way":    {"02.02.2026;12", DayFirst, ".", nil},
		"unclear date":       {"01.02.2026;1.50", "", "", ErrDates},
		"no date at all":     {"gestern;1.50", "", "", ErrDates},
		"unclear thousands":  {"2026-01-01;1.234", YearFirst, "", ErrDecimals},
		"unclear thousand 2": {"2026-01-01;1,234", YearFirst, "", ErrDecimals},
		"clear by a later":   {"2026-01-01;1.234\n2026-01-01;1.234,50", YearFirst, ",", nil},
		"mixed":              {"2026-01-01;1.50\n2026-01-01;1,50", YearFirst, "", ErrDecimals},
	} {
		_, p, err := ParseCSV(t.Context(), []byte(c.file), simple)
		if !errors.Is(err, c.err) || p.Dates != c.dates || p.Decimal != c.decimal {
			t.Errorf("%s: %q %q %v", name, p.Dates, p.Decimal, err)
		}
	}
}

func TestNumber(t *testing.T) {
	for text, want := range map[string]string{
		"1'234.50": "1234.50", "1’234’567.5": "1234567.5", "1\u00a0234.5": "1234.5", "1 234.5": "1234.5", "1,234.5": "1234.5", "−5.00": "-5.00", "5.00-": "-5.00",
		"- 5": "-5", "+5": "5", "1'23.4": "", "12'34": "", "1'234,567.0": "", "1.2.3": "", "-5-": "", "": "", "-": "", "1e5": "", ".5": "", "5.": "", "CHF 5": "", "٣": "",
	} {
		if got := number(text, "."); got != want {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
	if got := number("1.234,50", ","); got != "1234.50" {
		t.Error(got)
	}
}

func TestRows(t *testing.T) {
	pair := Profile{Separator: ";", Currency: "CHF", Dates: DayFirst, Decimal: ".", Booked: Column{Title: "Datum"}, Debit: Column{Title: "Soll"}, Credit: Column{Title: "Haben"}, CurrencyColumn: Column{Title: "W"}}
	for name, c := range map[string]struct {
		row, amount string
		problems    []Code
	}{
		"debit":          {"01.01.2026;5;;CHF", "-5.00", nil},
		"credit":         {"01.01.2026;;5;", "5.00", nil},
		"zero beside":    {"01.01.2026;0.00;5;chf", "5.00", nil},
		"short row":      {"01.01.2026;5", "-5.00", nil},
		"both":           {"01.01.2026;5;5;CHF", "", []Code{BadDirection}},
		"negative":       {"01.01.2026;;-5;CHF", "", []Code{BadDirection}},
		"neither":        {"01.01.2026;;;CHF", "", []Code{NoAmount}},
		"zero":           {"01.01.2026;0;;CHF", "0.00", []Code{ZeroAmount}},
		"total":          {";5;;CHF", "-5.00", []Code{NoDate}},
		"bad date":       {"31.02.2026;5;;CHF", "-5.00", []Code{BadDate}},
		"bad amount":     {"01.01.2026;x;;CHF", "", []Code{BadAmount}},
		"too precise":    {"01.01.2026;5.005;;CHF", "", []Code{BadAmount}},
		"other currency": {"01.01.2026;5;;EUR", "", []Code{OtherCurrency}},
	} {
		s, _, err := ParseCSV(t.Context(), []byte("Konto;x\nDatum;Soll;Haben;W\n"+c.row), pair)
		if err != nil || len(s.Rows) != 1 || show(s.Rows[0].Amount) != c.amount || !slices.Equal(s.Rows[0].Problems, c.problems) || s.Rows[0].Position != 3 {
			t.Errorf("%s: %+v %v", name, s, err)
		}
	}
	if s, _, err := ParseCSV(t.Context(), []byte("Datum;Soll;Haben;W\n01.01.2026;-5;;\n02.01.2026;-6;;"), pair); err != nil || show(s.Rows[0].Amount) != "-5.00" {
		t.Error(s, err)
	}
	if _, _, err := ParseCSV(t.Context(), []byte("Datum;Soll;Haben;W\n01.01.2026;-5;;\n02.01.2026;6;;"), pair); !errors.Is(err, ErrDirection) {
		t.Error(err)
	}
	long := simple
	long.Dates, long.Decimal = YearFirst, "."
	if s, _, err := ParseCSV(t.Context(), []byte("2026-01-01;5;"+strings.Repeat("ü ", maxText)), long); err != nil || len([]rune(s.Rows[0].Text)) > maxText || !slices.Equal(s.Rows[0].Notes, []Code{TextCut}) {
		t.Error(s, err)
	}
}

func TestBalanceColumn(t *testing.T) {
	for name, c := range map[string]struct{ file, opening, closing, problem string }{
		"oldest first": {"2026-01-01;5;;105\n2026-01-02;-1;;104", "100.00", "104.00", ""},
		"newest first": {"2026-01-02;-1;;104\n2026-01-01;5;;105", "100.00", "104.00", ""},
		"wrong":        {"2026-01-01;5;;105\n2026-01-02;-1;;103", "", "", string(BalanceDiffers)},
		"invalid":      {"2026-01-01;5;;105\n2026-01-02;-1;;104.0001", "", "", string(BadBalance)},
		"none":         {"2026-01-01;5;;", "", "", ""},
		// One balance fits both directions; equal days do not help.
		"unclear": {"2026-01-01;5;;105\n2026-01-01;-1;;", "", "", ""},
	} {
		s, _, err := ParseCSV(t.Context(), []byte(c.file), simple)
		var opening, closing, problem string
		if s.Opening != nil {
			opening, closing = show(s.Opening.Amount), show(s.Closing.Amount)
		}
		if len(s.Problems) > 0 {
			problem = string(s.Problems[0])
		}
		if err != nil || opening != c.opening || closing != c.closing || problem != c.problem {
			t.Errorf("%s: %q %q %q %v", name, opening, closing, problem, err)
		}
	}
}

func TestRefusedCSV(t *testing.T) {
	titled := simple
	titled.Amount = Column{Title: "Betrag"}
	with := func(change func(*Profile)) Profile { p := simple; change(&p); return p }
	for name, c := range map[string]struct {
		file    string
		profile Profile
		want    error
	}{
		"empty":            {"", simple, ErrEmpty},
		"binary":           {"a;\x00", simple, ErrFormat},
		"open quote":       {"2026-01-01;\"5\n", simple, ErrDamaged},
		"many columns":     {strings.Repeat(";", maxColumns), simple, ErrDamaged},
		"long field":       {"2026-01-01;5;" + strings.Repeat("x", maxField+1), simple, ErrDamaged},
		"many rows":        {strings.Repeat("2026-01-01;5\n", MaxRows+1), simple, ErrRows},
		"large":            {strings.Repeat(" ", MaxBytes+1), simple, ErrTooLarge},
		"no such title":    {"Datum;Wert\n2026-01-01;5", titled, ErrColumns},
		"title twice":      {"Datum;Betrag;Betrag\n2026-01-01;5;6", titled, ErrColumns},
		"skip too much":    {"2026-01-01;5", with(func(p *Profile) { p.Skip = 5 }), ErrColumns},
		"no date column":   {"a;b", with(func(p *Profile) { p.Booked = Column{} }), ErrProfile},
		"amount and debit": {"a;b", with(func(p *Profile) { p.Debit = Column{Number: 3} }), ErrProfile},
		"separator":        {"a;b", with(func(p *Profile) { p.Separator = "x" }), ErrProfile},
		"currency":         {"a;b", with(func(p *Profile) { p.Currency = "XXX" }), ErrProfile},
		"column number":    {"a;b", with(func(p *Profile) { p.Booked.Number = -1 }), ErrProfile},
	} {
		if s, _, err := ParseCSV(t.Context(), []byte(c.file), c.profile); !errors.Is(err, c.want) || !reflect.DeepEqual(s, Statement{}) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
	titled.Amount.Number = 3
	if s, _, err := ParseCSV(t.Context(), []byte("Datum;Betrag;Betrag\n2026-01-01;5;6"), titled); err != nil || show(s.Rows[0].Amount) != "6.00" {
		t.Error(s, err)
	}
}

// TestRandomColumns writes random rows in random notations and reads them back.
func TestRandomColumns(t *testing.T) {
	r := rand.New(rand.NewPCG(2026, 12))
	for round := range 300 {
		group, decimal := []string{"", "'", "’", "\u00a0", ","}[r.IntN(5)], "."
		if r.IntN(2) == 0 {
			decimal = ","
			if group == "," {
				group = "."
			}
		}
		p := Profile{Separator: ";", Currency: "CHF", Dates: DayFirst, Decimal: decimal, Booked: Column{Number: 1}, Amount: Column{Number: 2}, Balance: Column{Number: 3}}
		write := func(minor int64) string {
			sign := ""
			if minor < 0 {
				sign, minor = "-", -minor
			}
			whole := fmt.Sprint(minor / 100)
			for i := len(whole) - 3; i > 0; i -= 3 {
				whole = whole[:i] + group + whole[i:]
			}
			return fmt.Sprintf("%s%s%s%02d", sign, whole, decimal, minor%100)
		}
		opening := r.Int64N(1e9) - 5e8
		balance, n := opening, 1+r.IntN(20)
		amounts, lines := make([]int64, n), make([]string, n)
		for i := range amounts {
			for amounts[i] == 0 {
				amounts[i] = r.Int64N(1e8) - 5e7
			}
			balance += amounts[i]
			lines[i] = fmt.Sprintf("%02d.01.2026;%s;%s", i+1, write(amounts[i]), write(balance))
		}
		if r.IntN(2) == 0 {
			slices.Reverse(amounts)
			slices.Reverse(lines)
		}
		s, _, err := ParseCSV(t.Context(), []byte(strings.Join(lines, "\n")), p)
		if err != nil || len(s.Problems) > 0 || len(s.Rows) != n || s.Opening.Amount.Minor() != opening || s.Closing.Amount.Minor() != balance {
			t.Fatalf("round %d: %+v %v\n%s", round, s, err, strings.Join(lines, "\n"))
		}
		for i, row := range s.Rows {
			if row.Amount.Minor() != amounts[i] {
				t.Fatalf("round %d: %v, want %d", round, row.Amount, amounts[i])
			}
		}
	}
}

// BenchmarkRows reads 5,000 rows, the size that M2.9 measures as a whole.
func BenchmarkRows(b *testing.B) {
	csv := strings.Repeat("2026-01-13;-1'234.50;Einkauf Muster;\n", 5000)
	xml := camt(strings.Repeat("<Ntry>"+ten+booked+"<NtryDtls><TxDtls><RmtInf><Ustrd>Einkauf</Ustrd></RmtInf></TxDtls></NtryDtls></Ntry>", 5000))
	b.Run("csv", func(b *testing.B) {
		for b.Loop() {
			if s, _, err := ParseCSV(b.Context(), []byte(csv), simple); err != nil || len(s.Rows) != 5000 {
				b.Fatal(err)
			}
		}
	})
	b.Run("camt", func(b *testing.B) {
		for b.Loop() {
			if s, err := ParseCAMT(b.Context(), []byte(xml)); err != nil || len(s[0].Rows) != 5000 {
				b.Fatal(err)
			}
		}
	})
}

func TestDetect(t *testing.T) {
	for data, want := range map[string]Kind{"%PDF-1.7": KindPDF, "\xef\xbb\xbf\n<a/>": KindXML, "a;b": KindText, "\xff\xfea\x00": KindText, "": KindUnknown, "PK\x00": KindUnknown} {
		if got := Detect([]byte(data)); got != want {
			t.Errorf("%q: %q", data, got)
		}
	}
	for account, want := range map[string]string{"CH93 0076 2011 6238 5295 7": "2957", "XXXX XXXX XXXX 1234": "1234", "1234567": "", "": ""} {
		if got := ending(account); got != want {
			t.Errorf("%q: %q", account, got)
		}
	}
}

// usable checks what booking relies on.
func usable(t *testing.T, s Statement) {
	t.Helper()
	for _, r := range s.Rows {
		if len(r.Problems) == 0 && (day(r.Booked) == "" || r.Amount.Sign() == 0 || s.Currency != "" && r.Amount.Currency() != s.Currency) {
			t.Fatalf("%+v", r)
		}
		for _, text := range []string{r.Text, r.Counterparty, r.BankReference, r.PaymentReference} {
			if len([]rune(text)) > maxText || strings.ContainsAny(text, "\n\r\t\x00\u202e") {
				t.Fatalf("%q", text)
			}
		}
	}
}

func FuzzCAMT(f *testing.F) {
	f.Add([]byte(camt(`<Acct><Ccy>CHF</Ccy></Acct><Ntry>` + ten + booked + `</Ntry>`)))
	f.Add([]byte(camt(`<Ntry>` + ten + booked + `<NtryDtls><TxDtls>` + ten + `</TxDtls><TxDtls><RmtInf><Ustrd>a</Ustrd></RmtInf></TxDtls></NtryDtls></Ntry>`)))
	f.Fuzz(func(t *testing.T, data []byte) {
		list, err := ParseCAMT(t.Context(), data)
		if (err == nil) == (len(list) == 0) {
			t.Fatal(list, err)
		}
		for _, s := range list {
			usable(t, s)
		}
	})
}

func FuzzCSV(f *testing.F) {
	f.Add([]byte("2026-01-01;5;x;105\n2026-01-02;-1.50;\"y\nz\";103.50"), ";", 0)
	f.Add([]byte("01/13/26,\"1,234.50\",x"), ",", 0)
	f.Fuzz(func(t *testing.T, data []byte, separator string, skip int) {
		p := simple
		p.Separator, p.Skip = separator, skip
		if s, _, err := ParseCSV(t.Context(), data, p); err == nil {
			usable(t, s)
		}
	})
}

func TestPreview(t *testing.T) {
	for name, want := range map[string]struct {
		separator string
		rows      int
		title     []string
	}{
		"signed.csv":      {";", 10, nil},
		"card.csv":        {",", 5, nil},
		"two-columns.csv": {"\t", 7, []string{"Datum", "Valuta", "Text", "Empfänger", "Belastung", "Gutschrift", "Saldo", "Referenz"}},
	} {
		data, err := os.ReadFile("../../testdata/statements/" + name)
		if err != nil {
			t.Fatal(err)
		}
		separator, rows, err := Preview(t.Context(), data, "")
		if err != nil || separator != want.separator || len(rows) != want.rows || want.title != nil && !slices.Equal(rows[0].Cells, want.title) {
			t.Errorf("%s: %q %d %v %v", name, separator, len(rows), rows, err)
		}
	}
	long := strings.Repeat("ä", 300) + ";b\n"
	separator, rows, err := Preview(t.Context(), []byte(strings.Repeat(long, MaxRows+5)), "")
	if err != nil || separator != ";" || len(rows) != previewRows || rows[0].Cells[0] != strings.Repeat("ä", maxCell) {
		t.Error(separator, len(rows), err)
	}
	if _, rows, err := Preview(t.Context(), []byte("a;b,c"), ","); err != nil || len(rows[0].Cells) != 2 || rows[0].Cells[0] != "a;b" {
		t.Error("chosen separator:", rows, err)
	}
	for _, c := range []struct {
		data, separator string
		want            error
	}{{"a;b", "x", ErrProfile}, {"one\ntwo", "", ErrColumns}, {"%PDF-1.7", "", ErrFormat}, {"", "", ErrFormat}} {
		if _, _, err := Preview(t.Context(), []byte(c.data), c.separator); !errors.Is(err, c.want) {
			t.Errorf("%q: %v", c.data, err)
		}
	}
}

// One file can have several accounts, and several statements for each.
func TestAccountsInFile(t *testing.T) {
	statement := func(id, currency string) string {
		return `<Stmt><Acct><Id>` + id + `</Id><Ccy>` + currency + `</Ccy></Acct></Stmt>`
	}
	const first, second = "<IBAN>CH9300762011623852957</IBAN>", "<Othr><Id>000012345678</Id></Othr>"
	got, err := ParseCAMT(t.Context(), []byte(`<Document xmlns="urn:iso:std:iso:20022:tech:xsd:camt.053.001.08"><BkToCstmrStmt>`+
		statement(first, "CHF")+statement(second, "CHF")+statement(first, "CHF")+statement(first, "EUR")+statement("", "CHF")+statement("", "CHF")+
		`</BkToCstmrStmt></Document>`))
	if err != nil {
		t.Fatal(err)
	}
	var accounts []int
	for _, s := range got {
		accounts = append(accounts, s.Account)
		if s.number != "" {
			t.Error("the account number was kept")
		}
	}
	if !slices.Equal(accounts, []int{1, 2, 1, 3, 4, 5}) {
		t.Error(accounts)
	}
}
