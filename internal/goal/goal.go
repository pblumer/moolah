// Package goal keeps saving goals. A goal counts the whole balance of one
// account or amounts that a person assigns by hand. Assigning is not a
// transaction and not an expense; nothing here changes the ledger. See
// ADR-0014.
package goal

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
	"uuid"

	"github.com/pblumer/moolah/internal/forecast"
	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/money"
	"github.com/pblumer/moolah/internal/recurring"
	"github.com/pblumer/moolah/internal/space"
)

var (
	// ErrNotFound is a goal that does not exist in the space.
	ErrNotFound = errors.New("no such goal")
	// ErrInvalid is a goal that cannot be kept.
	ErrInvalid = errors.New("a goal needs a name, an amount above zero and either one account or amounts of accounts in its currency")
	// ErrTaken is an account that another goal counts as a whole, or one that
	// is assigned by hand and is wanted as a whole.
	ErrTaken = errors.New("an account counts either as a whole for one goal or by hand")
)

const (
	maxName  = 64
	maxParts = 20
)

// Part is an amount of an account that a person assigned to a goal.
type Part struct {
	AccountID string
	Amount    money.Amount
}

// Goal is what a person wants to save.
type Goal struct {
	ID     string
	Name   string
	Target money.Amount
	Due    ledger.Date // empty without a day
	// AccountID counts the whole balance of an account; otherwise Parts count.
	AccountID string
	Parts     []Part
	Version   int64
	ChangedBy string
	ChangedAt time.Time
}

// PartInput is an assigned amount as a person enters it.
type PartInput struct {
	AccountID string `json:"account_id"`
	Amount    string `json:"amount"`
}

// Input is a goal as a person enters it.
type Input struct {
	Name      string      `json:"name"`
	Amount    string      `json:"amount"`
	Currency  string      `json:"currency"`
	Due       ledger.Date `json:"due"`
	AccountID string      `json:"account_id"`
	Parts     []PartInput `json:"parts"`
}

// Store keeps goals apart from the ledger. It refuses an account that is
// counted twice with ErrTaken, in the same transaction as the change.
type Store interface {
	Goals(ctx context.Context, scope space.Scope) ([]Goal, error)
	AddGoal(ctx context.Context, scope space.Scope, op ledger.Operation, g Goal) (string, error)
	ChangeGoal(ctx context.Context, scope space.Scope, g Goal) error
	DeleteGoal(ctx context.Context, scope space.Scope, id string, version int64) error
	Balances(ctx context.Context, scope space.Scope, accountIDs []string, days ...ledger.Date) ([]map[string][]money.Amount, error)
}

// Ledger knows the accounts.
type Ledger interface {
	Accounts(ctx context.Context, scope space.Scope) ([]ledger.Account, error)
}

// Forecasts tell what the months to come leave.
type Forecasts interface {
	Year(ctx context.Context, scope space.Scope, in forecast.Settings) (forecast.Forecast, error)
}

// Reserves tell what should be set aside for bills that are not monthly.
type Reserves interface {
	Reserves(ctx context.Context, scope space.Scope, today ledger.Date) (recurring.Reserves, error)
}

// Spaces know the currency of a space.
type Spaces interface {
	Get(ctx context.Context, scope space.Scope) (space.Space, error)
}

// Service keeps goals and calculates their progress.
type Service struct {
	store     Store
	ledger    Ledger
	forecasts Forecasts
	reserves  Reserves
	spaces    Spaces
}

// NewService returns a service that reads from others.
func NewService(store Store, accounts Ledger, forecasts Forecasts, reserves Reserves, spaces Spaces) *Service {
	return &Service{store, accounts, forecasts, reserves, spaces}
}

// saves is an account that can count for a goal.
func saves(a ledger.Account) bool {
	return (a.Kind == ledger.Bank || a.Kind == ledger.Cash) && !a.Closed
}

func (s *Service) check(ctx context.Context, scope space.Scope, in Input) (Goal, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" || utf8.RuneCountInString(name) > maxName || !printable(name) || len(in.Parts) > maxParts ||
		in.AccountID != "" && len(in.Parts) > 0 {
		return Goal{}, ErrInvalid
	}
	target, err := money.Parse(in.Amount, in.Currency)
	if err != nil {
		return Goal{}, err
	}
	if target.Sign() <= 0 {
		return Goal{}, ErrInvalid
	}
	if in.Due != "" {
		if _, err := ledger.ParseDate(string(in.Due)); err != nil {
			return Goal{}, err
		}
	}
	accounts, err := s.ledger.Accounts(ctx, scope)
	if err != nil {
		return Goal{}, err
	}
	fits := func(id string) bool {
		return slices.ContainsFunc(accounts, func(a ledger.Account) bool { return a.ID == id && saves(a) && a.Currency == target.Currency() })
	}
	g := Goal{Name: name, Target: target, Due: in.Due, AccountID: in.AccountID}
	if in.AccountID != "" && !fits(in.AccountID) {
		return Goal{}, ledger.ErrAccount
	}
	for _, p := range in.Parts {
		if !fits(p.AccountID) || slices.ContainsFunc(g.Parts, func(other Part) bool { return other.AccountID == p.AccountID }) {
			return Goal{}, ledger.ErrAccount
		}
		amount, err := money.Parse(p.Amount, target.Currency())
		if err != nil {
			return Goal{}, err
		}
		if amount.Sign() <= 0 {
			return Goal{}, ErrInvalid
		}
		g.Parts = append(g.Parts, Part{p.AccountID, amount})
	}
	return g, nil
}

func printable(s string) bool {
	return utf8.ValidString(s) && !strings.ContainsFunc(s, func(r rune) bool { return r < ' ' || r == 0x7f })
}

// Add keeps a new goal. Owners and editors decide about goals.
func (s *Service) Add(ctx context.Context, scope space.Scope, operation string, in Input) (string, error) {
	if !scope.CanAsPerson(space.Post) {
		return "", space.ErrForbidden
	}
	op, err := ledger.NewOperation(scope, operation, "goal.add", in)
	if err != nil {
		return "", err
	}
	g, err := s.check(ctx, scope, in)
	if err != nil {
		return "", err
	}
	g.ID = uuid.NewV7().String()
	return s.store.AddGoal(ctx, scope, op, g)
}

// Change replaces a goal, with what is assigned to it.
func (s *Service) Change(ctx context.Context, scope space.Scope, id string, version int64, in Input) error {
	if !scope.CanAsPerson(space.Post) {
		return space.ErrForbidden
	}
	all, err := s.store.Goals(ctx, scope)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(all, func(g Goal) bool { return g.ID == id }) {
		return ErrNotFound
	}
	g, err := s.check(ctx, scope, in)
	if err != nil {
		return err
	}
	g.ID, g.Version = id, version
	return s.store.ChangeGoal(ctx, scope, g)
}

// Delete removes a goal. The money stays where it is.
func (s *Service) Delete(ctx context.Context, scope space.Scope, id string, version int64) error {
	if !scope.CanAsPerson(space.Post) {
		return space.ErrForbidden
	}
	return s.store.DeleteGoal(ctx, scope, id, version)
}

// Progress is how far a goal is.
type Progress struct {
	Goal
	Saved   money.Amount // the balance, or what is assigned
	Missing money.Amount // never below zero
	// Months are left until the month of the day, at least one; PerMonth is
	// what is missing divided by them, rounded up. Both are zero without a day.
	Months   int
	PerMonth *money.Amount
}

// Over is an account with more assigned than it has.
type Over struct {
	AccountID         string
	Assigned, Balance money.Amount
}

// Overview has all goals and what is left of the money. Amounts beside the
// goals are in the currency of the space.
type Overview struct {
	Today    ledger.Date
	Currency string
	Goals    []Progress
	Over     []Over
	// Money is in the accounts that hold money in the currency of the space;
	// LeftOut are those in other currencies.
	Money   money.Amount
	LeftOut []string
	// Reserved should be set aside today for bills that are not monthly.
	Reserved money.Amount
	// Assigned is what goals in the currency of the space count.
	Assigned money.Amount
	// Free is Money less Reserved and Assigned.
	Free money.Amount
	// PerMonth is what goals in the currency of the space need each month.
	PerMonth money.Amount
	// Left is what the forecast leaves on average in the months from this one to
	// the end of its twelve, as planned or else as so far; nil if unknown.
	Left     *money.Amount
	Estimate string // "planned" or "usual"
}

// months counts from the month of today to that of the day, at least one.
func months(today, due ledger.Date) int {
	t, _ := time.Parse(time.DateOnly, string(today))
	d, _ := time.Parse(time.DateOnly, string(due))
	return max(1, (d.Year()-t.Year())*12+int(d.Month())-int(t.Month()))
}

// divide rounds up, so that the months add up to at least what is missing.
func divide(a money.Amount, by int) (money.Amount, error) {
	n := int64(by)
	return money.Restore((a.Minor()+n-1)/n, a.Currency(), a.Scale())
}

// progress calculates a goal with the balances of today.
func progress(g Goal, today ledger.Date, balance func(id, currency string) money.Amount) (Progress, error) {
	zero, err := money.Restore(0, g.Target.Currency(), g.Target.Scale())
	if err != nil {
		return Progress{}, err
	}
	p := Progress{Goal: g, Saved: zero}
	if g.AccountID != "" {
		p.Saved = balance(g.AccountID, g.Target.Currency())
	}
	for _, part := range g.Parts {
		if p.Saved, err = p.Saved.Add(part.Amount); err != nil {
			return p, err
		}
	}
	if p.Missing, err = g.Target.Sub(p.Saved); err != nil {
		return p, err
	}
	if p.Missing.Sign() < 0 {
		p.Missing = zero
	}
	if g.Due != "" {
		p.Months = months(today, g.Due)
		per, err := divide(p.Missing, p.Months)
		if err != nil {
			return p, err
		}
		p.PerMonth = &per
	}
	return p, nil
}

// List calculates the progress of all goals at the end of today, by default
// that of the server.
func (s *Service) List(ctx context.Context, scope space.Scope, today ledger.Date) (Overview, error) {
	if today == "" {
		today = ledger.Date(time.Now().Format(time.DateOnly))
	}
	if _, err := ledger.ParseDate(string(today)); err != nil {
		return Overview{}, err
	}
	about, err := s.spaces.Get(ctx, scope)
	if err != nil {
		return Overview{}, err
	}
	zero, err := money.New(0, about.Currency)
	if err != nil {
		return Overview{}, err
	}
	out := Overview{Today: today, Currency: about.Currency, Goals: []Progress{}, Over: []Over{}, LeftOut: []string{},
		Money: zero, Reserved: zero, Assigned: zero, Free: zero, PerMonth: zero}
	goals, err := s.store.Goals(ctx, scope)
	if err != nil {
		return Overview{}, err
	}
	accounts, err := s.ledger.Accounts(ctx, scope)
	if err != nil {
		return Overview{}, err
	}
	var ids []string
	for _, a := range accounts {
		if a.Kind == ledger.Bank || a.Kind == ledger.Cash || a.Kind == ledger.Card {
			ids = append(ids, a.ID)
		}
	}
	sums, err := s.store.Balances(ctx, scope, ids, today)
	if err != nil {
		return Overview{}, err
	}
	balance := func(id, currency string) money.Amount {
		for _, a := range sums[0][id] {
			if a.Currency() == currency {
				return a
			}
		}
		empty, _ := money.New(0, currency)
		return empty
	}
	for _, a := range accounts {
		if !slices.Contains(ids, a.ID) || a.Closed {
			continue
		}
		if a.Currency != about.Currency {
			out.LeftOut = append(out.LeftOut, a.ID)
			continue
		}
		if out.Money, err = out.Money.Add(balance(a.ID, about.Currency)); err != nil {
			return Overview{}, err
		}
	}

	assigned := map[string]money.Amount{}
	for _, g := range goals {
		p, err := progress(g, today, balance)
		if err != nil {
			return Overview{}, err
		}
		out.Goals = append(out.Goals, p)
		for _, part := range g.Parts {
			sum, ok := assigned[part.AccountID]
			if !ok {
				sum = part.Amount
			} else if sum, err = sum.Add(part.Amount); err != nil {
				return Overview{}, err
			}
			assigned[part.AccountID] = sum
		}
		if g.Target.Currency() != about.Currency {
			continue
		}
		if out.Assigned, err = out.Assigned.Add(p.Saved); err != nil {
			return Overview{}, err
		}
		if p.PerMonth != nil {
			if out.PerMonth, err = out.PerMonth.Add(*p.PerMonth); err != nil {
				return Overview{}, err
			}
		}
	}
	for id, sum := range assigned {
		have := balance(id, sum.Currency())
		if c, err := sum.Compare(have); err != nil || c > 0 {
			if err != nil {
				return Overview{}, err
			}
			out.Over = append(out.Over, Over{id, sum, have})
		}
	}
	slices.SortFunc(out.Over, func(a, b Over) int { return cmp.Compare(a.AccountID, b.AccountID) })

	reserves, err := s.reserves.Reserves(ctx, scope, today)
	if err != nil {
		return Overview{}, err
	}
	for _, t := range reserves.Totals {
		if t.Now.Currency() == about.Currency {
			out.Reserved = t.Now
		}
	}
	if out.Free, err = out.Money.Sub(out.Reserved); err != nil {
		return Overview{}, err
	}
	if out.Free, err = out.Free.Sub(out.Assigned); err != nil {
		return Overview{}, err
	}
	if err := s.left(ctx, scope, &out); err != nil {
		return Overview{}, err
	}
	return out, nil
}

// left takes the average of the months from this one to the end of the
// forecast.
func (s *Service) left(ctx context.Context, scope space.Scope, out *Overview) error {
	f, err := s.forecasts.Year(ctx, scope, forecast.Settings{Today: out.Today, First: string(out.Today[:7])})
	if errors.Is(err, forecast.ErrSettings) {
		return nil
	}
	if err != nil || f.Currency != out.Currency {
		return err
	}
	year, estimate := f.Totals.Left.Planned, "planned"
	if year == nil {
		year, estimate = f.Totals.Left.Usual, "usual"
	}
	if year == nil {
		return nil
	}
	sum, err := money.New(0, out.Currency)
	if err != nil {
		return err
	}
	count := 0
	for i, m := range f.Months {
		if m.Open {
			if sum, err = sum.Add(year[i]); err != nil {
				return err
			}
			count++
		}
	}
	if count == 0 {
		return nil
	}
	n := int64(count)
	minor := sum.Minor() / n
	if sum.Minor()%n != 0 && sum.Minor() < 0 {
		minor-- // round down, also below zero
	}
	average, err := money.Restore(minor, sum.Currency(), sum.Scale())
	if err != nil {
		return err
	}
	out.Left, out.Estimate = &average, estimate
	return nil
}
