package budget

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/money"
	"github.com/pblumer/moolah/internal/space"
)

// ErrOutside is for a month that the budget does not have.
var ErrOutside = errors.New("the budget does not have this month")

// Values compares what was planned with what happened. Difference is the
// actual amount less the planned one.
type Values struct{ Planned, Actual, Difference money.Amount }

// Pair has the values of the month and those from the first month of the
// budget until the end of this one. Nothing is carried over: the second is the
// sum of the months.
type Pair struct{ Month, ToDate Values }

// Row compares one line, or a category without one.
type Row struct {
	CategoryID string
	Movement   Movement
	Budgeted   bool
	Pair
}

// Flow adds up amounts in one currency.
type Flow struct{ Income, Expenses, Sent, Received money.Amount }

// Missing is what has no exchange rate and is therefore not in the rows.
type Missing struct {
	Currency      string
	Month, ToDate Flow
}

// Comparison is in the currency of the budget. It is complete if nothing is
// missing.
type Comparison struct {
	First, Month string
	Currency     string
	// Rows has all lines, then everything else that happened.
	Rows                                   []Row
	Income, Expenses, Sent, Received, Left Pair
	Missing                                []Missing
}

// sides collects planned and actual amounts of one row.
type sides struct{ planned, actual [2]money.Amount } // month and to date

func (s *sides) pair() (p Pair, err error) {
	for i, v := range []*Values{&p.Month, &p.ToDate} {
		v.Planned, v.Actual = s.planned[i], s.actual[i]
		if v.Difference, err = v.Actual.Add(v.Planned.Neg()); err != nil {
			return Pair{}, err
		}
	}
	return p, nil
}

// increase adds an amount to the year to date and, for the last month, also to
// the month.
func increase(to *[2]money.Amount, by money.Amount, last bool) (err error) {
	if last {
		if to[0], err = to[0].Add(by); err != nil {
			return err
		}
	}
	to[1], err = to[1].Add(by)
	return err
}

func (s *sides) add(other *sides, reverse bool) (err error) {
	for i := range 2 {
		planned, actual := other.planned[i], other.actual[i]
		if reverse {
			planned, actual = planned.Neg(), actual.Neg()
		}
		if s.planned[i], err = s.planned[i].Add(planned); err != nil {
			return err
		}
		if s.actual[i], err = s.actual[i].Add(actual); err != nil {
			return err
		}
	}
	return nil
}

// missed has income, expenses, sent and received, each for month and year.
type missed [4][2]money.Amount

func addMissing(all map[string]*missed, t ledger.Totals, last bool) error {
	m := all[t.Currency]
	if m == nil {
		zero, err := money.New(0, t.Currency)
		if err != nil {
			return err
		}
		m = &missed{{zero, zero}, {zero, zero}, {zero, zero}, {zero, zero}}
		all[t.Currency] = m
	}
	for i, amount := range []money.Amount{t.Income, t.Expenses, t.Sent, t.Received} {
		if err := increase(&m[i], amount, last); err != nil {
			return err
		}
	}
	return nil
}

// until lists the months from the first one of a budget to the wanted one.
func until(first, wanted string) (out []string, err error) {
	if _, err := ledger.ParseDate(wanted + "-01"); err != nil {
		return nil, ErrOutside
	}
	start, err := time.Parse(time.DateOnly, first+"-01")
	if err != nil {
		return nil, err
	}
	for i := range Months {
		name := start.AddDate(0, i, 0).Format("2006-01")
		if out = append(out, name); name == wanted {
			return out, nil
		}
	}
	return nil, ErrOutside
}

// Compare shows how a month and the months of the budget before it went.
func (s *Service) Compare(ctx context.Context, scope space.Scope, id, month string) (Comparison, error) {
	r, err := s.store.BudgetRevision(ctx, scope, id)
	if err != nil {
		return Comparison{}, err
	}
	months, err := until(r.First, month)
	if err != nil {
		return Comparison{}, err
	}
	categories, reports, err := s.happened(ctx, scope, r, months)
	if err != nil {
		return Comparison{}, err
	}
	return compare(r, categories, months, reports)
}

// Months compares each month of the budget.
func (s *Service) Months(ctx context.Context, scope space.Scope, id string) ([]Comparison, error) {
	r, err := s.store.BudgetRevision(ctx, scope, id)
	if err != nil {
		return nil, err
	}
	months := monthsFrom(r.First, Months)
	categories, reports, err := s.happened(ctx, scope, r, months)
	if err != nil {
		return nil, err
	}
	out := make([]Comparison, len(months))
	for i := range months {
		if out[i], err = compare(r, categories, months[:i+1], reports[:i+1]); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// happened loads the categories and the report of each month.
func (s *Service) happened(ctx context.Context, scope space.Scope, r Revision, months []string) (map[string]ledger.Account, []ledger.Month, error) {
	categories, err := s.categories(ctx, scope)
	if err != nil {
		return nil, nil, err
	}
	reports := make([]ledger.Month, len(months))
	for i, name := range months {
		if reports[i], err = s.ledger.MonthIn(ctx, scope, name, r.Currency); err != nil {
			return nil, nil, err
		}
	}
	return categories, reports, nil
}

// compare looks at the last of the months, and at all of them together.
func compare(r Revision, categories map[string]ledger.Account, months []string, reports []ledger.Month) (Comparison, error) {
	zero, err := money.Restore(0, r.Currency, r.Scale)
	if err != nil {
		return Comparison{}, err
	}
	empty := func() *sides { return &sides{[2]money.Amount{zero, zero}, [2]money.Amount{zero, zero}} }

	// By category or movement
	rows := map[string]*sides{}
	for _, l := range r.Lines {
		row := empty()
		for i := range months {
			if err := increase(&row.planned, l.Amounts[i], i == len(months)-1); err != nil {
				return Comparison{}, err
			}
		}
		rows[l.CategoryID+string(l.Movement)] = row
	}
	happened := func(key string, amount money.Amount, last bool) error {
		if rows[key] == nil {
			// The line of a main category covers its subcategories.
			if parent := categories[key].ParentID; parent != "" && rows[parent] != nil {
				key = parent
			} else {
				rows[key] = empty()
			}
		}
		return increase(&rows[key].actual, amount, last)
	}
	budgeted := slices.Collect(maps.Keys(rows))
	missing := map[string]*missed{}
	for i, report := range reports {
		last := i == len(months)-1
		for _, part := range report.Categories {
			if err := happened(part.CategoryID, part.Amount, last); err != nil {
				return Comparison{}, err
			}
		}
		for key, amount := range map[Movement]money.Amount{Sent: report.Sent, Received: report.Received} {
			if amount.Sign() == 0 {
				continue
			}
			if err := happened(string(key), amount, last); err != nil {
				return Comparison{}, err
			}
		}
		for _, t := range report.Unconverted {
			if err := addMissing(missing, t, last); err != nil {
				return Comparison{}, err
			}
		}
	}

	out := Comparison{First: r.First, Month: months[len(months)-1], Currency: r.Currency}
	totals := [4]*sides{empty(), empty(), empty(), empty()} // income, expenses, sent, received
	left := empty()
	for _, key := range append(budgeted, slices.Collect(maps.Keys(rows))...) {
		row := rows[key]
		if row == nil {
			continue // done
		}
		delete(rows, key)
		pair, err := row.pair()
		if err != nil {
			return Comparison{}, err
		}
		movement, category := Movement(key), ""
		if movement != Sent && movement != Received {
			movement, category = "", key
		}
		out.Rows = append(out.Rows, Row{category, movement, slices.Contains(budgeted, key), pair})
		total, comes := totals[1], false
		switch {
		case movement == Sent:
			total = totals[2]
		case movement == Received:
			total, comes = totals[3], true
		case categories[category].Type == ledger.Income:
			total, comes = totals[0], true
		}
		for _, sum := range []struct {
			to      *sides
			reverse bool
		}{{total, false}, {left, !comes}} {
			if err := sum.to.add(row, sum.reverse); err != nil {
				return Comparison{}, err
			}
		}
	}
	slices.SortFunc(out.Rows, func(a, b Row) int {
		if a.Budgeted != b.Budgeted {
			if a.Budgeted {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(a.CategoryID, b.CategoryID), cmp.Compare(a.Movement, b.Movement))
	})
	for i, to := range []*Pair{&out.Income, &out.Expenses, &out.Sent, &out.Received} {
		if *to, err = totals[i].pair(); err != nil {
			return Comparison{}, err
		}
	}
	if out.Left, err = left.pair(); err != nil {
		return Comparison{}, err
	}
	for _, currency := range slices.Sorted(maps.Keys(missing)) {
		m := missing[currency]
		out.Missing = append(out.Missing, Missing{currency,
			Flow{m[0][0], m[1][0], m[2][0], m[3][0]}, Flow{m[0][1], m[1][1], m[2][1], m[3][1]}})
	}
	return out, nil
}
