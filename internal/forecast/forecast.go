// Package forecast estimates how twelve months will end. It only reads and
// calculates: nothing here is a transaction or changes a budget. See ADR-0014.
package forecast

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"

	"github.com/pblumer/moolah/internal/budget"
	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/money"
	"github.com/pblumer/moolah/internal/recurring"
	"github.com/pblumer/moolah/internal/space"
)

const (
	// method counts the ways of calculating. Change it with the result.
	method = 1
	// nearby is how many days around the twelve months to look for payments that
	// were early or late.
	nearby = 100
)

// ErrSettings is for months that cannot be chosen.
var ErrSettings = errors.New("a forecast begins at most eleven months ago, and only its past months can be complete")

// Settings are what a person can choose.
type Settings struct {
	Today ledger.Date `json:"today"`
	// First is the first of twelve months. Without it, they are those of the
	// budget, or of the year of the space.
	First string `json:"first_month"`
	// Complete has past months that are over although the records do not show it.
	Complete []string `json:"complete"`
}

// Month says what is known about one of the twelve.
type Month struct {
	Month string
	// Open months are not over, or not recorded completely. Something is still
	// expected in them.
	Open bool
	// Missing accounts are the reason why a past month is not complete.
	Missing []string
	// Budgeted is whether an adopted budget has the month.
	Budgeted bool
}

// Row is a category or movement. Planned and Usual are estimates for each
// month: what happened in those that are over, and for the others also what is
// expected. They are nil if they cannot be calculated.
type Row struct {
	CategoryID     string
	Movement       budget.Movement
	Budget         *budget.Year // what was planned, if all months have a budget
	Happened       budget.Year
	Planned, Usual *budget.Year
	// Due are recurring payments until the end of this month that did not
	// arrive yet.
	Due []Due
}

// Due is a recurring payment that is still expected.
type Due struct {
	RecurringID, Counterparty string
	Date                      ledger.Date
	Amount                    money.Amount
}

// Totals add up the rows.
type Totals struct{ Income, Expenses, Sent, Received, Left Row }

// Missing has no exchange rate and is therefore not in the rows.
type Missing struct {
	Currency string
	budget.Flow
}

// Forecast has facts and estimates for twelve months.
type Forecast struct {
	Method   int
	Settings Settings // as used
	Currency string
	Months   []Month // twelve
	Rows     []Row   // in the order of the categories
	Totals   Totals
	Missing  []Missing
	// Basis explains what is usual. It has no lines without a complete month.
	Basis budget.Proposal
}

// Ledger knows the categories and what happened.
type Ledger interface {
	Accounts(ctx context.Context, scope space.Scope) ([]ledger.Account, error)
	MonthIn(ctx context.Context, scope space.Scope, month, currency string) (ledger.Month, error)
	Converted(ctx context.Context, scope space.Scope, a money.Amount, day ledger.Date, currency string) (money.Amount, bool, error)
	ConvertedAll(ctx context.Context, scope space.Scope, amounts []money.Amount, day ledger.Date, currency string) ([]money.Amount, bool, error)
	Records(ctx context.Context, scope space.Scope) (map[string]ledger.Records, error)
}

// Budgets knows the plans, and what is usual.
type Budgets interface {
	Budgets(ctx context.Context, scope space.Scope) ([]budget.Budget, error)
	Revision(ctx context.Context, scope space.Scope, id string) (budget.Revision, error)
	Start(ctx context.Context, scope space.Scope, operation, first, copyID string) (budget.Revision, error)
	Save(ctx context.Context, scope space.Scope, id string, version int64, in []budget.LineInput) (budget.Revision, error)
	Usual(ctx context.Context, scope space.Scope, in budget.Settings, currency string) (budget.Usual, error)
}

// Spaces knows the currency and the first month of the year.
type Spaces interface {
	Get(ctx context.Context, scope space.Scope) (space.Space, error)
}

// Service implements the use cases.
type Service struct {
	ledger    Ledger
	budgets   Budgets
	spaces    Spaces
	cash      Cash
	transfers Transfers
	scenarios Scenarios
	archive   Archive
}

// NewService returns a service that reads from others.
func NewService(accounts Ledger, budgets Budgets, spaces Spaces, cash Cash, transfers Transfers, scenarios Scenarios, archive Archive) *Service {
	return &Service{accounts, budgets, spaces, cash, transfers, scenarios, archive}
}

// due is a recurring payment with the month in which it is due and the one in
// which it was paid, as positions in the twelve months. Others are -1.
type due struct {
	Due
	category       string
	month, settled int
	paid           bool
	value          money.Amount // of the payment
	account        string       // that paid last, if known
	original       money.Amount // in its own currency
}

// facts are all that a forecast depends on.
type facts struct {
	settings Settings
	currency string
	zero     money.Amount
	names    []string // of the twelve months
	now      int      // position of the current month
	accounts []ledger.Account
	reports  []ledger.Month
	plans    [budget.Months]map[string]money.Amount // by line; nil without a budget
	usual    map[string]budget.Year                 // by line; nil if unknown
	scenario []effect                               // applied to open months
	// changed collects what the scenario changed, by line, for the planned and
	// the usual estimate.
	changed map[string]*[2]budget.Year
	basis   budget.Proposal
	dues    []due
}

// Year calculates the forecast of twelve months. It records nothing.
func (s *Service) Year(ctx context.Context, scope space.Scope, in Settings) (Forecast, error) {
	f, err := s.facts(ctx, scope, in)
	if err != nil {
		return Forecast{}, err
	}
	return f.calculate()
}

func (s *Service) facts(ctx context.Context, scope space.Scope, in Settings) (f facts, err error) {
	if _, err := ledger.ParseDate(string(in.Today)); err != nil {
		return f, err
	}
	about, err := s.spaces.Get(ctx, scope)
	if err != nil {
		return f, err
	}
	budgets, err := s.budgets.Budgets(ctx, scope)
	if err != nil {
		return f, err
	}
	current := string(in.Today[:7])
	f.currency = about.Currency
	if in.First == "" {
		in.First = yearOf(current, about.FiscalYearStartMonth)
		for _, b := range budgets {
			if slices.Contains(twelve(b.First), current) && adopted(b) != "" {
				in.First = b.First
			}
		}
	}
	if _, err := ledger.ParseDate(in.First + "-01"); err != nil {
		return f, ErrSettings
	}
	f.names = twelve(in.First)
	if f.now = slices.Index(f.names, current); f.now < 0 {
		return f, ErrSettings
	}
	for _, m := range in.Complete {
		if i := slices.Index(f.names, m); i < 0 || i >= f.now {
			return f, ErrSettings
		}
	}
	complete := append([]string{}, in.Complete...)
	slices.Sort(complete)
	in.Complete = slices.Compact(complete)
	f.settings = in

	// The budget of these months decides about the currency.
	for _, b := range budgets {
		if b.First == in.First && adopted(b) != "" {
			f.currency = b.Currency
		}
	}
	if f.zero, err = money.New(0, f.currency); err != nil {
		return f, err
	}
	wanted := budget.Settings{Today: in.Today, First: in.First}
	for _, b := range budgets {
		id, months := adopted(b), twelve(b.First)
		if id == "" || b.Currency != f.currency || months[0] > f.names[budget.Months-1] || months[budget.Months-1] < in.First {
			continue
		}
		r, err := s.budgets.Revision(ctx, scope, id)
		if err != nil {
			return f, err
		}
		for at, m := range months {
			if i := slices.Index(f.names, m); i >= 0 {
				f.plans[i] = map[string]money.Amount{}
				for _, l := range r.Lines {
					f.plans[i][l.CategoryID+string(l.Movement)] = l.Amounts[at]
				}
			}
		}
		if r.Proposal != nil && wanted.LeftOut == nil { // the newest one
			wanted.LeftOut, wanted.Season = r.Proposal.Settings.LeftOut, r.Proposal.Settings.Season
		}
	}

	if f.accounts, err = s.ledger.Accounts(ctx, scope); err != nil {
		return f, err
	}
	for _, m := range f.names {
		report, err := s.ledger.MonthIn(ctx, scope, m, f.currency)
		if err != nil {
			return f, err
		}
		f.reports = append(f.reports, report)
	}
	usual, err := s.budgets.Usual(ctx, scope, wanted, f.currency)
	if err != nil {
		return f, err
	}
	f.basis = usual.Proposal
	if len(f.basis.Settings.Months) > 0 {
		f.usual = map[string]budget.Year{}
		for _, l := range usual.Lines {
			f.usual[l.CategoryID+string(l.Movement)] = l.Amounts
		}
	}
	f.dues, err = s.dues(ctx, scope, f, usual.Known)
	return f, err
}

// dues looks for payments that are due in the twelve months or were paid there.
func (s *Service) dues(ctx context.Context, scope space.Scope, f facts, known []recurring.Known) (out []due, err error) {
	from, to := moved(f.names[0], 0, -nearby), moved(f.names[budget.Months-1], 1, nearby)
	for _, k := range known {
		if i := slices.IndexFunc(f.accounts, func(a ledger.Account) bool { return a.ID == k.CategoryID }); i < 0 || f.accounts[i].Closed || f.accounts[i].Uncategorized {
			continue
		}
		original, _ := k.Expects()
		amount, ok, err := s.ledger.Converted(ctx, scope, original, f.settings.Today, f.currency)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue // the basis names it
		}
		for _, d := range k.Dates(from, to) {
			one := due{Due: Due{k.ID, k.Counterparty, d.Due, amount}, category: k.CategoryID, month: slices.Index(f.names, string(d.Due[:7])), settled: -1,
				original: original}
			if k.Last != nil {
				one.account = k.Last.AccountID
			}
			if d.Paid != nil {
				one.paid, one.settled = true, slices.Index(f.names, string(d.Paid.Date[:7]))
				if one.month == one.settled {
					continue // as expected
				}
				if one.value, ok, err = s.ledger.Converted(ctx, scope, d.Paid.Amount, d.Paid.Date, f.currency); err != nil {
					return nil, err
				} else if !ok {
					continue
				}
			}
			if one.month >= 0 || one.settled >= 0 {
				out = append(out, one)
			}
		}
	}
	return out, nil
}

func adopted(b budget.Budget) string {
	for _, r := range b.Revisions {
		if r.State == budget.Adopted {
			return r.ID
		}
	}
	return ""
}

// twelve expects a month that was checked before.
func twelve(first string) (out []string) {
	for i := range budget.Months {
		out = append(out, string(moved(first, i, 0)[:7]))
	}
	return out
}

// yearOf returns the first month of the year that has the current one.
func yearOf(current string, start int) string {
	for back := range budget.Months {
		if m := moved(current, -back, 0); m[5:7] == ledger.Date(time.Date(2000, time.Month(start), 1, 0, 0, 0, 0, time.UTC).Format("01")) {
			return string(m[:7])
		}
	}
	return current
}

// moved starts at the first day of a month.
func moved(month string, months, days int) ledger.Date {
	t, err := time.Parse(time.DateOnly, month+"-01")
	if err != nil {
		return ledger.Date(month + "-01")
	}
	return ledger.Date(t.AddDate(0, months, days).Format(time.DateOnly))
}

// amounts adds up by category or movement.
type amounts map[string]money.Amount

func (a amounts) add(key string, by money.Amount) (err error) {
	if sum, ok := a[key]; ok {
		by, err = by.Add(sum)
	}
	a[key] = by
	return err
}

// happened has what the monthly report says, by category or movement.
func (f facts) happened(i int) (amounts, error) {
	out, r := amounts{}, f.reports[i]
	for _, part := range r.Categories {
		if err := out.add(part.CategoryID, part.Amount); err != nil {
			return nil, err
		}
	}
	for key, amount := range map[budget.Movement]money.Amount{budget.Sent: r.Sent, budget.Received: r.Received} {
		if amount.Sign() != 0 {
			out[string(key)] = amount
		}
	}
	return out, nil
}

// estimate returns the whole month with what is still expected, by line. A
// month ends with what was planned, or with more if more was spent or has to be
// paid. Nothing else is expected then.
func (f facts) estimate(i int, lines map[string]money.Amount, happened amounts) (amounts, error) {
	parent := map[string]string{}
	for _, a := range f.accounts {
		parent[a.ID] = a.ParentID
	}
	line := func(category string) string { // a main category covers the others
		if _, ok := lines[category]; !ok {
			if _, ok := lines[parent[category]]; ok {
				return parent[category]
			}
		}
		return category
	}
	whole, plan := amounts{}, amounts{}
	for key, amount := range happened {
		if err := whole.add(line(key), amount); err != nil {
			return nil, err
		}
	}
	for key, amount := range lines {
		plan[key] = amount
	}
	for _, d := range f.dues {
		key := line(d.category)
		_, planned := lines[key]
		var err error
		switch {
		case !d.paid && d.month == i && (i <= f.now || !planned):
			err = whole.add(key, d.Amount)
		case d.paid && planned && d.settled == i: // for another month, whose plan does not need it any more
			err = plan.add(key, d.value)
		case d.paid && planned && d.month == i:
			err = plan.add(key, d.value.Neg())
		}
		if err != nil {
			return nil, err
		}
	}
	for key, amount := range plan {
		if sum, ok := whole[key]; amount.Sign() > 0 && (!ok || amount.Minor() > sum.Minor()) {
			whole[key] = amount
		}
	}
	return whole, nil
}

func (f facts) calculate() (Forecast, error) {
	out := Forecast{Method: method, Settings: f.settings, Currency: f.currency, Basis: f.basis}
	var empty budget.Year
	for i := range empty {
		empty[i] = f.zero
	}

	// Which estimates are possible
	all, some := true, false
	for i, name := range f.names {
		m := Month{Month: name, Open: true, Budgeted: f.plans[i] != nil}
		if i < f.now {
			at := slices.IndexFunc(f.basis.Months, func(c budget.MonthChoice) bool { return c.Month == name })
			if at >= 0 {
				m.Open, m.Missing = !f.basis.Months[at].Complete, f.basis.Months[at].Missing
			}
			if slices.Contains(f.settings.Complete, name) {
				m.Open = false
			}
		}
		if m.Open {
			all, some = all && (m.Budgeted || f.usual != nil), some || m.Budgeted
		}
		out.Months = append(out.Months, m)
	}
	planned, usual := all && some, f.usual != nil
	budgeted := !slices.ContainsFunc(f.plans[:], func(p map[string]money.Amount) bool { return p == nil })

	known, order := map[string]ledger.Account{}, map[string]int{}
	for i, a := range f.accounts {
		known[a.ID], order[a.ID] = a, i
	}
	lineOf := f.lines()
	rows := map[string]*Row{}
	row := func(key string) *Row {
		key = lineOf(key)
		if rows[key] == nil {
			r := f.row(empty, budgeted, planned, usual)
			if r.CategoryID = key; key == string(budget.Sent) || key == string(budget.Received) {
				r.CategoryID, r.Movement = "", budget.Movement(key)
			}
			rows[key] = &r
		}
		return rows[key]
	}
	fill := func(i int, from map[string]money.Amount, to func(*Row) *budget.Year) (err error) {
		for key, amount := range from {
			year := to(row(key))
			if year[i], err = year[i].Add(amount); err != nil {
				return err
			}
		}
		return nil
	}
	for i, m := range out.Months {
		happened, err := f.happened(i)
		if err != nil {
			return Forecast{}, err
		}
		if err := fill(i, happened, func(r *Row) *budget.Year { return &r.Happened }); err != nil {
			return Forecast{}, err
		}
		if budgeted {
			if err := fill(i, f.plans[i], func(r *Row) *budget.Year { return r.Budget }); err != nil {
				return Forecast{}, err
			}
		}
		before := map[string]money.Amount{}
		for key, year := range f.usual {
			before[key] = year[i]
		}
		for kind, e := range []struct {
			possible bool
			lines    map[string]money.Amount
			to       func(*Row) *budget.Year
		}{{planned, f.plans[i], func(r *Row) *budget.Year { return r.Planned }}, {usual, before, func(r *Row) *budget.Year { return r.Usual }}} {
			if !e.possible {
				continue
			}
			result := happened
			if m.Open {
				if e.lines == nil {
					e.lines = before // no budget for this month
				}
				if result, err = f.estimate(i, e.lines, happened); err != nil {
					return Forecast{}, err
				}
				if len(f.scenario) > 0 {
					changed, err := f.apply(i, result, happened)
					if err != nil {
						return Forecast{}, err
					}
					for line, by := range changed {
						if f.changed[line] == nil {
							f.changed[line] = &[2]budget.Year{empty, empty}
						}
						f.changed[line][kind][i] = by
					}
				}
			}
			if err := fill(i, result, e.to); err != nil {
				return Forecast{}, err
			}
		}
	}
	for _, d := range f.dues {
		if (planned || usual) && !d.paid && d.month >= 0 && d.month <= f.now && out.Months[d.month].Open {
			r := row(d.category)
			r.Due = append(r.Due, d.Due)
		}
	}

	total := func() Row { return f.row(empty, budgeted, planned, usual) }
	out.Totals = Totals{total(), total(), total(), total(), total()}
	for key, r := range rows {
		slices.SortFunc(r.Due, func(a, b Due) int {
			return cmp.Or(cmp.Compare(a.Date, b.Date), cmp.Compare(a.RecurringID, b.RecurringID))
		})
		to, comes := &out.Totals.Expenses, false
		switch {
		case key == string(budget.Sent):
			to = &out.Totals.Sent
		case key == string(budget.Received):
			to, comes = &out.Totals.Received, true
		case known[key].Type == ledger.Income:
			to, comes = &out.Totals.Income, true
		}
		if err := errors.Join(to.include(*r, false), out.Totals.Left.include(*r, !comes)); err != nil {
			return Forecast{}, err
		}
		out.Rows = append(out.Rows, *r)
	}
	position := func(r Row) int {
		if r.Movement != "" {
			return len(f.accounts)
		}
		return order[r.CategoryID]
	}
	slices.SortFunc(out.Rows, func(a, b Row) int {
		return cmp.Or(cmp.Compare(position(a), position(b)), cmp.Compare(a.Movement, b.Movement))
	})
	var err error
	out.Missing, err = f.missing()
	return out, err
}

// lines returns the row of a category or movement. A main category with a line
// stands for its subcategories everywhere.
func (f facts) lines() func(string) string {
	main, parent := map[string]bool{}, map[string]string{}
	for _, p := range f.plans {
		for key := range p {
			main[key] = true
		}
	}
	for key := range f.usual {
		main[key] = true
	}
	for _, a := range f.accounts {
		parent[a.ID] = a.ParentID
	}
	return func(key string) string {
		if p := parent[key]; p != "" && main[p] {
			return p
		}
		return key
	}
}

// key names a row as lines does.
func (r Row) key() string {
	if r.Movement != "" {
		return string(r.Movement)
	}
	return r.CategoryID
}

func (f facts) row(empty budget.Year, budgeted, planned, usual bool) (r Row) {
	r.Happened = empty
	for _, part := range []struct {
		year   **budget.Year
		wanted bool
	}{{&r.Budget, budgeted}, {&r.Planned, planned}, {&r.Usual, usual}} {
		if part.wanted {
			year := empty
			*part.year = &year
		}
	}
	return r
}

// include adds another row, or takes it away.
func (r *Row) include(other Row, away bool) (err error) {
	for _, pair := range [][2]*budget.Year{{&r.Happened, &other.Happened}, {r.Budget, other.Budget}, {r.Planned, other.Planned}, {r.Usual, other.Usual}} {
		if pair[0] == nil {
			continue
		}
		for i, amount := range pair[1] {
			if away {
				amount = amount.Neg()
			}
			if pair[0][i], err = pair[0][i].Add(amount); err != nil {
				return err
			}
		}
	}
	return nil
}

// missing adds up what has no rate, by currency.
func (f facts) missing() (out []Missing, err error) {
	for _, report := range f.reports {
		for _, t := range report.Unconverted {
			i := slices.IndexFunc(out, func(m Missing) bool { return m.Currency == t.Currency })
			if i < 0 {
				out = append(out, Missing{t.Currency, budget.Flow{Income: t.Income, Expenses: t.Expenses, Sent: t.Sent, Received: t.Received}})
				continue
			}
			for _, sum := range []struct {
				to *money.Amount
				by money.Amount
			}{{&out[i].Income, t.Income}, {&out[i].Expenses, t.Expenses}, {&out[i].Sent, t.Sent}, {&out[i].Received, t.Received}} {
				if *sum.to, err = sum.to.Add(sum.by); err != nil {
					return nil, err
				}
			}
		}
	}
	slices.SortFunc(out, func(a, b Missing) int { return cmp.Compare(a.Currency, b.Currency) })
	return out, nil
}
