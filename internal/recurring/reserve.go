package recurring

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/money"
	"github.com/pblumer/moolah/internal/space"
)

// Reserve is what to set aside for an expense that comes less often than
// monthly. It is a view beside the balance: the payment still leaves the
// account in full on its day. See ADR-0014.
type Reserve struct {
	Known
	// Previous is the due day before Next.
	Previous ledger.Date
	// Next is the due day that is not paid yet. It is before today if the
	// payment is late or not recorded yet.
	Next ledger.Date
	// Expected is the amount of one payment.
	Expected money.Amount
	// Monthly is the largest of the equal parts; together they are Expected.
	Monthly money.Amount
	// Months is how many parts should be set aside by today.
	Months int
	// Now is what should be there today.
	Now money.Amount
}

// ReserveTotal adds the reserves of a currency.
type ReserveTotal struct {
	Monthly, Now money.Amount
}

// Reserves is everything that is set aside, in the currencies of the payments.
type Reserves struct {
	Today    ledger.Date
	Reserves []Reserve
	Totals   []ReserveTotal
}

// Reserve calculates for a confirmed payment and a day that was checked before.
// A payment settles the due day closest to it, so one paid early moves the next
// due day on.
//
// The next due day is the last one until today if it is not paid and either it
// is today or an earlier one was paid; otherwise it is the first one after that
// is not paid. A payment without any recorded one is not taken as late.
func (k Known) Reserve(today ledger.Date) (Reserve, bool) {
	if k.Interval < 2 {
		return Reserve{}, false
	}
	t, err := time.Parse(time.DateOnly, string(today))
	if err != nil {
		return Reserve{}, false
	}
	first := time.Date(t.Year(), t.Month()-time.Month(3*k.Interval), 1, 0, 0, 0, 0, time.UTC)
	last := time.Date(t.Year(), t.Month()+time.Month(2*k.Interval+1), 1, 0, 0, 0, 0, time.UTC)
	dates := k.Dates(ledger.Date(first.Format(time.DateOnly)), ledger.Date(last.Format(time.DateOnly)))
	until := -1 // the last due day until today
	for i, d := range dates {
		if d.Due <= today {
			until = i
		}
	}
	if until < 1 {
		return Reserve{}, false // cannot happen with the range above
	}
	next := -1
	if earlier := slices.ContainsFunc(dates[:until], func(d Dated) bool { return d.Paid != nil }); dates[until].Paid == nil && (dates[until].Due == today || earlier) {
		next = until
	} else {
		for i := until + 1; i < len(dates); i++ {
			if dates[i].Paid == nil {
				next = i
				break
			}
		}
	}
	if next < 1 {
		return Reserve{}, false // paid long ahead
	}
	amount, _ := k.Expects()
	weights := make([]int64, k.Interval)
	for i := range weights {
		weights[i] = 1
	}
	parts, err := amount.Allocate(weights)
	if err != nil {
		return Reserve{}, false
	}
	r := Reserve{Known: k, Previous: dates[next-1].Due, Next: dates[next].Due, Expected: amount, Monthly: parts[0]}
	// One part is set aside each month on the day of the payment, the last one
	// on the next due day.
	monthly := Schedule{Interval: 1, Due: k.Due}
	r.Months = max(0, min(len(monthly.Between(r.Previous, today))-1, k.Interval)) // none after one paid early
	r.Now, _ = amount.Sub(amount)
	for _, p := range parts[:r.Months] {
		if r.Now, err = r.Now.Add(p); err != nil {
			return Reserve{}, false
		}
	}
	return r, true
}

// Reserves lists confirmed expenses that come less often than monthly.
func (s *Service) Reserves(ctx context.Context, scope space.Scope, today ledger.Date) (Reserves, error) {
	if today == "" {
		today = ledger.Date(s.now().Format(time.DateOnly))
	}
	o, err := s.Overview(ctx, scope, today)
	if err != nil {
		return Reserves{}, err
	}
	accounts, err := s.ledger.Accounts(ctx, scope)
	if err != nil {
		return Reserves{}, err
	}
	expense := map[string]bool{}
	for _, a := range accounts {
		expense[a.ID] = a.Type == ledger.Expense && !a.Closed
	}
	out := Reserves{Today: today}
	totals := map[string]*ReserveTotal{}
	for _, k := range o.Confirmed {
		if !expense[k.CategoryID] {
			continue
		}
		r, ok := k.Reserve(today)
		if !ok {
			continue
		}
		out.Reserves = append(out.Reserves, r)
		currency := r.Expected.Currency()
		total := totals[currency]
		if total == nil {
			totals[currency] = &ReserveTotal{r.Monthly, r.Now}
			continue
		}
		if total.Monthly, err = total.Monthly.Add(r.Monthly); err != nil {
			return Reserves{}, err
		}
		if total.Now, err = total.Now.Add(r.Now); err != nil {
			return Reserves{}, err
		}
	}
	slices.SortStableFunc(out.Reserves, func(a, b Reserve) int {
		return cmp.Or(cmp.Compare(a.Next, b.Next), cmp.Compare(a.Counterparty, b.Counterparty))
	})
	for _, t := range totals {
		out.Totals = append(out.Totals, *t)
	}
	slices.SortFunc(out.Totals, func(a, b ReserveTotal) int { return cmp.Compare(a.Monthly.Currency(), b.Monthly.Currency()) })
	return out, nil
}
