package forecast

import (
	"context"
	"slices"
	"time"

	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/money"
	"github.com/pblumer/moolah/internal/space"
)

// TrendMonths are shown; each has the same month of the year before beside it.
const TrendMonths = 24

// Trend has what the monthly reports say about two years. It calculates
// nothing else: no average, no line through the months.
type Trend struct {
	Today    ledger.Date
	Currency string
	// CategoryID is empty for all income and expenses.
	CategoryID string
	// Months are oldest first. The last one is that of today, so it is not over.
	Months []string
	Lines  []TrendLine
	// Unconverted are months whose amounts in other currencies have no rate, so
	// they are missing.
	Unconverted []string
}

// TrendLine is income, expenses, what is left of them, or a category with its
// subcategories. Amounts are positive for both income and expenses.
type TrendLine struct {
	Key        string // "income", "expenses", "left" or the category
	Amounts    []money.Amount
	YearBefore []money.Amount // the same months a year earlier
	// Year has the twelve months before that of today, and Before the twelve
	// before them.
	Year, Before money.Amount
}

// Trend reads the monthly reports of three years in the currency of the
// space. An empty category means all income and expenses.
func (s *Service) Trend(ctx context.Context, scope space.Scope, category string, today ledger.Date) (Trend, error) {
	if !scope.Can(space.View) {
		return Trend{}, space.ErrForbidden
	}
	if today == "" {
		today = ledger.Date(time.Now().Format(time.DateOnly))
	}
	if _, err := ledger.ParseDate(string(today)); err != nil {
		return Trend{}, err
	}
	about, err := s.spaces.Get(ctx, scope)
	if err != nil {
		return Trend{}, err
	}
	accounts, err := s.ledger.Accounts(ctx, scope)
	if err != nil {
		return Trend{}, err
	}
	keys := []string{"income", "expenses", "left"}
	inside := map[string]bool{} // the category and those below it
	if category != "" {
		at := slices.IndexFunc(accounts, func(a ledger.Account) bool { return a.ID == category })
		if at < 0 || accounts[at].Type != ledger.Income && accounts[at].Type != ledger.Expense {
			return Trend{}, ledger.ErrAccount
		}
		keys, inside[category] = []string{category}, true
		for grown := true; grown; {
			grown = false
			for _, a := range accounts {
				if inside[a.ParentID] && !inside[a.ID] {
					inside[a.ID], grown = true, true
				}
			}
		}
	}

	start, err := time.Parse(time.DateOnly, string(today[:8])+"01")
	if err != nil {
		return Trend{}, err
	}
	zero, err := money.New(0, about.Currency)
	if err != nil {
		return Trend{}, err
	}
	const read = TrendMonths + 12
	names := make([]string, read)
	values := make([][]money.Amount, len(keys))
	for i := range values {
		values[i] = make([]money.Amount, read)
	}
	out := Trend{Today: today, Currency: about.Currency, CategoryID: category, Unconverted: []string{}}
	for i := range read {
		names[i] = start.AddDate(0, i+1-read, 0).Format("2006-01")
		report, err := s.ledger.MonthIn(ctx, scope, names[i], about.Currency)
		if err != nil {
			return Trend{}, err
		}
		if len(report.Unconverted) > 0 {
			out.Unconverted = append(out.Unconverted, names[i])
		}
		if category == "" {
			values[0][i], values[1][i], values[2][i] = report.Income, report.Expenses, report.Net
			continue
		}
		sum := zero
		for _, part := range report.Categories {
			if inside[part.CategoryID] {
				if sum, err = sum.Add(part.Amount); err != nil {
					return Trend{}, err
				}
			}
		}
		values[0][i] = sum
	}
	out.Months = names[read-TrendMonths:]
	total := func(amounts []money.Amount) (sum money.Amount, err error) {
		sum = zero
		for _, a := range amounts {
			if sum, err = sum.Add(a); err != nil {
				return sum, err
			}
		}
		return sum, nil
	}
	for i, key := range keys {
		line := TrendLine{Key: key, Amounts: values[i][read-TrendMonths:], YearBefore: values[i][read-TrendMonths-12 : read-12]}
		if line.Year, err = total(values[i][read-13 : read-1]); err != nil {
			return Trend{}, err
		}
		if line.Before, err = total(values[i][read-25 : read-13]); err != nil {
			return Trend{}, err
		}
		out.Lines = append(out.Lines, line)
	}
	return out, nil
}
