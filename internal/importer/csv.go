package importer

import (
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"slices"
	"strings"

	"github.com/pblumer/moolah/internal/charset"
	"github.com/pblumer/moolah/internal/money"
)

// Column is found by its title. Without a title it is found by its number,
// counted from 1. Both together choose one of several equal titles.
type Column struct {
	Title  string `json:"title,omitempty"`
	Number int    `json:"number,omitempty"`
}

func (c Column) set() bool { return c != Column{} }

// DateOrder says how dates are written. A year of two digits is after 2000.
type DateOrder string

const (
	DayFirst   DateOrder = "dmy"
	MonthFirst DateOrder = "mdy"
	YearFirst  DateOrder = "ymd"
)

// Profile describes a text file with columns.
type Profile struct {
	Separator string `json:"separator"` // ; , | or a tab
	// Skip is the number of rows before the first movement. It is used only if
	// no column has a title; otherwise the row with all titles is searched.
	Skip     int    `json:"skip,omitempty"`
	Currency string `json:"currency"` // of the account

	// If these are empty, they are taken from the file, provided that only one
	// choice fits all rows.
	Dates   DateOrder `json:"dates,omitempty"`
	Decimal string    `json:"decimal,omitempty"` // . or ,

	Booked Column `json:"booked"`
	Value  Column `json:"value,omitzero"`
	// Either one signed amount or two columns. Invert is for cards whose
	// purchases are listed without a minus sign.
	Amount Column `json:"amount,omitzero"`
	Invert bool   `json:"invert,omitempty"`
	Debit  Column `json:"debit,omitzero"`
	Credit Column `json:"credit,omitzero"`

	CurrencyColumn Column   `json:"currency_column,omitzero"`
	Balance        Column   `json:"balance,omitzero"`
	Texts          []Column `json:"texts,omitempty"`
	Counterparty   Column   `json:"counterparty,omitzero"`
	BankReference  Column   `json:"bank_reference,omitzero"`
	// UniqueReferences says that the bank never gives a reference twice.
	UniqueReferences bool   `json:"unique_references,omitempty"`
	PaymentReference Column `json:"payment_reference,omitzero"`
	OriginalAmount   Column `json:"original_amount,omitzero"`
	OriginalCurrency Column `json:"original_currency,omitzero"`
}

func (p *Profile) columns() []*Column {
	all := []*Column{&p.Booked, &p.Value, &p.Amount, &p.Debit, &p.Credit, &p.CurrencyColumn, &p.Balance,
		&p.Counterparty, &p.BankReference, &p.PaymentReference, &p.OriginalAmount, &p.OriginalCurrency}
	for i := range p.Texts {
		all = append(all, &p.Texts[i])
	}
	return slices.DeleteFunc(all, func(c *Column) bool { return !c.set() })
}

// TextSource is equal for profiles that take the texts from the same columns.
// Only then do equal payments have equal texts.
func (p Profile) TextSource() string {
	content, _ := json.Marshal([]any{p.Texts, p.Counterparty, p.PaymentReference}) // cannot fail
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:8])
}

var separators = []string{";", "\t", ",", "|"}

func (p *Profile) check() error {
	pair := p.Debit.set() && p.Credit.set() && !p.Amount.set() && !p.Invert
	single := p.Amount.set() && !p.Debit.set() && !p.Credit.set()
	switch {
	case !slices.Contains(separators, p.Separator),
		!slices.Contains([]string{"", ".", ","}, p.Decimal),
		!slices.Contains([]DateOrder{"", DayFirst, MonthFirst, YearFirst}, p.Dates),
		p.Skip < 0, !p.Booked.set(), !pair && !single, len(p.Texts) > 10,
		p.OriginalAmount.set() != p.OriginalCurrency.set(), p.UniqueReferences && !p.BankReference.set(), !money.Supported(p.Currency):
		return ErrProfile
	}
	for _, c := range p.columns() {
		if c.Number < 0 || c.Number > maxColumns {
			return ErrProfile
		}
	}
	return nil
}

type record struct {
	line  int
	cells []string
}

// cell returns nothing for a row that is too short.
func (r record) cell(c Column) string {
	if !c.set() || c.Number > len(r.cells) {
		return ""
	}
	return strings.TrimSpace(r.cells[c.Number-1])
}

// ParseCSV reads a text file with columns. It returns the profile with the
// choices that were taken from the file.
func ParseCSV(ctx context.Context, data []byte, p Profile) (Statement, Profile, error) {
	p.Texts = slices.Clone(p.Texts)
	if len(data) > MaxBytes {
		return Statement{}, p, ErrTooLarge
	}
	if err := p.check(); err != nil {
		return Statement{}, p, err
	}
	text, _ := charset.Decode(data)
	records, err := readRecords(ctx, text, rune(p.Separator[0]), MaxRows)
	if err != nil {
		return Statement{}, p, err
	}
	start, err := p.locate(records)
	if err != nil {
		return Statement{}, p, err
	}
	s := Statement{Account: 1, Currency: p.Currency}
	var kept []record
	for i, r := range records {
		// A remark often stands in the first column, which can be the date.
		if i < start || r.cell(p.Amount)+r.cell(p.Debit)+r.cell(p.Credit) == "" && !dateParts.MatchString(r.cell(p.Booked)) {
			s.Ignored = append(s.Ignored, r.line)
			continue
		}
		kept = append(kept, r)
	}
	if len(kept) == 0 {
		return Statement{}, p, ErrEmpty
	}
	if err := p.infer(kept); err != nil {
		return Statement{}, p, err
	}
	negative, err := p.debitSign(kept)
	if err != nil {
		return Statement{}, p, err
	}
	balances := make([]money.Amount, len(kept))
	for i, r := range kept {
		s.Rows = append(s.Rows, p.row(r, negative))
		if b := r.cell(p.Balance); b != "" {
			if balances[i], err = p.money(b, p.Currency); err != nil {
				s.problem(BadBalance)
			}
		}
	}
	s.period()
	if p.Balance.set() && !slices.Contains(s.Problems, BadBalance) {
		s.balance(balances)
	}
	return s, p, nil
}

// Line is a row of a text file as it is.
type Line struct {
	Number int      `json:"line"`
	Cells  []string `json:"cells"`
}

const (
	previewRows = 20
	guessRows   = 200
	maxCell     = 100 // characters in a preview
)

// Preview returns the first rows of a text file, so that a person can say what
// the columns mean. An empty separator is replaced by the one that gives most
// rows the same number of columns, and more columns if there is a tie.
func Preview(ctx context.Context, data []byte, separator string) (string, []Line, error) {
	if len(data) > MaxBytes {
		return "", nil, ErrTooLarge
	}
	if Detect(data) != KindText {
		return "", nil, ErrFormat
	}
	choices := separators
	if separator != "" {
		if !slices.Contains(separators, separator) {
			return "", nil, ErrProfile
		}
		choices = []string{separator}
	}
	text, _ := charset.Decode(data)
	var found []record
	var failed error
	best, width := 0, 0
	for _, s := range choices {
		records, err := readRecords(ctx, text, rune(s[0]), guessRows)
		if err != nil {
			failed = err
			continue
		}
		counts := map[int]int{}
		for _, r := range records {
			counts[len(r.cells)]++
		}
		for n, count := range counts {
			if (n > 1 || separator != "") && (count > best || count == best && n > width) {
				best, width, separator, found = count, n, s, records
			}
		}
	}
	if found == nil {
		if failed != nil {
			return "", nil, failed
		}
		return "", nil, ErrColumns
	}
	var lines []Line
	for _, r := range found[:min(len(found), previewRows)] {
		for i, cell := range r.cells {
			if runes := []rune(cell); len(runes) > maxCell {
				r.cells[i] = string(runes[:maxCell])
			}
		}
		lines = append(lines, Line{r.line, r.cells})
	}
	return separator, lines, nil
}

// readRecords reads up to limit rows; a file with more than MaxRows is refused.
func readRecords(ctx context.Context, text string, separator rune, limit int) ([]record, error) {
	if strings.ContainsRune(text, 0) {
		return nil, ErrFormat
	}
	// Single carriage returns as line ends are rare but legal.
	if !strings.Contains(text, "\n") {
		text = strings.ReplaceAll(text, "\r", "\n")
	}
	reader := csv.NewReader(strings.NewReader(text))
	reader.Comma, reader.FieldsPerRecord = separator, -1
	var records []record
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		cells, err := reader.Read()
		if errors.Is(err, io.EOF) {
			return records, nil
		}
		if err != nil || len(cells) > maxColumns || slices.ContainsFunc(cells, func(c string) bool { return len(c) > maxField }) {
			return nil, ErrDamaged
		}
		if len(records) == limit {
			if limit < MaxRows {
				return records, nil
			}
			return nil, ErrRows
		}
		line, _ := reader.FieldPos(0)
		records = append(records, record{line, cells})
	}
}

// locate sets the number of every column and returns the index of the first
// row after the titles.
func (p *Profile) locate(records []record) (int, error) {
	columns := p.columns()
	if !slices.ContainsFunc(columns, func(c *Column) bool { return c.Title != "" }) {
		if p.Skip > len(records) {
			return 0, ErrColumns
		}
		return p.Skip, nil
	}
	same := func(a, b string) bool { return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b)) }
rows:
	for i, r := range records {
		numbers := make([]int, len(columns))
		for j, c := range columns {
			numbers[j] = c.Number
			if c.Title == "" {
				continue
			}
			var found []int
			for k, cell := range r.cells {
				if same(cell, c.Title) && (c.Number == 0 || c.Number == k+1) {
					found = append(found, k+1)
				}
			}
			if len(found) == 0 {
				continue rows
			}
			if len(found) > 1 {
				return 0, ErrColumns
			}
			numbers[j] = found[0]
		}
		for j, c := range columns {
			c.Number = numbers[j]
		}
		return i + 1, nil
	}
	return 0, ErrColumns
}

// infer chooses date order and decimal separator if only one fits. Different
// choices with the same result for all rows are not a conflict.
func (p *Profile) infer(rows []record) error {
	if p.Dates == "" {
		choices := []DateOrder{DayFirst, MonthFirst, YearFirst}
		i := only(len(choices), rows, []Column{p.Booked, p.Value}, func(i int, v string) string { return parseDate(v, choices[i]) })
		if i < 0 {
			return ErrDates
		}
		p.Dates = choices[i]
	}
	if p.Decimal == "" {
		choices := []string{".", ","}
		columns := []Column{p.Amount, p.Debit, p.Credit, p.Balance, p.OriginalAmount}
		i := only(len(choices), rows, columns, func(i int, v string) string { return number(v, choices[i]) })
		if i < 0 {
			return ErrDecimals
		}
		p.Decimal = choices[i]
	}
	return nil
}

// only returns the single choice that reads all values, or -1.
func only(choices int, rows []record, columns []Column, read func(choice int, value string) string) int {
	result, seen := -1, []string(nil)
choices:
	for i := range choices {
		var values []string
		for _, r := range rows {
			for _, c := range columns {
				v := r.cell(c)
				if v == "" {
					continue
				}
				if v = read(i, v); v == "" {
					continue choices
				}
				values = append(values, v)
			}
		}
		if result >= 0 && !slices.Equal(values, seen) {
			return -1
		}
		if result < 0 {
			result, seen = i, values
		}
	}
	return result
}

var dateParts = regexp.MustCompile(`^(\d{1,4})([./-])(\d{1,2})([./-])(\d{1,4})$`)

func parseDate(text string, order DateOrder) string {
	m := dateParts.FindStringSubmatch(text)
	if m == nil || m[2] != m[4] {
		return ""
	}
	y, mo, d := m[5], m[3], m[1]
	switch order {
	case MonthFirst:
		mo, d = m[1], m[3]
	case YearFirst:
		y, d = m[1], m[5]
	}
	if len(y) == 2 && order != YearFirst {
		y = "20" + y
	}
	if len(y) != 4 || len(mo) > 2 || len(d) > 2 {
		return ""
	}
	pad := func(s string) string { return strings.Repeat("0", 2-len(s)) + s }
	return day(y + "-" + pad(mo) + "-" + pad(d))
}

// Groups of thousands need exactly three digits and one kind of separator.
var (
	pointNumber = regexp.MustCompile(`^(?:\d+|\d{1,3}(?:(?:,\d{3})+|(?:'\d{3})+|(?:’\d{3})+|(?:[ \x{a0}\x{202f}]\d{3})+))(?:\.\d+)?$`)
	commaNumber = regexp.MustCompile(`^(?:\d+|\d{1,3}(?:(?:\.\d{3})+|(?:'\d{3})+|(?:’\d{3})+|(?:[ \x{a0}\x{202f}]\d{3})+))(?:,\d+)?$`)
)

// number returns the format of money.Parse, or nothing.
func number(text, decimal string) string {
	text = strings.TrimSpace(strings.ReplaceAll(text, "−", "-"))
	body, trailing := strings.CutSuffix(text, "-")
	body, leading := strings.CutPrefix(body, "-")
	if leading && trailing {
		return ""
	}
	if !leading && !trailing {
		body = strings.TrimPrefix(body, "+")
	}
	body = strings.TrimSpace(body)
	if decimal == "," && commaNumber.MatchString(body) {
		body = strings.ReplaceAll(strings.ReplaceAll(body, ".", ""), ",", ".")
	} else if decimal != "." || !pointNumber.MatchString(body) {
		return ""
	}
	body = strings.Map(func(r rune) rune {
		if r == '.' || r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, body)
	if leading || trailing {
		return "-" + body
	}
	return body
}

func (p *Profile) money(text, currency string) (money.Amount, error) {
	return amount(number(text, p.Decimal), currency)
}

// debitSign reports whether debits are written with a minus sign. If some are
// and some are not, the others could be reversals; nobody can tell.
func (p *Profile) debitSign(rows []record) (negative bool, err error) {
	var plus, minus bool
	for _, r := range rows {
		a, err := p.money(r.cell(p.Debit), p.Currency)
		if err == nil {
			plus, minus = plus || a.Sign() > 0, minus || a.Sign() < 0
		}
	}
	if plus && minus {
		return false, ErrDirection
	}
	return minus, nil
}

func (p *Profile) row(rec record, negative bool) Row {
	r := Row{Position: rec.line}
	if text := rec.cell(p.Booked); text == "" {
		r.problem(NoDate)
	} else if r.Booked = parseDate(text, p.Dates); r.Booked == "" {
		r.problem(BadDate)
	}
	if text := rec.cell(p.Value); text != "" {
		if r.Value = parseDate(text, p.Dates); r.Value == "" {
			r.note(NoValueDate)
		}
	}
	a, code := p.amount(rec, negative)
	if code == "" && a.Sign() == 0 {
		code = ZeroAmount
	}
	if code != "" {
		r.problem(code)
	}
	r.Amount = a
	if c := strings.ToUpper(rec.cell(p.CurrencyColumn)); c != "" && c != p.Currency {
		r.problem(OtherCurrency)
		r.Amount = money.Amount{}
	}

	if text := rec.cell(p.OriginalAmount); text != "" {
		currency := strings.ToUpper(rec.cell(p.OriginalCurrency))
		if currency != p.Currency {
			o, err := p.money(text, currency)
			if err != nil || o.Sign() == 0 {
				r.note(NoOriginal)
			} else {
				if (o.Sign() < 0) != (r.Amount.Sign() < 0) {
					o = o.Neg()
				}
				r.Original = o
			}
		}
	}
	var texts []string
	for _, c := range p.Texts {
		texts = append(texts, rec.cell(c))
	}
	r.Text = r.clean(texts...)
	r.Counterparty = r.clean(rec.cell(p.Counterparty))
	r.BankReference = r.clean(rec.cell(p.BankReference))
	r.PaymentReference = r.clean(rec.cell(p.PaymentReference))
	return r
}

func (p *Profile) amount(rec record, negative bool) (a money.Amount, problem Code) {
	if p.Amount.set() {
		text := rec.cell(p.Amount)
		if text == "" {
			return a, NoAmount
		}
		a, err := p.money(text, p.Currency)
		if err != nil {
			return a, BadAmount
		}
		if p.Invert {
			a = a.Neg()
		}
		return a, ""
	}
	debit, credit := rec.cell(p.Debit), rec.cell(p.Credit)
	if debit == "" && credit == "" {
		return a, NoAmount
	}
	zero, _ := money.New(0, p.Currency)
	d, c := zero, zero
	var err error
	if debit != "" {
		if d, err = p.money(debit, p.Currency); err != nil {
			return a, BadAmount
		}
	}
	if credit != "" {
		if c, err = p.money(credit, p.Currency); err != nil {
			return a, BadAmount
		}
	}
	if d.Sign() != 0 && c.Sign() != 0 || c.Sign() < 0 {
		return a, BadDirection
	}
	if c.Sign() != 0 {
		return c, ""
	}
	if !negative {
		d = d.Neg()
	}
	return d, ""
}

// period takes the first and the last date of the rows. A text file does not
// say which days without a movement it covers.
func (s *Statement) period() {
	for _, r := range s.Rows {
		if r.Booked == "" {
			continue
		}
		if s.From == "" || r.Booked < s.From {
			s.From = r.Booked
		}
		s.To = max(s.To, r.Booked)
	}
}

// balance compares the column with the amounts. The file can begin with the
// oldest or the newest row, and some rows may have no balance.
func (s *Statement) balance(balances []money.Amount) {
	if !slices.ContainsFunc(balances, func(a money.Amount) bool { return a.Currency() != "" }) {
		return
	}
	oldest, ok := follow(s.Rows, balances)
	rows := slices.Clone(s.Rows)
	slices.Reverse(rows)
	slices.Reverse(balances)
	newest, okNewest := follow(rows, balances)
	from, to := s.Rows[0].Booked, s.Rows[len(s.Rows)-1].Booked
	switch {
	case !ok && !okNewest:
		s.problem(BalanceDiffers)
		return
	case ok && okNewest && oldest != newest:
		// Both directions fit, so only the dates can tell.
		if from == to {
			return
		}
		ok = from < to
	}
	if !ok {
		oldest = newest
	}
	s.Opening, s.Closing = &Balance{s.From, oldest[0]}, &Balance{s.To, oldest[1]}
}

// follow returns the balances before the first and after the last row.
func follow(rows []Row, balances []money.Amount) (ends [2]money.Amount, ok bool) {
	start := slices.IndexFunc(balances, func(a money.Amount) bool { return a.Currency() != "" })
	zero, _ := balances[start].Sub(balances[start])
	before, ok := chain(zero, rows[:start+1])
	if !ok {
		return ends, false
	}
	var err error
	if ends[0], err = balances[start].Sub(before); err != nil {
		return ends, false
	}
	current := ends[0]
	for i := range rows {
		if current, ok = chain(current, rows[i:i+1]); !ok {
			return ends, false
		}
		if balances[i].Currency() != "" && balances[i] != current {
			return ends, false
		}
	}
	ends[1] = current
	return ends, true
}
