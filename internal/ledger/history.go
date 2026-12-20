package ledger

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"time"

	"github.com/pblumer/moolah/internal/money"
	"github.com/pblumer/moolah/internal/space"
)

// HistoryPart is the part of a current transaction that has one category, or
// a payment to or from another space.
type HistoryPart struct {
	// TransactionID is that of the expense for its refunds, too.
	TransactionID string
	Date          Date
	Kind          EntryKind
	AccountID     string // that holds the money
	CategoryID    string // empty for movements
	Counterparty  string
	// Amount is positive for expenses, income and movements, and negative for
	// refunds. It is in its own currency if there is no rate.
	Amount money.Amount
}

// Month of the part, for example "2026-12".
func (p HistoryPart) Month() string { return string(p.Date[:7]) }

// History returns what the monthly reports of these days add up, part by part
// and converted in the same way.
func (s *Service) History(ctx context.Context, scope space.Scope, from, to Date, currency string) ([]HistoryPart, error) {
	conv, err := s.converterTo(ctx, scope, to, currency)
	if err != nil {
		return nil, err
	}
	parts, err := s.store.HistoryParts(ctx, scope, from, to)
	if err != nil {
		return nil, err
	}
	for i, p := range parts {
		converted, ok, err := conv.convert(p.Amount, p.Date)
		if err != nil {
			return nil, err
		}
		if ok {
			parts[i].Amount = converted
		}
	}
	return parts, nil
}

// Converted uses the rate of the day. Without one, ok is false.
func (s *Service) Converted(ctx context.Context, scope space.Scope, a money.Amount, day Date, currency string) (out money.Amount, ok bool, err error) {
	conv, err := s.converterTo(ctx, scope, day, currency)
	if err != nil {
		return money.Amount{}, false, err
	}
	return conv.convert(a, day)
}

// ConvertedAll converts amounts with the rates of one day. Without one for a
// currency, ok is false.
func (s *Service) ConvertedAll(ctx context.Context, scope space.Scope, amounts []money.Amount, day Date, currency string) (out []money.Amount, ok bool, err error) {
	conv, err := s.converterTo(ctx, scope, day, currency)
	if err != nil {
		return nil, false, err
	}
	for _, a := range amounts {
		converted, ok, err := conv.convert(a, day)
		if !ok || err != nil {
			return nil, false, err
		}
		out = append(out, converted)
	}
	return out, true, nil
}

// Records are what is known about an account, to tell months without payments
// from months that nobody recorded.
type Records struct {
	First, Last Date            // of everything recorded
	Months      map[string]bool // with something recorded
	Statements  []Period        // that booked imports state
}

// Period includes both days.
type Period struct{ From, To Date }

// Records returns them by account that holds money.
func (s *Service) Records(ctx context.Context, scope space.Scope) (map[string]Records, error) {
	out, err := s.store.Records(ctx, scope)
	if err != nil {
		return nil, err
	}
	for id, r := range out {
		r.Statements = joined(r.Statements)
		out[id] = r
	}
	return out, nil
}

// StatedPeriod is empty unless the file says which days it covers.
func (i StatementInfo) StatedPeriod() (Period, bool) {
	p := Period{Date(i.From), Date(i.To)}
	if p.From == "" && i.Opening != nil {
		p.From = Date(i.Opening.Date)
	}
	if p.To == "" && i.Closing != nil {
		p.To = Date(i.Closing.Date)
	}
	_, first := ParseDate(string(p.From))
	_, last := ParseDate(string(p.To))
	return p, first == nil && last == nil && p.From <= p.To
}

// joined merges periods that overlap or follow each other without a gap.
func joined(all []Period) (out []Period) {
	slices.SortFunc(all, func(a, b Period) int { return cmp.Or(cmp.Compare(a.From, b.From), cmp.Compare(a.To, b.To)) })
	for _, p := range all {
		if n := len(out); n > 0 && dayBefore(p.From) <= out[n-1].To {
			out[n-1].To = max(out[n-1].To, p.To)
			continue
		}
		out = append(out, p)
	}
	return out
}

// Cover says whether the records have the whole month. Either statements state
// all of its days, or something is recorded in the month, until its first day
// and after its last one. A month without anything recorded is never covered
// by the second rule, because nobody knows whether a statement is missing.
func (r Records) Cover(month string) bool {
	first := Date(month + "-01")
	start, err := time.Parse(time.DateOnly, string(first))
	if err != nil {
		return false
	}
	last := Date(start.AddDate(0, 1, -1).Format(time.DateOnly))
	if slices.ContainsFunc(r.Statements, func(p Period) bool { return p.From <= first && p.To >= last }) {
		return true
	}
	return r.Months[month] && r.First <= first && r.Last >= last
}

// Recorded lists the months with something, oldest first.
func (r Records) Recorded() []string { return slices.Sorted(maps.Keys(r.Months)) }
