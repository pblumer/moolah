package forecast

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
	"uuid"

	"github.com/pblumer/moolah/internal/budget"
	"github.com/pblumer/moolah/internal/buildinfo"
	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/money"
	"github.com/pblumer/moolah/internal/space"
)

var (
	ErrKeptNotFound = errors.New("no such kept forecast")
	ErrKeptInvalid  = errors.New("a note has at most 200 characters")
	ErrKeptFull     = errors.New("the space keeps the most forecasts possible")
)

const (
	// keptFormat names how a kept forecast is written down. A new program
	// still reads every older format, and never calculates one again.
	keptFormat = 1
	// MostKept forecasts in a space: one each month for ten years.
	MostKept = 120
	noteSize = 200
)

// Kept is a forecast as it was calculated on a day. It never changes.
type Kept struct {
	ID      string
	Note    string
	KeptBy  string
	KeptAt  time.Time
	Program string // version of the program that calculated it
	// Forecast is without the explanation of what is usual and without the
	// recurring payments that were due.
	Forecast Forecast
	// Accounts decide whether a month is recorded completely.
	Accounts []string
}

// Stored is a kept forecast as the store has it.
type Stored struct {
	ID, Note, KeptBy string
	KeptAt           time.Time
	Content          []byte
}

// Archive keeps forecasts.
type Archive interface {
	KeptForecasts(ctx context.Context, scope space.Scope) ([]Stored, error) // newest first
	KeptForecast(ctx context.Context, scope space.Scope, id string) (Stored, error)
	// KeepForecast returns ErrKeptFull if the space has MostKept already.
	KeepForecast(ctx context.Context, scope space.Scope, op ledger.Operation, one Stored) (string, error)
	ForgetForecast(ctx context.Context, scope space.Scope, id string) error
}

// The written form. Amounts are decimals with all their places.
type (
	keptContent struct {
		Format   int                `json:"format"`
		Method   int                `json:"method"`
		Program  string             `json:"program"`
		Today    ledger.Date        `json:"today"`
		First    string             `json:"first_month"`
		Complete []string           `json:"complete"`
		Currency string             `json:"currency"`
		Scale    int                `json:"scale"` // of every amount in the currency
		Accounts []string           `json:"accounts"`
		Months   []keptMonth        `json:"months"`
		Rows     []keptRow          `json:"rows"`
		Totals   map[string]keptRow `json:"totals"`
		Missing  []keptMissing      `json:"missing"`
	}
	keptMonth struct {
		Month    string   `json:"month"`
		Open     bool     `json:"open"`
		Missing  []string `json:"missing"`
		Budgeted bool     `json:"budgeted"`
	}
	keptRow struct {
		CategoryID string   `json:"category_id,omitempty"`
		Movement   string   `json:"movement,omitempty"`
		Happened   []string `json:"happened"`
		Budget     []string `json:"budget,omitempty"`
		Planned    []string `json:"planned,omitempty"`
		Usual      []string `json:"usual,omitempty"`
	}
	keptMissing struct {
		Currency                         string `json:"currency"`
		Income, Expenses, Sent, Received string
	}
)

var totalNames = []string{"income", "expenses", "sent", "received", "left"}

func (t *Totals) named() []*Row {
	return []*Row{&t.Income, &t.Expenses, &t.Sent, &t.Received, &t.Left}
}

func writeYear(y *budget.Year) []string {
	if y == nil {
		return nil
	}
	out := make([]string, len(y))
	for i, a := range y {
		out[i] = a.Decimal()
	}
	return out
}

// readAmount reads a decimal with at most scale places, as written.
func readAmount(text, currency string, scale int) (money.Amount, error) {
	unsigned, negative := strings.CutPrefix(text, "-")
	whole, fraction, _ := strings.Cut(unsigned, ".")
	if len(fraction) > scale || scale > 18 {
		return money.Amount{}, money.ErrPrecision
	}
	digits := whole + fraction + strings.Repeat("0", scale-len(fraction))
	minor, err := strconv.ParseInt(digits, 10, 64)
	if err != nil || whole == "" || strings.Trim(digits, "0123456789") != "" {
		return money.Amount{}, money.ErrFormat
	}
	if negative {
		minor = -minor
	}
	return money.Restore(minor, currency, scale)
}

func readYear(texts []string, currency string, scale int) (*budget.Year, error) {
	if texts == nil {
		return nil, nil
	}
	var y budget.Year
	if len(texts) != len(y) {
		return nil, money.ErrFormat
	}
	for i, text := range texts {
		a, err := readAmount(text, currency, scale)
		if err != nil {
			return nil, err
		}
		y[i] = a
	}
	return &y, nil
}

func writeRow(r Row) keptRow {
	return keptRow{r.CategoryID, string(r.Movement), writeYear(&r.Happened), writeYear(r.Budget), writeYear(r.Planned), writeYear(r.Usual)}
}

func readRow(k keptRow, currency string, scale int) (r Row, err error) {
	r.CategoryID, r.Movement = k.CategoryID, budget.Movement(k.Movement)
	happened, err := readYear(k.Happened, currency, scale)
	if err != nil || happened == nil {
		return r, errors.Join(err, money.ErrFormat)
	}
	r.Happened = *happened
	for _, part := range []struct {
		texts []string
		to    **budget.Year
	}{{k.Budget, &r.Budget}, {k.Planned, &r.Planned}, {k.Usual, &r.Usual}} {
		if *part.to, err = readYear(part.texts, currency, scale); err != nil {
			return r, err
		}
	}
	return r, nil
}

func writeKept(f Forecast, accounts []string) ([]byte, error) {
	c := keptContent{Format: keptFormat, Method: f.Method, Program: buildinfo.Version, Today: f.Settings.Today,
		First: f.Settings.First, Complete: append([]string{}, f.Settings.Complete...), Currency: f.Currency, Scale: f.Totals.Left.Happened[0].Scale(),
		Accounts: append([]string{}, accounts...), Rows: []keptRow{}, Totals: map[string]keptRow{}, Missing: []keptMissing{}}
	for _, m := range f.Months {
		c.Months = append(c.Months, keptMonth{m.Month, m.Open, append([]string{}, m.Missing...), m.Budgeted})
	}
	for _, r := range f.Rows {
		c.Rows = append(c.Rows, writeRow(r))
	}
	for i, r := range f.Totals.named() {
		c.Totals[totalNames[i]] = writeRow(*r)
	}
	for _, m := range f.Missing {
		c.Missing = append(c.Missing, keptMissing{m.Currency, m.Income.Decimal(), m.Expenses.Decimal(), m.Sent.Decimal(), m.Received.Decimal()})
	}
	return json.Marshal(c)
}

func readKept(s Stored) (Kept, error) {
	var c keptContent
	if err := json.Unmarshal(s.Content, &c); err != nil {
		return Kept{}, err
	}
	if c.Format != keptFormat || len(c.Months) != budget.Months {
		return Kept{}, errors.New("unknown format of a kept forecast")
	}
	k := Kept{ID: s.ID, Note: s.Note, KeptBy: s.KeptBy, KeptAt: s.KeptAt, Program: c.Program, Accounts: c.Accounts}
	f := &k.Forecast
	f.Method, f.Currency = c.Method, c.Currency
	f.Settings = Settings{Today: c.Today, First: c.First, Complete: c.Complete}
	for _, m := range c.Months {
		f.Months = append(f.Months, Month(m))
	}
	for _, kr := range c.Rows {
		r, err := readRow(kr, c.Currency, c.Scale)
		if err != nil {
			return Kept{}, err
		}
		f.Rows = append(f.Rows, r)
	}
	for i, r := range f.Totals.named() {
		var err error
		if *r, err = readRow(c.Totals[totalNames[i]], c.Currency, c.Scale); err != nil {
			return Kept{}, err
		}
	}
	for _, m := range c.Missing {
		one := Missing{Currency: m.Currency}
		for _, part := range []struct {
			text string
			to   *money.Amount
		}{{m.Income, &one.Income}, {m.Expenses, &one.Expenses}, {m.Sent, &one.Sent}, {m.Received, &one.Received}} {
			var err error
			_, fraction, _ := strings.Cut(part.text, ".") // only shown, never added
			if *part.to, err = readAmount(part.text, m.Currency, len(fraction)); err != nil {
				return Kept{}, err
			}
		}
		f.Missing = append(f.Missing, one)
	}
	return k, nil
}

// Keep calculates the forecast of the settings and keeps it with its day.
// Callers outside tests give the day of the server, so that nobody keeps a
// forecast that already knew what came after it.
func (s *Service) Keep(ctx context.Context, scope space.Scope, operation, note string, in Settings) (string, error) {
	if !scope.CanAsPerson(space.Post) {
		return "", space.ErrForbidden
	}
	note = strings.TrimSpace(note)
	if utf8.RuneCountInString(note) > noteSize || !utf8.ValidString(note) {
		return "", ErrKeptInvalid
	}
	op, err := ledger.NewOperation(scope, operation, "forecast.keep", struct {
		Note string
		In   Settings
	}{note, in})
	if err != nil {
		return "", err
	}
	f, err := s.facts(ctx, scope, in)
	if err != nil {
		return "", err
	}
	forecast, err := f.calculate()
	if err != nil {
		return "", err
	}
	accounts := forecast.Basis.Settings.Accounts
	if len(accounts) == 0 { // without a complete month, every account that holds money
		for _, a := range f.accounts {
			if a.Kind == ledger.Bank || a.Kind == ledger.Cash || a.Kind == ledger.Card {
				accounts = append(accounts, a.ID)
			}
		}
	}
	content, err := writeKept(forecast, accounts)
	if err != nil {
		return "", err
	}
	return s.archive.KeepForecast(ctx, scope, op, Stored{ID: uuid.NewV7().String(), Note: note, Content: content})
}

// KeptForecasts returns the kept forecasts, newest first.
func (s *Service) KeptForecasts(ctx context.Context, scope space.Scope) ([]Kept, error) {
	if !scope.Can(space.View) {
		return nil, space.ErrForbidden
	}
	stored, err := s.archive.KeptForecasts(ctx, scope)
	if err != nil {
		return nil, err
	}
	out := []Kept{}
	for _, one := range stored {
		k, err := readKept(one)
		if err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, nil
}

// Forget deletes a kept forecast.
func (s *Service) Forget(ctx context.Context, scope space.Scope, id string) error {
	if !scope.CanAsPerson(space.Post) {
		return space.ErrForbidden
	}
	return s.archive.ForgetForecast(ctx, scope, id)
}

// Checked is a line of a kept forecast beside what happened.
type Checked struct {
	Row // as kept; only Now for a category that was not in the forecast
	// Now is what happened by now in each month, as the monthly reports say.
	Now budget.Year
	// Sums are of the compared months.
	Sums Sums
}

// Sums are the estimates as kept and what happened.
type Sums struct {
	Planned, Usual *money.Amount
	Happened       money.Amount
}

// CheckedMonth says whether a month can be compared.
type CheckedMonth struct {
	Month string
	Open  bool // when the forecast was kept
	Over  bool // now
	// Missing accounts are not recorded completely now.
	Missing []string
	// Compared months were open when kept and are over and recorded now.
	Compared bool
}

// Check compares a kept forecast with what happened since.
type Check struct {
	Kept   Kept
	Today  ledger.Date
	Months []CheckedMonth
	Rows   []Checked
	Totals struct{ Income, Expenses, Sent, Received, Left Checked }
	// Unconverted currencies have no rate now in a compared month.
	Unconverted []string
}

// CheckKept puts a kept forecast beside the monthly reports of today. Complete
// has months that are over although the records do not show it.
func (s *Service) CheckKept(ctx context.Context, scope space.Scope, id string, today ledger.Date, complete []string) (Check, error) {
	if !scope.Can(space.View) {
		return Check{}, space.ErrForbidden
	}
	if _, err := ledger.ParseDate(string(today)); err != nil {
		return Check{}, err
	}
	stored, err := s.archive.KeptForecast(ctx, scope, id)
	if err != nil {
		return Check{}, err
	}
	k, err := readKept(stored)
	if err != nil {
		return Check{}, err
	}
	f := k.Forecast
	out := Check{Kept: k, Today: today, Unconverted: []string{}}
	for _, m := range complete {
		if !slices.ContainsFunc(f.Months, func(one Month) bool { return one.Month == m && m < string(today[:7]) }) {
			return Check{}, ErrSettings
		}
	}
	zero, err := money.New(0, f.Currency)
	if err != nil {
		return Check{}, err
	}
	accounts, err := s.ledger.Accounts(ctx, scope)
	if err != nil {
		return Check{}, err
	}
	records, err := s.ledger.Records(ctx, scope)
	if err != nil {
		return Check{}, err
	}
	known, parent := map[string]ledger.Account{}, map[string]string{}
	for _, a := range accounts {
		known[a.ID], parent[a.ID] = a, a.ParentID
	}

	for _, m := range f.Months {
		c := CheckedMonth{Month: m.Month, Open: m.Open, Over: m.Month < string(today[:7]), Missing: []string{}}
		if c.Over {
			for _, id := range k.Accounts {
				a, ok := known[id]
				r := records[id]
				if !ok || a.Closed && r.Last != "" && m.Month > string(r.Last[:7]) {
					continue // its silence is no gap
				}
				if !r.Cover(m.Month) {
					c.Missing = append(c.Missing, id)
				}
			}
		}
		c.Compared = c.Open && c.Over && (len(c.Missing) == 0 || slices.Contains(complete, m.Month))
		out.Months = append(out.Months, c)
	}

	var empty budget.Year
	for i := range empty {
		empty[i] = zero
	}
	start := func(r Row) Checked { return Checked{Row: r, Now: empty} }
	rows, at := []Checked{}, map[string]int{}
	for _, r := range f.Rows {
		at[r.key()] = len(rows)
		rows = append(rows, start(r))
	}
	row := func(key string) *Checked { // a main category stands for its subcategories, as in the forecast
		if _, ok := at[key]; !ok {
			if _, ok := at[parent[key]]; ok {
				key = parent[key]
			}
		}
		if _, ok := at[key]; !ok {
			r := Row{CategoryID: key, Happened: empty}
			if key == string(budget.Sent) || key == string(budget.Received) {
				r.CategoryID, r.Movement = "", budget.Movement(key)
			}
			at[key] = len(rows)
			rows = append(rows, start(r))
		}
		return &rows[at[key]]
	}
	totals := []*Checked{&out.Totals.Income, &out.Totals.Expenses, &out.Totals.Sent, &out.Totals.Received, &out.Totals.Left}
	for i, r := range f.Totals.named() {
		*totals[i] = start(*r)
	}
	add := func(to *money.Amount, by money.Amount) (err error) {
		*to, err = to.Add(by)
		return err
	}
	for i, m := range out.Months {
		if m.Month > string(today[:7]) {
			continue
		}
		report, err := s.ledger.MonthIn(ctx, scope, m.Month, f.Currency)
		if err != nil {
			return Check{}, err
		}
		if m.Compared {
			for _, t := range report.Unconverted {
				if !slices.Contains(out.Unconverted, t.Currency) {
					out.Unconverted = append(out.Unconverted, t.Currency)
				}
			}
		}
		for _, part := range report.Categories {
			if err := add(&row(part.CategoryID).Now[i], part.Amount); err != nil {
				return Check{}, err
			}
		}
		for key, amount := range map[budget.Movement]money.Amount{budget.Sent: report.Sent, budget.Received: report.Received} {
			if amount.Sign() != 0 {
				if err := add(&row(string(key)).Now[i], amount); err != nil {
					return Check{}, err
				}
			}
		}
		left, err := report.Received.Sub(report.Sent)
		if err == nil {
			left, err = left.Add(report.Net)
		}
		if err != nil {
			return Check{}, err
		}
		for j, amount := range []money.Amount{report.Income, report.Expenses, report.Sent, report.Received, left} {
			totals[j].Now[i] = amount
		}
	}
	slices.Sort(out.Unconverted)

	sum := func(y *budget.Year) (*money.Amount, error) {
		if y == nil {
			return nil, nil
		}
		total := zero
		for i, m := range out.Months {
			if m.Compared {
				if err := add(&total, y[i]); err != nil {
					return nil, err
				}
			}
		}
		return &total, nil
	}
	compare := func(c *Checked) (err error) {
		if c.Sums.Planned, err = sum(c.Planned); err != nil {
			return err
		}
		if c.Sums.Usual, err = sum(c.Usual); err != nil {
			return err
		}
		happened, err := sum(&c.Now)
		if err == nil {
			c.Sums.Happened = *happened
		}
		return err
	}
	// Categories that the forecast did not have come last, in their order.
	order := map[string]int{}
	for i, a := range accounts {
		order[a.ID] = i
	}
	position := func(c Checked) int {
		if c.Movement != "" {
			return len(accounts)
		}
		return order[c.CategoryID]
	}
	slices.SortStableFunc(rows[len(f.Rows):], func(a, b Checked) int {
		return cmp.Or(cmp.Compare(position(a), position(b)), cmp.Compare(a.Movement, b.Movement))
	})
	for i := range rows {
		if err := compare(&rows[i]); err != nil {
			return Check{}, err
		}
	}
	for _, t := range totals {
		if err := compare(t); err != nil {
			return Check{}, err
		}
	}
	out.Rows = rows
	return out, nil
}
