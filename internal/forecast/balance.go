package forecast

import (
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

// ErrLimit is for a limit that cannot be one.
var ErrLimit = errors.New("a limit is an amount in the currency of an open account that holds money")

// Payer says how much an account paid or received of a category or movement,
// in minor units of the currency of the forecast.
type Payer struct {
	Line      string
	AccountID string
	Minor     int64
}

// Limit is the balance below which a forecast warns, as a person chose it.
type Limit struct {
	AccountID string
	Amount    money.Amount
	Version   int64
	ChangedBy string // login name, when read
	ChangedAt time.Time
}

// Cash knows the accounts that hold money.
type Cash interface {
	// LastDays has the last day with an entry, by account.
	LastDays(ctx context.Context, scope space.Scope, until ledger.Date) (map[string]ledger.Date, error)
	Balances(ctx context.Context, scope space.Scope, accountIDs []string, days ...ledger.Date) ([]map[string][]money.Amount, error)
	Payers(ctx context.Context, scope space.Scope, from, to ledger.Date, currency string) ([]Payer, error)
	Limits(ctx context.Context, scope space.Scope) ([]Limit, error)
	// SetLimit expects version 0 if there is none yet. Without an amount, the
	// usual limit applies again. It returns ledger.ErrConflict for an old version.
	SetLimit(ctx context.Context, scope space.Scope, accountID string, version int64, amount *money.Amount) error
}

// Transfers knows the regular transfers.
type Transfers interface {
	Overview(ctx context.Context, scope space.Scope, today ledger.Date) (recurring.TransferOverview, error)
}

// ChangeKind says where a change comes from.
type ChangeKind string

const (
	Payment  ChangeKind = "payment"  // a recurring payment on its day
	Transfer ChangeKind = "transfer" // a regular transfer
	Bill     ChangeKind = "bill"     // a card bill
	Rest     ChangeKind = "rest"     // the rest of a category or movement, spread over the month
)

// Change is expected on one day. Of is the recurring payment, the regular
// transfer, or the category or movement.
type Change struct {
	Kind   ChangeKind
	Of     string
	Amount money.Amount // what it does to the balance
}

// Point is a balance at the end of a day.
type Point struct {
	Date   ledger.Date
	Amount money.Amount
}

// Course is how a balance is expected to go on.
type Course struct {
	First ledger.Date    // of Days
	Days  []money.Amount // at the end of each day until the end of the twelve months
	Low   Point
	End   money.Amount
	// Below is the first day under the limit, with what happens on it.
	Below   *Point
	Changes []Change // of that day
}

// Balance is the expected balance of an account.
type Balance struct {
	AccountID string
	// Recorded is the last day with an entry. Start is the balance at its end.
	Recorded ledger.Date
	Start    money.Amount
	// Limit is nil for none. Version is 0 for the usual one.
	Limit          *money.Amount
	LimitVersion   int64
	Planned, Usual *Course // like the estimates of the forecast
}

// Total is all accounts together, in the currency of the forecast. It begins
// when all of them are no longer recorded.
type Total struct {
	Planned, Usual *Course
	Unconverted    []string // accounts without an exchange rate, which are left out
}

// Balances are expected for each open account that holds money.
type Balances struct {
	Method   int
	Settings Settings
	Currency string
	Accounts []Balance
	Total    Total
	// Unplaced are categories and movements without an account in the
	// currency of the forecast that could pay them.
	Unplaced []string
}

// SetLimit chooses the limit of an account. An empty amount means the usual one.
func (s *Service) SetLimit(ctx context.Context, scope space.Scope, accountID string, version int64, amount string) error {
	if !scope.CanAsPerson(space.Post) {
		return space.ErrForbidden
	}
	accounts, err := s.ledger.Accounts(ctx, scope)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(accounts, func(a ledger.Account) bool { return a.ID == accountID && holdsMoney(a) && !a.Closed })
	if i < 0 {
		return ledger.ErrAccount
	}
	if amount == "" {
		return s.cash.SetLimit(ctx, scope, accountID, version, nil)
	}
	limit, err := money.Parse(amount, accounts[i].Currency)
	if err != nil {
		return err
	}
	if limit.Minor() > ledger.MaxMinor || limit.Minor() < -ledger.MaxMinor {
		return ErrLimit
	}
	return s.cash.SetLimit(ctx, scope, accountID, version, &limit)
}

func holdsMoney(a ledger.Account) bool {
	return a.Kind == ledger.Bank || a.Kind == ledger.Cash || a.Kind == ledger.Card
}

// cash are the facts of balances, with those of the forecast.
type cash struct {
	facts
	forecast  Forecast
	start     time.Time // first day of the twelve months
	days      int       // in the twelve months
	accounts  []ledger.Account
	recorded  map[string]ledger.Date
	balances  map[ledger.Date]map[string][]money.Amount // at recorded days and the ends of months
	transfers []recurring.KnownTransfer
	payers    []Payer
	limits    []Limit
}

// Balances calculates the expected balances of the twelve months of a forecast.
// It records nothing.
func (s *Service) Balances(ctx context.Context, scope space.Scope, in Settings) (Balances, error) {
	f, err := s.facts(ctx, scope, in)
	if err != nil {
		return Balances{}, err
	}
	c, err := s.cashOf(ctx, scope, f)
	if err != nil {
		return Balances{}, err
	}
	if c.forecast, err = f.calculate(); err != nil {
		return Balances{}, err
	}
	out, err := c.calculate()
	if err != nil {
		return Balances{}, err
	}
	return out, s.total(ctx, scope, c, &out)
}

// cashOf reads what the balances need besides the facts of the forecast.
func (s *Service) cashOf(ctx context.Context, scope space.Scope, f facts) (c cash, err error) {
	c.facts = f
	in := f.settings
	c.start, _ = time.Parse(time.DateOnly, f.names[0]+"-01")
	c.days = int(c.start.AddDate(0, budget.Months, 0).Sub(c.start).Hours() / 24)
	end := c.date(c.days - 1)
	if c.recorded, err = s.cash.LastDays(ctx, scope, end); err != nil {
		return c, err
	}
	var ids []string
	days := []ledger.Date{c.date(-1)}
	for _, a := range f.accounts {
		if holdsMoney(a) && !a.Closed {
			c.accounts = append(c.accounts, a)
			ids = append(ids, a.ID)
			if day := c.recorded[a.ID]; day != "" {
				days = append(days, day)
			}
		}
	}
	for i := range budget.Months {
		days = append(days, ledger.Date(c.start.AddDate(0, i+1, -1).Format(time.DateOnly)))
	}
	slices.Sort(days)
	days = slices.Compact(days)
	sums, err := s.cash.Balances(ctx, scope, ids, days...)
	if err != nil {
		return c, err
	}
	c.balances = map[ledger.Date]map[string][]money.Amount{}
	for i, day := range days {
		c.balances[day] = sums[i]
	}
	overview, err := s.transfers.Overview(ctx, scope, in.Today)
	if err != nil {
		return c, err
	}
	c.transfers = overview.Confirmed
	today, _ := time.Parse(time.DateOnly, string(f.settings.Today))
	if c.payers, err = s.cash.Payers(ctx, scope, ledger.Date(today.AddDate(-1, 0, 0).Format(time.DateOnly)), f.settings.Today, f.currency); err != nil {
		return c, err
	}
	c.limits, err = s.cash.Limits(ctx, scope)
	return c, err
}

// date returns a day of the twelve months by its position.
func (c cash) date(i int) ledger.Date {
	return ledger.Date(c.start.AddDate(0, 0, i).Format(time.DateOnly))
}

// index returns the position of a day.
func (c cash) index(d ledger.Date) int {
	t, err := time.Parse(time.DateOnly, string(d))
	if err != nil {
		return -1
	}
	return int(t.Sub(c.start).Hours() / 24)
}

// balance is that of an account at the end of a recorded day, in its currency.
func (c cash) balance(a ledger.Account, day ledger.Date) (money.Amount, error) {
	for _, amount := range c.balances[day][a.ID] {
		if amount.Currency() == a.Currency {
			return amount, nil
		}
	}
	return money.New(0, a.Currency)
}

// account is what changes about one during the calculation.
type account struct {
	ledger.Account
	first   int // the first day that is not recorded
	delta   []money.Amount
	changes map[int][]Change
	course  []money.Amount
}

func (a *account) add(day int, ch Change) (err error) {
	a.delta[day], err = a.delta[day].Add(ch.Amount)
	a.changes[day] = append(a.changes[day], ch)
	return err
}

func (c cash) calculate() (Balances, error) {
	out := Balances{Method: method, Settings: c.settings, Currency: c.currency}
	today := c.index(c.settings.Today)
	for _, a := range c.accounts {
		b := Balance{AccountID: a.ID, Recorded: c.recorded[a.ID]}
		var err error
		if b.Start, err = c.balance(a, b.Recorded); err != nil {
			return Balances{}, err
		}
		if a.Kind != ledger.Card { // a card is nearly always in debt
			zero, err := money.New(0, a.Currency)
			if err != nil {
				return Balances{}, err
			}
			b.Limit = &zero
		}
		for _, l := range c.limits {
			if l.AccountID == a.ID && l.Amount.Currency() == a.Currency {
				b.Limit, b.LimitVersion = &l.Amount, l.Version
			}
		}
		out.Accounts = append(out.Accounts, b)
	}
	unplaced := map[string]bool{}
	for _, e := range []struct {
		estimate func(Row) *budget.Year
		to       func(*Balance) **Course
	}{
		{func(r Row) *budget.Year { return r.Planned }, func(b *Balance) **Course { return &b.Planned }},
		{func(r Row) *budget.Year { return r.Usual }, func(b *Balance) **Course { return &b.Usual }},
	} {
		if e.estimate(c.forecast.Totals.Left) == nil {
			continue
		}
		accounts := make([]*account, len(c.accounts))
		for i, a := range c.accounts {
			first := max(0, today)
			if day := c.recorded[a.ID]; day != "" {
				first = max(0, c.index(day)+1)
			}
			zero, err := money.New(0, a.Currency)
			if err != nil {
				return Balances{}, err
			}
			accounts[i] = &account{Account: a, first: first, delta: slices.Repeat([]money.Amount{zero}, c.days), changes: map[int][]Change{}}
		}
		if err := c.place(accounts, e.estimate, unplaced); err != nil {
			return Balances{}, err
		}
		if err := c.simulate(accounts, out.Accounts); err != nil {
			return Balances{}, err
		}
		for i, a := range accounts {
			b := &out.Accounts[i]
			course, err := c.course(a, b.Recorded, b.Start, b.Limit)
			if err != nil {
				return Balances{}, err
			}
			*e.to(b) = course
		}
	}
	for _, r := range c.forecast.Rows {
		if unplaced[r.key()] {
			out.Unplaced = append(out.Unplaced, r.key())
		}
	}
	return out, nil
}

// place puts what is still expected of each category and movement on the
// accounts.
func (c cash) place(accounts []*account, estimate func(Row) *budget.Year, unplaced map[string]bool) error {
	byID := map[string]*account{}
	for _, a := range accounts {
		byID[a.ID] = a
	}
	lineOf, known := c.lines(), map[string]ledger.Account{}
	for _, a := range c.facts.accounts {
		known[a.ID] = a
	}
	// Who paid most of each line, and of all of them.
	rank := func(payers []Payer) (out []*account) {
		sums := map[string]int64{}
		for _, p := range payers {
			sums[p.AccountID] += p.Minor
		}
		for _, a := range accounts {
			if sums[a.ID] > 0 { // only amounts in the currency of the forecast count
				out = append(out, a)
			}
		}
		slices.SortStableFunc(out, func(a, b *account) int {
			switch {
			case sums[a.ID] > sums[b.ID]:
				return -1
			case sums[a.ID] < sums[b.ID]:
				return 1
			}
			return 0
		})
		return out
	}
	byLine := map[string][]Payer{}
	for _, p := range c.payers {
		byLine[lineOf(p.Line)] = append(byLine[lineOf(p.Line)], p)
	}
	everybody := rank(c.payers)
	for _, kind := range []ledger.Kind{ledger.Bank, ledger.Cash, ledger.Card} {
		for _, a := range accounts {
			if a.Kind == kind && a.Currency == c.currency && !slices.Contains(everybody, a) {
				everybody = append(everybody, a)
			}
		}
	}

	for _, r := range c.forecast.Rows {
		year := estimate(r)
		if year == nil {
			continue
		}
		key, sign := r.key(), -1
		if r.Movement == budget.Received || r.Movement == "" && known[r.CategoryID].Type == ledger.Income {
			sign = 1
		}
		signed := func(a money.Amount) money.Amount {
			if sign < 0 {
				return a.Neg()
			}
			return a
		}
		payers := append(rank(byLine[key]), everybody...)
		for i, m := range c.forecast.Months {
			if !m.Open {
				continue
			}
			rest, err := year[i].Sub(r.Happened[i])
			if err != nil {
				return err
			}
			for _, d := range c.dues {
				a := byID[d.account]
				if d.paid || d.month != i || lineOf(d.category) != key || a == nil || d.original.Currency() != a.Currency {
					continue
				}
				day := max(c.index(d.Date), a.first)
				if day >= c.days {
					continue
				}
				if err := a.add(day, Change{Payment, d.RecurringID, signed(d.original)}); err != nil {
					return err
				}
				if rest, err = rest.Sub(d.Amount); err != nil {
					return err
				}
			}
			if rest.Sign() == 0 {
				continue
			}
			from, to := c.index(ledger.Date(m.Month+"-01")), c.index(moved(m.Month, 1, -1))
			var payer *account
			for _, a := range payers {
				if a.first <= to {
					payer = a
					break
				}
			}
			if payer == nil && len(payers) > 0 && payers[0].first < c.days {
				payer, from, to = payers[0], payers[0].first, payers[0].first
			}
			if payer == nil {
				unplaced[key] = true
				continue
			}
			from = max(from, payer.first)
			parts, err := signed(rest).Allocate(slices.Repeat([]int64{1}, to-from+1))
			if err != nil {
				return err
			}
			for j, part := range parts {
				if err := payer.add(from+j, Change{Rest, key, part}); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// leg is one side of a regular transfer on a day.
type leg struct {
	transfer *recurring.KnownTransfer
	due      ledger.Date
	out      bool // from the account
}

// simulate goes from day to day, because a card bill depends on the balance of
// the card at the end of the month before.
func (c cash) simulate(accounts []*account, balances []Balance) error {
	byID := map[string]*account{}
	for _, a := range accounts {
		byID[a.ID] = a
	}
	legs := map[*account]map[int][]leg{}
	current := ledger.Date(c.settings.Today[:7] + "-01")
	for i := range c.transfers {
		t := &c.transfers[i]
		from, to := byID[t.FromID], byID[t.ToID]
		if from == nil || to == nil || from.Currency != t.Amount.Currency() || to.Currency != t.Amount.Currency() {
			continue
		}
		for _, d := range t.Dates(max(current, c.date(0)), c.date(c.days-1)) {
			if d.Paid != nil {
				continue
			}
			for _, side := range []struct {
				a   *account
				out bool
			}{{from, true}, {to, false}} {
				day := max(c.index(d.Due), side.a.first)
				if day >= c.days {
					continue
				}
				if legs[side.a] == nil {
					legs[side.a] = map[int][]leg{}
				}
				legs[side.a][day] = append(legs[side.a][day], leg{t, d.Due, side.out})
			}
		}
	}
	type bill struct {
		id  string
		due ledger.Date
	}
	bills := map[bill]money.Amount{}
	owed := func(t *recurring.KnownTransfer, due ledger.Date) (money.Amount, error) {
		key := bill{t.ID, due}
		if amount, ok := bills[key]; ok {
			return amount, nil
		}
		card := byID[t.ToID]
		end := moved(string(due[:7]), 0, -1)
		// A month that is recorded has its balance, which was read before.
		balance, err := c.balance(card.Account, end)
		if day := c.index(end); day >= card.first {
			balance = card.course[day]
		}
		if err != nil {
			return money.Amount{}, err
		}
		amount := balance.Neg()
		if amount.Sign() < 0 {
			amount, err = money.New(0, card.Currency)
		}
		bills[key] = amount
		return amount, err
	}
	running := map[*account]money.Amount{}
	for i, a := range accounts {
		a.course, running[a] = make([]money.Amount, c.days), balances[i].Start
	}
	for day := range c.days {
		for _, a := range accounts {
			if day < a.first {
				a.course[day] = running[a]
				continue
			}
			for _, l := range legs[a][day] {
				amount, kind := l.transfer.Amount, Transfer
				if l.transfer.Bill() {
					var err error
					if amount, err = owed(l.transfer, l.due); err != nil {
						return err
					}
					kind = Bill
				}
				if amount.Sign() == 0 {
					continue
				}
				if l.out {
					amount = amount.Neg()
				}
				if err := a.add(day, Change{kind, l.transfer.ID, amount}); err != nil {
					return err
				}
			}
			var err error
			if running[a], err = running[a].Add(a.delta[day]); err != nil {
				return err
			}
			a.course[day] = running[a]
		}
	}
	return nil
}

// course describes the days that are not recorded.
func (c cash) course(a *account, recorded ledger.Date, start money.Amount, limit *money.Amount) (*Course, error) {
	out := &Course{Low: Point{recorded, start}, End: start}
	if a.first >= c.days {
		return out, nil
	}
	out.First, out.Days = c.date(a.first), a.course[a.first:]
	out.Low = Point{out.First, out.Days[0]}
	for i, amount := range out.Days {
		if lower, err := amount.Compare(out.Low.Amount); err != nil {
			return nil, err
		} else if lower < 0 {
			out.Low = Point{c.date(a.first + i), amount}
		}
		if limit == nil || out.Below != nil {
			continue
		}
		if under, err := amount.Compare(*limit); err != nil {
			return nil, err
		} else if under < 0 {
			out.Below = &Point{c.date(a.first + i), amount}
			out.Changes = a.changes[a.first+i]
		}
	}
	out.End = out.Days[len(out.Days)-1]
	return out, nil
}

// total adds up the accounts from the first day on which none is recorded.
func (s *Service) total(ctx context.Context, scope space.Scope, c cash, out *Balances) error {
	first := 0
	for _, b := range out.Accounts {
		for _, course := range []*Course{b.Planned, b.Usual} {
			if course != nil && course.First != "" {
				first = max(first, c.index(course.First))
			}
		}
	}
	for _, e := range []struct {
		of func(Balance) *Course
		to **Course
	}{{func(b Balance) *Course { return b.Planned }, &out.Total.Planned}, {func(b Balance) *Course { return b.Usual }, &out.Total.Usual}} {
		if len(out.Accounts) == 0 || e.of(out.Accounts[0]) == nil {
			continue
		}
		zero, err := money.New(0, c.currency)
		if err != nil {
			return err
		}
		days := slices.Repeat([]money.Amount{zero}, c.days-first)
		for _, b := range out.Accounts {
			course := e.of(b)
			mine := slices.Repeat([]money.Amount{course.End}, len(days))
			if course.First != "" {
				mine = course.Days[first-c.index(course.First):]
			}
			converted, ok, err := s.ledger.ConvertedAll(ctx, scope, mine, c.settings.Today, c.currency)
			if err != nil {
				return err
			}
			if !ok {
				if !slices.Contains(out.Total.Unconverted, b.AccountID) {
					out.Total.Unconverted = append(out.Total.Unconverted, b.AccountID)
				}
				continue
			}
			for i, amount := range converted {
				if days[i], err = days[i].Add(amount); err != nil {
					return err
				}
			}
		}
		if len(days) == 0 {
			continue
		}
		total := &account{first: first, course: append(make([]money.Amount, first), days...)}
		course, err := c.course(total, c.date(first-1), days[0], nil)
		if err != nil {
			return err
		}
		*e.to = course
	}
	return nil
}
