// Package recurring finds payments that come back and keeps what people decide
// about them. It never records a transaction. See ADR-0013.
package recurring

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
	"uuid"

	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/money"
	"github.com/pblumer/moolah/internal/space"
)

const (
	historyYears = 3
	// ahead is how many days the list of due payments covers.
	ahead = 42
	// silentDays is how long an account may have nothing new before its
	// payments count as missing.
	silentDays            = 180
	maxCounterpartyLength = 64
	maxPayments           = 100
)

var (
	ErrNotFound = errors.New("no such recurring payment")
	ErrInvalid  = errors.New("a recurring payment needs a counterparty, a category, a positive amount, a day and an interval")
)

// State is what a person decided.
type State string

const (
	Confirmed State = "confirmed"
	// Rejected ones are kept, so that they are not proposed again.
	Rejected State = "rejected"
)

// Recurring is a payment that a person confirmed, entered or rejected.
type Recurring struct {
	ID           string
	State        State
	Counterparty string
	CategoryID   string
	Schedule
	Amount money.Amount // positive; the category says whether it is income
	// Payments are the transactions it was based on; none if entered by hand.
	Payments  []string
	Version   int64
	ChangedBy string // login name, when read
	ChangedAt time.Time
}

// Input is what a person enters.
type Input struct {
	State        State       `json:"state"`
	Counterparty string      `json:"counterparty"`
	CategoryID   string      `json:"category_id"`
	Interval     int         `json:"interval"` // months
	Due          ledger.Date `json:"due"`
	Amount       string      `json:"amount"`
	Currency     string      `json:"currency"`
}

// Store persists decisions. Every change adds an audit event in the same
// transaction.
type Store interface {
	Recurring(ctx context.Context, scope space.Scope) ([]Recurring, error)
	// AddRecurring returns ledger.ErrConflict if somebody already decided about
	// one of the payments, and ledger.ErrNotFound if one does not exist.
	AddRecurring(ctx context.Context, scope space.Scope, op ledger.Operation, r Recurring) (id string, err error)
	// ChangeRecurring and DeleteRecurring return ErrNotFound, or
	// ledger.ErrConflict for an old version.
	ChangeRecurring(ctx context.Context, scope space.Scope, r Recurring) error
	DeleteRecurring(ctx context.Context, scope space.Scope, id string, version int64) error
	// PaymentParts returns current expenses and income that have a counterparty
	// and a category.
	PaymentParts(ctx context.Context, scope space.Scope, from, to ledger.Date) ([]Payment, error)
	// LastDays has the last day with an entry, by account.
	LastDays(ctx context.Context, scope space.Scope, until ledger.Date) (map[string]ledger.Date, error)
}

// Ledger knows the accounts and categories.
type Ledger interface {
	Accounts(ctx context.Context, scope space.Scope) ([]ledger.Account, error)
}

// Service implements the use cases.
type Service struct {
	store  Store
	ledger Ledger
	now    func() time.Time
}

// NewService returns a service on a store.
func NewService(store Store, accounts Ledger) *Service { return &Service{store, accounts, time.Now} }

// Known is a confirmed payment with the last one that arrived, if it was
// recognized.
type Known struct {
	Recurring
	Last *Payment
	// Paid are all payments of the last three years that belong to it.
	Paid []Payment
}

// Expects returns the amount to plan with: what was paid last, unless the
// decision is newer. Then a person saw the payments and chose the amount.
func (k Known) Expects() (a money.Amount, paid bool) {
	if k.Last != nil && k.Last.Amount.Currency() == k.Amount.Currency() && string(k.Last.Date) > k.ChangedAt.Format(time.DateOnly) {
		return k.Last.Amount, true
	}
	return k.Amount, false
}

// Dated is a due day with the payment that settled it, if there is one.
type Dated struct {
	Due  ledger.Date
	Paid *Payment
}

// Dates lists the due days including both limits. Each payment settles the one
// that is closest to it, so it can be early or late.
func (k Known) Dates(from, to ledger.Date) (out []Dated) {
	r, settled := k.rhythm(), map[int]*Payment{}
	for _, p := range k.Paid {
		step, _ := r.nearest(read(p.Date))
		if day := r.at(step); settled[day] == nil {
			settled[day] = &p
		}
	}
	for _, day := range k.Between(from, to) {
		out = append(out, Dated{day, settled[read(day).number]})
	}
	return out
}

// Expected is a day on which a confirmed payment is due.
type Expected struct {
	RecurringID string
	Date        ledger.Date
}

// Overview has everything about the recurring payments of a space.
type Overview struct {
	Confirmed  []Known
	Rejected   []Recurring
	Candidates []Series
	// Due covers the next six weeks without what was paid early.
	Due []Expected
}

// Overview looks at the last three years until today.
func (s *Service) Overview(ctx context.Context, scope space.Scope, today ledger.Date) (Overview, error) {
	if today == "" {
		today = ledger.Date(s.now().Format(time.DateOnly))
	}
	if _, err := ledger.ParseDate(string(today)); err != nil {
		return Overview{}, err
	}
	decided, err := s.store.Recurring(ctx, scope)
	if err != nil {
		return Overview{}, err
	}
	accounts, err := s.ledger.Accounts(ctx, scope)
	if err != nil {
		return Overview{}, err
	}
	payments, err := s.store.PaymentParts(ctx, scope, moved(today, -historyYears, 0), today)
	if err != nil {
		return Overview{}, err
	}
	reach, err := s.store.LastDays(ctx, scope, today)
	if err != nil {
		return Overview{}, err
	}
	closed := map[string]bool{}
	for _, a := range accounts {
		closed[a.ID] = a.Closed
		if reach[a.ID] = max(reach[a.ID], moved(today, 0, -silentDays)); a.Closed {
			reach[a.ID] = today
		}
	}
	found := slices.DeleteFunc(detect(payments, reach), func(s Series) bool { return closed[s.Last().CategoryID] })
	belongs := match(decided, found)

	var out Overview
	byParty, of := map[party][]Payment{}, parties()
	for _, p := range payments {
		byParty[of(p)] = append(byParty[of(p)], p)
	}
	last, members := map[string]*Payment{}, map[string][]Payment{}
	for i, series := range found {
		id := belongs[i]
		if id == "" {
			out.Candidates = append(out.Candidates, series)
			continue
		}
		if p := series.Last(); last[id] == nil || p.Date > last[id].Date {
			last[id] = &p
		}
		members[id] = append(members[id], series.Payments...)
	}
	for _, r := range decided {
		if r.State == Rejected {
			out.Rejected = append(out.Rejected, r)
			continue
		}
		same := byParty[r.party()]
		known := Known{Recurring: r, Last: last[r.ID], Paid: members[r.ID]}
		for _, p := range same {
			if r.covers(p) && !slices.Contains(members[r.ID], p) {
				known.Paid = append(known.Paid, p)
			}
		}
		out.Confirmed = append(out.Confirmed, known)
		for _, day := range r.Between(today, moved(today, 0, ahead)) {
			if !paidEarly(r, day, same) {
				out.Due = append(out.Due, Expected{r.ID, day})
			}
		}
	}
	slices.SortStableFunc(out.Due, func(a, b Expected) int { return cmp.Compare(a.Date, b.Date) })
	return out, nil
}

// moved expects a day that was checked before.
func moved(day ledger.Date, years, days int) ledger.Date {
	t, err := time.Parse(time.DateOnly, string(day))
	if err != nil {
		return day
	}
	return ledger.Date(t.AddDate(years, 0, days).Format(time.DateOnly))
}

// party is what the payments of one counterparty have in common.
type party struct{ counterparty, category, currency string }

// parties folds each name only once, because the same ones come again and again.
func parties() func(Payment) party {
	folded := map[string]string{}
	return func(p Payment) party {
		name, ok := folded[p.Counterparty]
		if !ok {
			name = ledger.Fold(p.Counterparty)
			folded[p.Counterparty] = name
		}
		return party{name, p.CategoryID, p.Amount.Currency()}
	}
}

func (r Recurring) party() party {
	return party{ledger.Fold(r.Counterparty), r.CategoryID, r.Amount.Currency()}
}

func (r Recurring) sameParty(p Payment) bool {
	return r.party() == party{ledger.Fold(p.Counterparty), p.CategoryID, p.Amount.Currency()}
}

// similar allows a change by a half.
func (r Recurring) similar(p Payment) bool {
	return 2*p.Amount.Minor() <= 3*r.Amount.Minor() && 3*p.Amount.Minor() >= 2*r.Amount.Minor()
}

// covers recognizes a payment of the same party without a series, for example
// the only one of a yearly bill that was entered by hand.
func (r Recurring) covers(p Payment) bool {
	_, away := r.rhythm().nearest(read(p.Date))
	return slices.Contains(r.Payments, p.TransactionID) || away <= tolerance[r.Interval] && r.similar(p)
}

// paidEarly expects payments of the same party.
func paidEarly(r Recurring, due ledger.Date, payments []Payment) bool {
	for _, p := range payments {
		if read(due).number-read(p.Date).number <= tolerance[r.Interval] && r.similar(p) {
			return true
		}
	}
	return false
}

// match finds the decision that each series belongs to, or "". Decisions are
// recognized by the payments they were based on, so a new price or another
// name does not matter. One that has none of them left, or never had any, takes
// the series of the same counterparty with the closest amount.
func match(decided []Recurring, found []Series) []string {
	belongs, taken := make([]string, len(found)), map[string]bool{}
	shared := func(r Recurring, s Series) (n int) {
		for _, p := range s.Payments {
			if slices.Contains(r.Payments, p.TransactionID) {
				n++
			}
		}
		return n
	}
	// A transaction can have several categories, so the same one comes first.
	for _, anyCategory := range []bool{false, true} {
		for i, s := range found {
			most := 0
			for _, r := range decided {
				if belongs[i] != "" && most == 0 || r.CategoryID != s.Last().CategoryID && (!anyCategory || taken[r.ID]) {
					continue
				}
				if n := shared(r, s); n > most {
					most, belongs[i] = n, r.ID
				}
			}
		}
		for _, id := range belongs {
			taken[id] = true
		}
	}
	for _, r := range decided {
		if taken[r.ID] {
			continue
		}
		best, nearest := -1, int64(0)
		for i, s := range found {
			last := s.Last()
			if belongs[i] != "" || s.Interval != r.Interval || !r.sameParty(last) {
				continue
			}
			away := last.Amount.Minor() - r.Amount.Minor()
			if away < 0 {
				away = -away
			}
			if best < 0 || away < nearest {
				best, nearest = i, away
			}
		}
		if best >= 0 {
			belongs[best] = r.ID
		}
	}
	return belongs
}

func (s *Service) check(ctx context.Context, scope space.Scope, in Input) (Recurring, error) {
	r := Recurring{State: in.State, Counterparty: strings.TrimSpace(in.Counterparty), CategoryID: in.CategoryID, Schedule: Schedule{in.Interval, in.Due}}
	if r.State != Confirmed && r.State != Rejected || !slices.Contains(Intervals, r.Interval) || r.Counterparty == "" ||
		!utf8.ValidString(r.Counterparty) || utf8.RuneCountInString(r.Counterparty) > maxCounterpartyLength || strings.ContainsFunc(r.Counterparty, unicode.IsControl) {
		return Recurring{}, ErrInvalid
	}
	if _, err := ledger.ParseDate(string(r.Due)); err != nil {
		return Recurring{}, err
	}
	var err error
	if r.Amount, err = money.Parse(in.Amount, in.Currency); err != nil {
		return Recurring{}, err
	}
	if r.Amount.Sign() <= 0 || r.Amount.Minor() > ledger.MaxMinor {
		return Recurring{}, ErrInvalid
	}
	accounts, err := s.ledger.Accounts(ctx, scope)
	if err != nil {
		return Recurring{}, err
	}
	if !slices.ContainsFunc(accounts, func(a ledger.Account) bool {
		return a.ID == r.CategoryID && a.Kind == ledger.Category && !a.Uncategorized
	}) {
		return Recurring{}, ledger.ErrAccount
	}
	return r, nil
}

// Add keeps a decision about the payments of a candidate, or a recurring
// payment entered by hand if there are none.
func (s *Service) Add(ctx context.Context, scope space.Scope, operation string, in Input, payments []string) error {
	if !scope.CanAsPerson(space.Post) {
		return space.ErrForbidden
	}
	op, err := ledger.NewOperation(scope, operation, "recurring.add", []any{in, payments})
	if err != nil {
		return err
	}
	r, err := s.check(ctx, scope, in)
	if err != nil {
		return err
	}
	r.Payments = slices.Clone(payments)
	slices.Sort(r.Payments)
	if r.Payments = slices.Compact(r.Payments); len(r.Payments) > maxPayments || r.State == Rejected && len(r.Payments) == 0 {
		return ErrInvalid
	}
	r.ID = uuid.NewV7().String()
	_, err = s.store.AddRecurring(ctx, scope, op, r)
	return err
}

// Change replaces what was entered. The payments it is based on stay.
func (s *Service) Change(ctx context.Context, scope space.Scope, id string, version int64, in Input) error {
	if !scope.CanAsPerson(space.Post) {
		return space.ErrForbidden
	}
	decided, err := s.store.Recurring(ctx, scope)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(decided, func(r Recurring) bool { return r.ID == id }) {
		return ErrNotFound
	}
	r, err := s.check(ctx, scope, in)
	if err != nil {
		return err
	}
	r.ID, r.Version = id, version
	return s.store.ChangeRecurring(ctx, scope, r)
}

// Delete forgets a decision. If the payments go on, they are proposed again.
func (s *Service) Delete(ctx context.Context, scope space.Scope, id string, version int64) error {
	if !scope.CanAsPerson(space.Post) {
		return space.ErrForbidden
	}
	return s.store.DeleteRecurring(ctx, scope, id, version)
}
