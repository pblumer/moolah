// Package unusual points out transactions that may be wrong, each with its
// reason in numbers. It never blocks, changes or sends anything. See ADR-0014.
package unusual

import (
	"cmp"
	"slices"
	"sort"
	"time"

	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/money"
	"github.com/pblumer/moolah/internal/recurring"
)

// Kind is why something is pointed out.
type Kind string

const (
	// High is far above the usual amount for the counterparty or category.
	High Kind = "high"
	// New is a large payment to a counterparty that was never paid before.
	New Kind = "new"
	// Duplicate is a payment like another one a few days before.
	Duplicate Kind = "duplicate"
	// Changed is a recurring payment of another amount than before.
	Changed Kind = "changed"
	// Missing is a recurring payment that did not arrive, although the
	// account is recorded beyond its day.
	Missing Kind = "missing"
)

// Kinds are all, in the order of the page.
var Kinds = []Kind{High, New, Duplicate, Changed, Missing}

// Limits are chosen with households other than those that count. See
// testdata/households.py.
const (
	// Window is how many days back transactions are looked at.
	Window = 90
	// history is how many days before a transaction count as usual.
	history = 730
	// highTimes is how many times the median of a counterparty is high,
	// with at least highFew earlier payments.
	highTimes, highFew = 4, 3
	// categoryTimes is the same for a category without a counterparty.
	categoryTimes, categoryFew = 5, 6
	// newShare is the share of the expenses of the year, in percent, that a
	// payment to a new counterparty must be newTimes above, with at least
	// newFew. Recurring payments do not count.
	newShare, newTimes, newFew = 99, 2, 20
	// duplicateDays is how close two equal payments must be, unless the
	// counterparty had so many duplicatePairs before.
	duplicateDays, duplicatePairs = 3, 2
	// changedPercent is how much a recurring payment may be outside the
	// amounts of the changedFew payments before.
	changedPercent, changedFew = 10, 12
	// missingDays is how long after its day a recurring payment is missing,
	// if its account is recorded until then.
	missingDays = 7
)

// Movement is an expense or an income, with the category of its largest part.
type Movement struct {
	TransactionID string
	Date          ledger.Date
	Income        bool
	AccountID     string
	Counterparty  string // empty if unknown
	CategoryID    string
	Amount        money.Amount // positive, in the currency of the account
}

// Finding is something to look at.
type Finding struct {
	Kind Kind
	// Subject is what a person marks as fine: the transaction, or for a
	// missing payment the recurring payment and its day.
	Subject       string
	TransactionID string // empty for a missing payment
	RecurringID   string
	Date          ledger.Date
	AccountID     string
	Counterparty  string
	CategoryID    string
	Amount        money.Amount // of the transaction, or expected
	// Usual is the median before (High), the amount that newShare percent of
	// the expenses of the year were not above (New), the
	// highest amount before (Changed) or the expected one (Missing).
	Usual *money.Amount
	// Low is the lowest amount before (Changed).
	Low *money.Amount
	// Count is how many payments Usual is based on.
	Count int
	// Other is the earlier transaction of a duplicate.
	Other string
	// Recorded is the last day of the account of a missing payment.
	Recorded ledger.Date
}

// Facts is everything the search needs.
type Facts struct {
	Today     ledger.Date
	Movements []Movement // of history plus Window days, oldest first
	Known     []recurring.Known
	LastDays  map[string]ledger.Date
}

// Find looks at the last Window days until today.
func Find(f Facts) []Finding {
	day, err := time.Parse(time.DateOnly, string(f.Today))
	if err != nil {
		return nil
	}
	from := ledger.Date(day.AddDate(0, 0, -Window+1).Format(time.DateOnly))
	x := newIndex(f)
	var out []Finding
	for i, m := range x.expenses {
		if m.Date < from || m.Date > f.Today {
			continue
		}
		if d, ok := x.duplicate(i); ok {
			out = append(out, d)
			continue
		}
		if x.recurrent[m.TransactionID] {
			continue
		}
		if h, ok := x.high(i); ok {
			out = append(out, h)
		} else if n, ok := x.isNew(i); ok {
			out = append(out, n)
		}
	}
	for _, k := range f.Known {
		out = append(out, changes(k, from, f.Today, f.LastDays)...)
	}
	slices.SortStableFunc(out, func(a, b Finding) int {
		return cmp.Or(-cmp.Compare(a.Date, b.Date), cmp.Compare(a.Subject, b.Subject))
	})
	return out
}

// index finds the expenses of a counterparty, category or account quickly.
// The lists hold positions in expenses, in order.
type index struct {
	expenses                 []Movement
	party, category, account map[string][]int
	recurrent                map[string]bool  // transactions of confirmed payments
	limits                   map[string]limit // by currency and day
}

// limit is for New; without an amount if there are too few expenses.
type limit struct {
	amount *money.Amount
	count  int
}

// key keeps currencies apart.
func key(currency, name string) string { return currency + "\x00" + name }

func newIndex(f Facts) *index {
	x := &index{party: map[string][]int{}, category: map[string][]int{}, account: map[string][]int{}, recurrent: map[string]bool{},
		limits: map[string]limit{}}
	for _, k := range f.Known {
		for _, p := range k.Paid {
			x.recurrent[p.TransactionID] = true
		}
	}
	for _, m := range f.Movements {
		if m.Income {
			continue
		}
		i, currency := len(x.expenses), m.Amount.Currency()
		x.expenses = append(x.expenses, m)
		if m.Counterparty != "" {
			x.party[key(currency, m.Counterparty)] = append(x.party[key(currency, m.Counterparty)], i)
		}
		x.category[key(currency, m.CategoryID)] = append(x.category[key(currency, m.CategoryID)], i)
		x.account[key(currency, m.AccountID)] = append(x.account[key(currency, m.AccountID)], i)
	}
	return x
}

// moved returns a day some days earlier, of a day that was checked before.
func moved(d ledger.Date, days int) ledger.Date {
	t, _ := time.Parse(time.DateOnly, string(d))
	return ledger.Date(t.AddDate(0, 0, days).Format(time.DateOnly))
}

// before returns the positions of a list in the history before position i.
func (x *index) before(list []int, i int) []int {
	start := moved(x.expenses[i].Date, -history)
	low := sort.Search(len(list), func(j int) bool { return x.expenses[list[j]].Date >= start })
	high := sort.SearchInts(list, i)
	return list[low:max(low, high)]
}

func finding(kind Kind, m Movement) Finding {
	return Finding{Kind: kind, Subject: m.TransactionID, TransactionID: m.TransactionID, Date: m.Date, AccountID: m.AccountID,
		Counterparty: m.Counterparty, CategoryID: m.CategoryID, Amount: m.Amount}
}

func alike(a, b Movement) bool {
	return a.AccountID == b.AccountID && a.Counterparty == b.Counterparty && a.CategoryID == b.CategoryID && a.Amount == b.Amount
}

// duplicate is an equal payment from the same account to the same
// counterparty and category a few days before, unless that happened
// duplicatePairs times before with this counterparty and category.
func (x *index) duplicate(i int) (Finding, bool) {
	m := x.expenses[i]
	near := moved(m.Date, -duplicateDays)
	same := x.before(x.account[key(m.Amount.Currency(), m.AccountID)], i)
	other := -1
	for j := len(same) - 1; j >= 0 && x.expenses[same[j]].Date >= near; j-- {
		if alike(x.expenses[same[j]], m) {
			other = same[j]
			break
		}
	}
	if other < 0 {
		return Finding{}, false
	}
	// A counterparty that is often paid the same amount twice, such as a
	// bakery, is not suspicious.
	list := x.category[key(m.Amount.Currency(), m.CategoryID)]
	if m.Counterparty != "" {
		list = x.party[key(m.Amount.Currency(), m.Counterparty)]
	}
	list = x.before(list, i)
	list = list[:sort.SearchInts(list, other)]
	pairs := 0
	for j, a := range list {
		first := x.expenses[a]
		if first.Counterparty != m.Counterparty || first.CategoryID != m.CategoryID {
			continue
		}
		until := moved(first.Date, duplicateDays)
		for _, b := range list[j+1:] {
			if x.expenses[b].Date > until {
				break
			}
			if alike(first, x.expenses[b]) {
				if pairs++; pairs >= duplicatePairs {
					return Finding{}, false
				}
				break
			}
		}
	}
	f := finding(Duplicate, m)
	f.Other = x.expenses[other].TransactionID
	return f, true
}

// high compares with the counterparty, or without one with the category.
// It must be above everything before, because some vary a lot.
func (x *index) high(i int) (Finding, bool) {
	m := x.expenses[i]
	list, times, few := x.category[key(m.Amount.Currency(), m.CategoryID)], int64(categoryTimes), categoryFew
	if m.Counterparty != "" {
		list, times, few = x.party[key(m.Amount.Currency(), m.Counterparty)], highTimes, highFew
	}
	list = x.before(list, i)
	if len(list) < few {
		return Finding{}, false
	}
	amounts := make([]int64, len(list))
	for j, p := range list {
		if amounts[j] = x.expenses[p].Amount.Minor(); amounts[j] >= m.Amount.Minor() {
			return Finding{}, false
		}
	}
	slices.Sort(amounts)
	usual, err := money.Restore(amounts[(len(amounts)-1)/2], m.Amount.Currency(), m.Amount.Scale())
	if err != nil || m.Amount.Minor() < times*usual.Minor() {
		return Finding{}, false
	}
	f := finding(High, m)
	f.Usual, f.Count = &usual, len(list)
	return f, true
}

// isNew is a large payment to a counterparty that was not paid in the history.
func (x *index) isNew(i int) (Finding, bool) {
	m := x.expenses[i]
	if m.Counterparty == "" || len(x.before(x.party[key(m.Amount.Currency(), m.Counterparty)], i)) > 0 {
		return Finding{}, false
	}
	l := x.limit(m)
	if l.amount == nil || m.Amount.Minor() <= newTimes*l.amount.Minor() {
		return Finding{}, false
	}
	f := finding(New, m)
	f.Usual, f.Count = l.amount, l.count
	return f, true
}

// limit is the amount that newShare percent of the expenses of the year
// before the day were not above. Recurring payments are left out, because
// rent would set it.
func (x *index) limit(m Movement) limit {
	k := key(m.Amount.Currency(), string(m.Date))
	if l, ok := x.limits[k]; ok {
		return l
	}
	day, _ := time.Parse(time.DateOnly, string(m.Date))
	year := ledger.Date(day.AddDate(-1, 0, 0).Format(time.DateOnly))
	low := sort.Search(len(x.expenses), func(j int) bool { return x.expenses[j].Date >= year })
	high := sort.Search(len(x.expenses), func(j int) bool { return x.expenses[j].Date >= m.Date })
	var amounts []int64
	for _, o := range x.expenses[low:high] {
		if o.Amount.Currency() == m.Amount.Currency() && !x.recurrent[o.TransactionID] {
			amounts = append(amounts, o.Amount.Minor())
		}
	}
	var l limit
	if len(amounts) >= newFew {
		slices.Sort(amounts)
		if a, err := money.Restore(amounts[(len(amounts)-1)*newShare/100], m.Amount.Currency(), m.Amount.Scale()); err == nil {
			l = limit{&a, len(amounts)}
		}
	}
	x.limits[k] = l
	return l
}

// changes compares each payment of the window with the one before, and looks
// for due days without one.
func changes(k recurring.Known, from, today ledger.Date, lastDays map[string]ledger.Date) (out []Finding) {
	if k.State != recurring.Confirmed {
		return nil
	}
	start, _ := time.Parse(time.DateOnly, string(from))
	dates := k.Dates(ledger.Date(start.AddDate(0, -k.Interval*(changedFew+1), 0).Format(time.DateOnly)), today)
	var paid []money.Amount
	for _, d := range dates {
		if d.Paid != nil {
			if p := d.Paid; p.Date >= from && len(paid) > 0 {
				if low, high, ok := outside(p.Amount, paid[max(0, len(paid)-changedFew):]); ok {
					out = append(out, Finding{Kind: Changed, Subject: p.TransactionID, TransactionID: p.TransactionID, RecurringID: k.ID,
						Date: p.Date, AccountID: p.AccountID, Counterparty: k.Counterparty, CategoryID: k.CategoryID, Amount: p.Amount,
						Low: &low, Usual: &high, Count: min(len(paid), changedFew)})
				}
			}
			paid = append(paid, d.Paid.Amount)
			continue
		}
		if d.Due < from || k.Last == nil {
			continue
		}
		due, _ := time.Parse(time.DateOnly, string(d.Due))
		late := ledger.Date(due.AddDate(0, 0, missingDays).Format(time.DateOnly))
		recorded := lastDays[k.Last.AccountID]
		if late > today || recorded < late {
			continue
		}
		expected, _ := k.Expects()
		out = append(out, Finding{Kind: Missing, Subject: k.ID + "/" + string(d.Due), RecurringID: k.ID, Date: d.Due,
			AccountID: k.Last.AccountID, Counterparty: k.Counterparty, CategoryID: k.CategoryID, Amount: expected, Recorded: recorded})
	}
	return out
}

// outside is whether an amount is more than changedPercent below the lowest or
// above the highest of the earlier ones in its currency.
func outside(a money.Amount, earlier []money.Amount) (low, high money.Amount, ok bool) {
	var found bool
	for _, e := range earlier {
		if e.Currency() != a.Currency() {
			continue
		}
		if !found || e.Minor() < low.Minor() {
			low = e
		}
		if !found || e.Minor() > high.Minor() {
			high = e
		}
		found = true
	}
	return low, high, found && (a.Minor()*100 > high.Minor()*(100+changedPercent) || a.Minor()*100 < low.Minor()*(100-changedPercent))
}
