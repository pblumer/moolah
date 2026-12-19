package ledger

import (
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/pblumer/moolah/internal/money"
	"github.com/pblumer/moolah/internal/space"
)

// Flow is what the ledger says about an account and a period.
type Flow struct {
	Before  money.Amount // balance at the beginning of the first day
	Until   money.Amount // balance at the end of the last day
	Started bool         // there is something before the period
	// LaterOpening is the opening balance after the beginning of the period, if
	// there is one. UntilOpening is the sum of everything else until that day.
	LaterOpening *Unconfirmed
	UntilOpening money.Amount
	// Unconfirmed are transactions of the period that no statement shows.
	Unconfirmed []Unconfirmed
	// Changed are lines of the period whose transaction now has another amount.
	// The change is that of the ledger against the bank.
	Changed []Unconfirmed
}

// Comparison is a balance as the bank and the ledger have it.
type Comparison struct {
	Date       Date
	Bank       money.Amount
	Ledger     money.Amount
	Difference money.Amount // what is missing in the ledger
}

// Reconciled compares one statement. A balance that the file does not have is
// nil.
type Reconciled struct {
	From, To         Date
	Opening, Closing *Comparison
	// SuggestOpening is set if the account has nothing before the statement. A
	// person can record this balance.
	SuggestOpening *OpeningSuggestion
	// LaterOpening is the transaction of an opening balance that does not fit:
	// something between the statement and that day is missing.
	LaterOpening string
	// LeftOut has the numbers of rows that are faulty, undecided or that a
	// person left out.
	LeftOut []int
	// The likely reasons of a difference, those that explain it alone first.
	Unconfirmed, Changed []Unconfirmed
}

// OpeningSuggestion is an opening balance for the day before a statement.
type OpeningSuggestion struct {
	Date   Date
	Amount money.Amount
	// Replaces is the transaction of the opening balance that the account has
	// on a later day. Two of them cannot exist. If the amount is zero, that one
	// has to be deleted.
	Replaces string
}

// maxPeriods limits the work for files with many statements that do not
// continue each other. The newest count.
const maxPeriods = 24

// period is a statement, or several that continue each other.
type period struct {
	StatementInfo
	statements map[int]bool
	from, to   Date
}

func (r Review) periods() (out []period) {
	for i, info := range r.Statements {
		if info.Opening == nil && info.Closing == nil {
			continue
		}
		p := period{StatementInfo: info, statements: map[int]bool{i: true}}
		if p.from, p.to = r.days(i, info); p.from != "" && p.to != "" {
			out = append(out, p)
		}
	}
	slices.SortStableFunc(out, func(a, b period) int { return strings.Compare(string(a.from), string(b.from)) })
	joined := out[:0]
	for _, p := range out {
		if n := len(joined); n > 0 {
			last := &joined[n-1]
			if last.Closing != nil && p.Opening != nil && last.Closing.Amount == p.Opening.Amount && last.to < p.from {
				last.Closing, last.to = p.Closing, p.to
				maps.Copy(last.statements, p.statements)
				continue
			}
		}
		joined = append(joined, p)
	}
	return joined[max(0, len(joined)-maxPeriods):]
}

// Reconcile compares the balances that the file of an import states with the
// ledger. For a draft it tells how they would be after booking. Nothing is
// recorded.
func (s *Service) Reconcile(ctx context.Context, scope space.Scope, id string) ([]Reconciled, error) {
	review, err := s.Import(ctx, scope, id)
	if err != nil {
		return nil, err
	}
	out := []Reconciled{}
	if review.State == ImportUndone {
		return out, nil
	}
	account, err := s.store.Account(ctx, scope, review.AccountID)
	if err != nil {
		return nil, err
	}
	for _, p := range review.periods() {
		r := Reconciled{From: p.from, To: p.to}
		for _, row := range review.Rows {
			if p.statements[row.Statement] && (row.Action == "" || row.Action == SkipRow && row.State != RowPresent) {
				r.LeftOut = append(r.LeftOut, row.Number)
			}
		}
		flow, err := s.store.Flow(ctx, scope, account.ID, r.From, r.To)
		if err != nil {
			return nil, err
		}
		if err := r.compare(review, p.StatementInfo, flow, account.Currency); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

// days returns the period of a statement. Some files do not state it.
func (r Review) days(statement int, info StatementInfo) (from, to Date) {
	first, last := info.From, info.To
	for _, row := range r.Rows {
		if row.Statement != statement || row.Booked == "" || row.State == RowFaulty {
			continue
		}
		if first == "" || row.Booked < first {
			first = row.Booked
		}
		last = max(last, row.Booked)
	}
	if info.Closing != nil {
		last = max(last, info.Closing.Date)
	}
	if first == "" && info.Opening != nil {
		first = info.Opening.Date
	}
	return Date(first), Date(last)
}

func (r *Reconciled) compare(review Review, info StatementInfo, flow Flow, currency string) (err error) {
	yesterday := dayBefore(r.From)
	if review.State == ImportDraft {
		planned := review.planned()
		if flow.Before, err = planned.add(flow.Before, yesterday); err != nil {
			return err
		}
		if flow.Until, err = planned.add(flow.Until, r.To); err != nil {
			return err
		}
		if later := flow.LaterOpening; later != nil {
			if flow.UntilOpening, err = planned.add(flow.UntilOpening, later.Date); err != nil {
				return err
			}
		}
		flow.Unconfirmed = slices.DeleteFunc(flow.Unconfirmed, func(u Unconfirmed) bool { return planned.connected[u.TransactionID] })
	}
	comparison := func(b *BalanceInfo, ledger money.Amount, date Date) (*Comparison, error) {
		if b == nil {
			return nil, nil
		}
		bank, err := money.Parse(b.Amount, currency)
		if err != nil {
			return nil, err
		}
		difference, err := bank.Sub(ledger)
		return &Comparison{date, bank, ledger, difference}, err
	}
	if r.Opening, err = comparison(info.Opening, flow.Before, r.From); err != nil {
		return err
	}
	if r.Closing, err = comparison(info.Closing, flow.Until, r.To); err != nil {
		return err
	}
	if o := r.Opening; o != nil && !flow.Started && flow.Before.Sign() == 0 {
		if later := flow.LaterOpening; later != nil {
			// Moving it must not change the balance that a person recorded.
			then, err := o.Bank.Add(flow.UntilOpening)
			if err != nil {
				return err
			}
			if then == later.Change {
				r.SuggestOpening = &OpeningSuggestion{yesterday, o.Bank, later.TransactionID}
			} else {
				r.LaterOpening = later.TransactionID
			}
		} else if o.Bank.Sign() != 0 {
			r.SuggestOpening = &OpeningSuggestion{yesterday, o.Bank, ""}
		}
	}
	var difference money.Amount
	if r.Closing != nil {
		difference = r.Closing.Difference
	}
	r.Unconfirmed, r.Changed = likely(flow.Unconfirmed, difference), likely(flow.Changed, difference)
	return nil
}

const maxLikely = 20

// likely puts those first that would explain the whole difference.
func likely(all []Unconfirmed, difference money.Amount) []Unconfirmed {
	rank := func(u Unconfirmed) int {
		if u.Change == difference.Neg() {
			return 0
		}
		return 1
	}
	slices.SortStableFunc(all, func(a, b Unconfirmed) int { return rank(a) - rank(b) })
	return all[:min(len(all), maxLikely)]
}

// plan is what booking a draft changes on the account.
type plan struct {
	changes   []Unconfirmed
	connected map[string]bool
}

// planned moves connected transactions from their own day to that of the row.
func (r Review) planned() plan {
	p := plan{connected: map[string]bool{}}
	for _, row := range r.Rows {
		if row.Action != BookRow && row.Action != ConnectRow {
			continue
		}
		p.changes = append(p.changes, Unconfirmed{Date: Date(row.Booked), Change: row.Amount})
		if row.Action == ConnectRow && row.counterpart(row.Choice.TransactionID) == nil {
			p.connected[row.Choice.TransactionID] = true
			p.changes = append(p.changes, Unconfirmed{Date: r.dates[row.Choice.TransactionID], Change: row.Amount.Neg()})
		}
	}
	return p
}

func (p plan) add(balance money.Amount, until Date) (money.Amount, error) {
	var err error
	for _, c := range p.changes {
		if c.Date <= until {
			if balance, err = balance.Add(c.Change); err != nil {
				return balance, err
			}
		}
	}
	return balance, nil
}

func dayBefore(d Date) Date {
	t, err := time.Parse(time.DateOnly, string(d))
	if err != nil {
		return d
	}
	return Date(t.AddDate(0, 0, -1).Format(time.DateOnly))
}
