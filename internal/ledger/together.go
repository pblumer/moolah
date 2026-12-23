package ledger

import (
	"context"
	"slices"

	"github.com/pblumer/moolah/internal/money"
	"github.com/pblumer/moolah/internal/space"
)

// WorthIn is Worth in another currency than that of the space, with the rates
// of the space.
func (s *Service) WorthIn(ctx context.Context, scope space.Scope, date Date, currency string) (Worth, error) {
	if _, err := ParseDate(string(date)); err != nil {
		return Worth{}, err
	}
	conv, err := s.converterTo(ctx, scope, date, currency)
	if err != nil {
		return Worth{}, err
	}
	accounts, err := s.store.Accounts(ctx, scope)
	if err != nil {
		return Worth{}, err
	}
	balances, err := s.store.Balances(ctx, scope, accountIDs(accounts, Account.holdsMoney), date)
	if err != nil {
		return Worth{}, err
	}
	return conv.worth(accounts, balances[0], date)
}

// MonthAmong is MonthIn for a report over several spaces: movements between
// them are left out of what was sent and received. That needs the same amount
// on both sides within the month; otherwise both stay visible. The person
// must have access to all of them, which their scopes prove.
func (s *Service) MonthAmong(ctx context.Context, scope space.Scope, among []space.Scope, month, currency string) (Month, error) {
	for _, other := range among {
		if other.PersonID() != scope.PersonID() || !other.CanAsPerson(space.View) {
			return Month{}, space.ErrForbidden
		}
	}
	if !scope.CanAsPerson(space.View) {
		return Month{}, space.ErrForbidden
	}
	out, err := s.MonthIn(ctx, scope, month, currency)
	if err != nil {
		return Month{}, err
	}
	first, last, err := monthDays(month)
	if err != nil {
		return Month{}, err
	}
	inner, err := s.store.InnerMovements(ctx, scope, among, first, last)
	if err != nil || len(inner) == 0 {
		return out, err
	}
	conv, err := s.converterTo(ctx, scope, last, currency)
	if err != nil {
		return Month{}, err
	}
	for _, p := range inner {
		// The same steps as in the report, so that exactly this is taken out.
		target := &out.Totals
		amount, ok, err := conv.convert(p.Amount, p.Date)
		if err != nil {
			return Month{}, err
		}
		if !ok {
			i := slices.IndexFunc(out.Unconverted, func(t Totals) bool { return t.Currency == p.Amount.Currency() })
			if i < 0 {
				continue // booked between the two questions
			}
			target, amount = &out.Unconverted[i], p.Amount
		}
		total, by := &target.Received, amount
		if p.Kind == Sent {
			total, by = &target.Sent, amount.Neg()
		}
		if err := increase(total, by); err != nil {
			return Month{}, err
		}
	}
	out.Unconverted = slices.DeleteFunc(out.Unconverted, func(t Totals) bool {
		return len(t.Categories) == 0 && t.Sent.Sign() == 0 && t.Received.Sign() == 0
	})
	return out, nil
}

// Sum adds up reports that are all in one currency, without categories, which
// every space has of its own.
func Sum(currency string, reports []Totals) (Totals, error) {
	zero, err := money.New(0, currency)
	if err != nil {
		return Totals{}, err
	}
	sum := Totals{Currency: currency, Income: zero, Expenses: zero, Net: zero, Sent: zero, Received: zero}
	for _, r := range reports {
		for _, part := range []struct {
			total *money.Amount
			by    money.Amount
		}{{&sum.Income, r.Income}, {&sum.Expenses, r.Expenses}, {&sum.Net, r.Net}, {&sum.Sent, r.Sent}, {&sum.Received, r.Received}} {
			if err := increase(part.total, part.by); err != nil {
				return Totals{}, err
			}
		}
	}
	return sum, nil
}
