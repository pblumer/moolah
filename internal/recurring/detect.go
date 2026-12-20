package recurring

import (
	"cmp"
	"maps"
	"slices"

	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/money"
)

// Payment is the part of an expense or income that has one category. Its
// amount is positive.
type Payment struct {
	TransactionID string
	Date          ledger.Date
	AccountID     string
	Counterparty  string
	CategoryID    string
	Amount        money.Amount
}

// Series is what looks like a recurring payment, with the payments behind it,
// oldest first. Others of the same counterparty may be left out.
type Series struct {
	Schedule
	Payments []Payment
}

// Last is the newest payment.
func (s Series) Last() Payment { return s.Payments[len(s.Payments)-1] }

// tolerance is how many days a payment may be away from its schedule:
// weekends, holidays, and people who pay by hand.
var tolerance = map[int]int{1: 5, 2: 7, 3: 10, 6: 14, 12: 21}

const (
	// minHits is the least number of payments; two are enough for yearly ones.
	minHits       = 3
	minYearlyHits = 2
	// graceDays after a missed date, a series counts as ended. Statements are
	// often imported late or miss a payment.
	graceDays = 45
	// maxAnchors limits the work for counterparties with many payments.
	maxAnchors = 12
)

// dated is a payment whose day was read.
type dated struct {
	Payment
	day date
}

// detect finds the series that still go on. reach is the last day with
// anything on an account, because a payment that was not imported yet is not
// missing.
func detect(payments []Payment, reach map[string]ledger.Date) []Series {
	until := map[string]int{}
	for account, day := range reach {
		until[account] = read(day).number
	}
	type stream struct{ counterparty, category, currency string }
	streams := map[stream][]dated{}
	for _, p := range payments {
		key := stream{ledger.Fold(p.Counterparty), p.CategoryID, p.Amount.Currency()}
		streams[key] = append(streams[key], dated{p, read(p.Date)})
	}
	var out []Series
	for _, of := range streams {
		slices.SortFunc(of, func(a, b dated) int {
			return cmp.Or(cmp.Compare(a.Date, b.Date), cmp.Compare(a.TransactionID, b.TransactionID))
		})
		if s := find(of, until, minYearlyHits); s != nil {
			out = append(out, *s)
			continue
		}
		// Perhaps several contracts, or one beside other purchases. Then only
		// equal amounts belong together.
		equal := map[int64][]dated{}
		for _, p := range of {
			equal[p.Amount.Minor()] = append(equal[p.Amount.Minor()], p)
		}
		for _, amount := range slices.Sorted(maps.Keys(equal)) {
			// Two equal amounts in a year are often a coincidence.
			if s := find(equal[amount], until, minHits); s != nil {
				out = append(out, *s)
			}
		}
	}
	slices.SortFunc(out, func(a, b Series) int {
		x, y := a.Last(), b.Last()
		return cmp.Or(cmp.Compare(ledger.Fold(x.Counterparty), ledger.Fold(y.Counterparty)), cmp.Compare(x.CategoryID, y.CategoryID),
			cmp.Compare(x.TransactionID, y.TransactionID))
	})
	return out
}

// find returns the shortest interval that explains the payments, or nil.
func find(payments []dated, until map[string]int, yearly int) *Series {
	for _, interval := range Intervals {
		least := minHits
		if interval == 12 {
			least = yearly
		}
		if len(payments) < least {
			continue
		}
		if s := fit(payments, interval, least, until); s != nil {
			return s
		}
	}
	return nil
}

// fit tries each of the newest payments as the one that was on time, and takes
// the schedule with the most payments near it.
func fit(payments []dated, interval, least int, until map[string]int) *Series {
	var best *Series
	bestAway := 0
	for _, anchor := range payments[max(0, len(payments)-maxAnchors):] {
		s, away := follow(payments, anchor, interval, least, until)
		if s != nil && (best == nil || len(s.Payments) > len(best.Payments) || len(s.Payments) == len(best.Payments) && away <= bestAway) {
			best, bestAway = s, away
		}
	}
	return best
}

// follow collects the payments near a schedule and returns how many days they
// are away from it in total. It returns nil unless they are regular.
func follow(payments []dated, anchor dated, interval, least int, until map[string]int) (*Series, int) {
	limit, r := tolerance[interval], rhythm{interval, anchor.day}
	type hit struct{ index, away int }
	hits := map[int]hit{}
	for i, p := range payments {
		step, away := r.nearest(p.day)
		if away > limit {
			continue
		}
		if h, ok := hits[step]; !ok || away < h.away {
			hits[step] = hit{i, away}
		}
	}
	steps := slices.Sorted(maps.Keys(hits))
	// Only what came after the last long break counts.
	first := len(steps) - 1
	for first > 0 && steps[first]-steps[first-1] <= 2 {
		first--
	}
	if first < 0 {
		return nil, 0
	}
	steps = steps[first:]
	count, dates := len(steps), steps[len(steps)-1]-steps[0]+1
	others := len(payments) - hits[steps[0]].index - count
	if count < least || 3*count < 2*dates || 4*others > count || count == minYearlyHits && dates > count {
		return nil, 0
	}
	s, total := Series{Schedule: Schedule{interval, anchor.Date}}, 0
	for _, step := range steps {
		s.Payments = append(s.Payments, payments[hits[step].index].Payment)
		total += hits[step].away
	}
	last := s.Last()
	if until[last.AccountID]-r.at(steps[len(steps)-1]+1) > graceDays || !alike(s.Payments, total, least, limit) {
		return nil, 0
	}
	return &s, total
}

// alike is stricter with payments of different amounts, because visits to a
// shop can look regular, too.
func alike(payments []Payment, away, least, limit int) bool {
	lowest, highest := payments[0].Amount.Minor(), payments[0].Amount.Minor()
	for _, p := range payments {
		lowest, highest = min(lowest, p.Amount.Minor()), max(highest, p.Amount.Minor())
	}
	if 10*highest <= 11*lowest {
		return true
	}
	if len(payments) == least && 2*highest > 3*lowest {
		return false
	}
	return 5*away <= 2*limit*len(payments)
}
