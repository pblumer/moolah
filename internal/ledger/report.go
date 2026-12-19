package ledger

import (
	"context"
	"maps"
	"slices"
	"time"

	"github.com/pblumer/moolah/internal/money"
	"github.com/pblumer/moolah/internal/space"
)

// DatedPosting is a posting with what a report needs to know of its entry.
type DatedPosting struct {
	Posting
	Kind EntryKind
	Date Date
}

// Totals are the income and expenses of a period in one currency.
type Totals struct {
	Currency              string
	Income, Expenses, Net money.Amount
	// Movements to and from other spaces are neither income nor expenses.
	Sent, Received money.Amount
	Categories     []Part // income and expenses are both positive
}

// Month is a report in the currency of the space. Every row is rounded before
// it is added, so each total is the sum of its rows.
type Month struct {
	Totals
	// Unconverted has what is missing in the totals because there is no rate,
	// by currency. The report is complete if it is empty.
	Unconverted []Totals
	// Difference is what changed rates and exchanges did to the value of all
	// accounts, with roundings. It is neither income nor expense. It is nil
	// without accounts in other currencies, or if a rate is missing.
	Difference *money.Amount
	// Foreign says whether the space has accounts in other currencies.
	Foreign bool
	Rates   []UsedRate
}

// Worth is the value of all accounts on a day, in the currency of the space.
type Worth struct {
	Date        Date
	Total       money.Amount
	Accounts    map[string]money.Amount // converted; without those lacking a rate
	Unconverted []money.Amount          // sums by currency that are not in Total
	Rates       []UsedRate
}

// collector adds up postings in one currency.
type collector struct {
	totals     Totals
	categories map[string]money.Amount
}

func newCollector(currency string) (*collector, error) {
	zero, err := money.New(0, currency)
	return &collector{Totals{Currency: currency, Income: zero, Expenses: zero, Net: zero, Sent: zero, Received: zero},
		map[string]money.Amount{}}, err
}

func increase(total *money.Amount, by money.Amount) (err error) {
	*total, err = total.Add(by)
	return err
}

func (c *collector) category(id string, amount money.Amount) error {
	if sum, ok := c.categories[id]; ok {
		if err := increase(&amount, sum); err != nil {
			return err
		}
	}
	c.categories[id] = amount
	return nil
}

// movement adds a posting on the clearing account.
func (c *collector) movement(kind EntryKind, amount money.Amount) error {
	if kind == Sent {
		return increase(&c.totals.Sent, amount)
	}
	return increase(&c.totals.Received, amount.Neg())
}

// finish adds up the rows, in the order of the accounts.
func (c *collector) finish(accounts []Account) (Totals, error) {
	t := c.totals
	for _, a := range accounts {
		sum, ok := c.categories[a.ID]
		if !ok || sum.Sign() == 0 {
			continue
		}
		if err := increase(&t.Net, sum.Neg()); err != nil {
			return Totals{}, err
		}
		total := &t.Expenses
		if a.Type == Income {
			total, sum = &t.Income, sum.Neg()
		}
		if err := increase(total, sum); err != nil {
			return Totals{}, err
		}
		t.Categories = append(t.Categories, Part{a.ID, sum})
	}
	return t, nil
}

// Month adds up a month such as "2026-12". Transfers, exchanges and opening
// balances are left out. Other currencies are converted posting by posting
// with the rate of the day of the entry.
func (s *Service) Month(ctx context.Context, scope space.Scope, month string) (Month, error) {
	about, err := s.spaces.Get(ctx, scope)
	if err != nil {
		return Month{}, err
	}
	return s.MonthIn(ctx, scope, month, about.Currency)
}

// MonthIn is the same report in another currency than that of the space, for a
// budget that was made before the space changed it.
func (s *Service) MonthIn(ctx context.Context, scope space.Scope, month, currency string) (Month, error) {
	first, err := ParseDate(month + "-01")
	if err != nil {
		return Month{}, err
	}
	start, err := time.Parse(time.DateOnly, string(first))
	if err != nil {
		return Month{}, err
	}
	before := Date(start.AddDate(0, 0, -1).Format(time.DateOnly))
	last := Date(start.AddDate(0, 1, -1).Format(time.DateOnly))

	conv, err := s.converterTo(ctx, scope, last, currency)
	if err != nil {
		return Month{}, err
	}
	accounts, err := s.store.Accounts(ctx, scope)
	if err != nil {
		return Month{}, err
	}
	sums, err := s.store.CategorySums(ctx, scope, first, last)
	if err != nil {
		return Month{}, err
	}
	movements, err := s.store.MovementSums(ctx, scope, first, last)
	if err != nil {
		return Month{}, err
	}
	home, err := newCollector(conv.home)
	if err != nil {
		return Month{}, err
	}
	for id, amounts := range sums {
		for _, a := range amounts {
			if a.Currency() == conv.home {
				if err := home.category(id, a); err != nil {
					return Month{}, err
				}
			}
		}
	}
	for kind, amounts := range movements {
		for _, a := range amounts {
			if a.Currency() == conv.home {
				if err := home.movement(EntryKind(kind), a); err != nil {
					return Month{}, err
				}
			}
		}
	}

	out := Month{Foreign: slices.ContainsFunc(accounts, func(a Account) bool { return a.holdsMoney() && a.Currency != conv.home })}
	missing := map[string]*collector{}
	if out.Foreign {
		difference, err := s.foreign(ctx, scope, conv, accounts, home, missing, before, first, last)
		if err != nil {
			return Month{}, err
		}
		out.Difference = difference
	}
	if out.Totals, err = home.finish(accounts); err != nil {
		return Month{}, err
	}
	for _, currency := range slices.Sorted(maps.Keys(missing)) {
		t, err := missing[currency].finish(accounts)
		if err != nil {
			return Month{}, err
		}
		out.Unconverted = append(out.Unconverted, t)
	}
	out.Rates = conv.usedRates()
	return out, nil
}

// foreign converts the postings in other currencies into home, or collects
// them in missing. It returns the difference from changed rates if it is known.
//
// The value of the accounts changes by the postings on all other accounts, each
// at the rate of its day. Whatever remains is the difference. In the currency
// of the space itself only exchanges remain.
func (s *Service) foreign(ctx context.Context, scope space.Scope, conv *converter, accounts []Account,
	home *collector, missing map[string]*collector, before, first, last Date) (*money.Amount, error) {
	postings, err := s.store.ForeignPostings(ctx, scope, conv.home, first, last)
	if err != nil {
		return nil, err
	}
	kinds := map[string]Kind{}
	for _, a := range accounts {
		kinds[a.ID] = a.Kind
	}
	difference, err := money.New(0, conv.home)
	if err != nil {
		return nil, err
	}
	known := true
	for _, p := range postings {
		target := home
		amount, ok, err := conv.convert(p.Amount, p.Date)
		if err != nil {
			return nil, err
		}
		if ok {
			if err := increase(&difference, amount); err != nil {
				return nil, err
			}
		} else {
			known, amount = false, p.Amount
			if kinds[p.AccountID] == Opening {
				continue // is not part of the totals
			}
			if target = missing[amount.Currency()]; target == nil {
				if target, err = newCollector(amount.Currency()); err != nil {
					return nil, err
				}
				missing[amount.Currency()] = target
			}
		}
		switch {
		case kinds[p.AccountID] == Category:
			err = target.category(p.AccountID, amount)
		case p.Kind.movement():
			err = target.movement(p.Kind, amount)
		}
		if err != nil {
			return nil, err
		}
	}
	ends := []Date{before, last}
	balances, err := s.store.Balances(ctx, scope, accountIDs(accounts, func(a Account) bool {
		return a.holdsMoney() && a.Currency != conv.home || a.Kind == Exchanging
	}), ends...)
	if err != nil {
		return nil, err
	}
	for i, end := range ends {
		for _, a := range accounts {
			for _, balance := range balances[i][a.ID] {
				amount := balance
				switch {
				case a.holdsMoney() && a.Currency != conv.home:
					converted, ok, err := conv.value(balance, end)
					if err != nil {
						return nil, err
					}
					if !ok {
						known = false
						continue
					}
					amount = converted
				case a.Kind == Exchanging && balance.Currency() == conv.home:
					amount = balance.Neg()
				default:
					continue
				}
				if end == before {
					amount = amount.Neg()
				}
				if err := increase(&difference, amount); err != nil {
					return nil, err
				}
			}
		}
	}
	if !known {
		return nil, nil
	}
	return &difference, nil
}

// value converts a balance. Nothing is worth nothing, also without a rate.
func (c *converter) value(balance money.Amount, date Date) (money.Amount, bool, error) {
	if balance.Sign() == 0 {
		zero, err := money.New(0, c.home)
		return zero, true, err
	}
	return c.convert(balance, date)
}

// Worth adds up the balances of all accounts at the end of a day, with the
// rates of that day.
func (s *Service) Worth(ctx context.Context, scope space.Scope, date Date) (Worth, error) {
	if _, err := ParseDate(string(date)); err != nil {
		return Worth{}, err
	}
	conv, err := s.converter(ctx, scope, date)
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

// WorthAt is the value of all accounts at the end of a month, or today for the
// current month.
type WorthAt struct {
	Date     Date
	Total    money.Amount
	Complete bool // no rate is missing
}

// WorthHistory values all accounts at the end of the last months, oldest first.
// It leaves out the months before the first money was recorded.
func (s *Service) WorthHistory(ctx context.Context, scope space.Scope, today Date, months int) ([]WorthAt, error) {
	end, err := time.Parse(time.DateOnly, string(today))
	if err != nil {
		return nil, ErrDate
	}
	conv, err := s.converter(ctx, scope, today)
	if err != nil {
		return nil, err
	}
	accounts, err := s.store.Accounts(ctx, scope)
	if err != nil {
		return nil, err
	}
	days := make([]Date, months)
	for i := range days {
		days[i] = today
		if back := months - 1 - i; back > 0 {
			// The day before the first of the following month.
			days[i] = Date(time.Date(end.Year(), end.Month()-time.Month(back)+1, 0, 0, 0, 0, 0, time.UTC).Format(time.DateOnly))
		}
	}
	balances, err := s.store.Balances(ctx, scope, accountIDs(accounts, Account.holdsMoney), days...)
	if err != nil {
		return nil, err
	}
	out := []WorthAt{}
	for i, date := range days {
		holds := slices.ContainsFunc(accounts, func(a Account) bool {
			return a.holdsMoney() && slices.ContainsFunc(balances[i][a.ID], func(b money.Amount) bool { return b.Sign() != 0 })
		})
		if len(out) == 0 && !holds {
			continue
		}
		worth, err := conv.worth(accounts, balances[i], date)
		if err != nil {
			return nil, err
		}
		out = append(out, WorthAt{date, worth.Total, len(worth.Unconverted) == 0})
	}
	return out, nil
}

func (conv *converter) worth(accounts []Account, balances map[string][]money.Amount, date Date) (out Worth, err error) {
	out = Worth{Date: date, Accounts: map[string]money.Amount{}}
	if out.Total, err = money.New(0, conv.home); err != nil {
		return Worth{}, err
	}
	missing := map[string]money.Amount{}
	for _, a := range accounts {
		if !a.holdsMoney() {
			continue
		}
		balance, err := money.New(0, a.Currency)
		if err != nil {
			return Worth{}, err
		}
		for _, part := range balances[a.ID] {
			if err := increase(&balance, part); err != nil {
				return Worth{}, err
			}
		}
		converted, ok, err := conv.value(balance, date)
		if err != nil {
			return Worth{}, err
		}
		if !ok {
			if sum, found := missing[a.Currency]; found {
				if err := increase(&balance, sum); err != nil {
					return Worth{}, err
				}
			}
			missing[a.Currency] = balance
			continue
		}
		out.Accounts[a.ID] = converted
		if err := increase(&out.Total, converted); err != nil {
			return Worth{}, err
		}
	}
	for _, currency := range slices.Sorted(maps.Keys(missing)) {
		out.Unconverted = append(out.Unconverted, missing[currency])
	}
	out.Rates = conv.usedRates()
	return out, nil
}
