// Package budget plans income and expenses for twelve months. A draft can
// change; what was adopted stays as it is. See ADR-0013.
package budget

import (
	"context"
	"errors"
	"time"
	"uuid"

	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/money"
	"github.com/pblumer/moolah/internal/space"
)

// Months of a budget.
const Months = 12

var (
	ErrNotFound = errors.New("no such budget")
	ErrMonth    = errors.New("not a month such as 2027-01")
	ErrOverlap  = errors.New("another budget has some of these months")
	ErrDraft    = errors.New("the budget already has a draft")
	ErrState    = errors.New("only a draft can change")
	ErrLines    = errors.New("a line needs its own category and twelve amounts that are not negative or too large")
	ErrEmpty    = errors.New("the draft has no lines")
	ErrCurrency = errors.New("the budgets have different currencies")
)

// TwiceError names a category that has a line although its main category has
// one, too.
type TwiceError struct{ CategoryID string }

func (TwiceError) Error() string { return "a category and its subcategory both have a line" }

// ClosedError names the categories that were closed, so that a person can
// decide what to do with their lines.
type ClosedError struct{ CategoryIDs []string }

func (ClosedError) Error() string { return "the draft has closed categories" }

// State of a revision.
type State string

const (
	Draft    State = "draft"
	Adopted  State = "adopted"
	Archived State = "archived"
)

// Movement is a line without a category: payments to or from other spaces.
type Movement string

const (
	Sent     Movement = "sent"
	Received Movement = "received"
)

// Year has an amount for each month, in the order of the budget.
type Year [Months]money.Amount

// Total adds up the months.
func (y Year) Total() (sum money.Amount, err error) {
	sum = y[0]
	for _, a := range y[1:] {
		if sum, err = sum.Add(a); err != nil {
			return sum, err
		}
	}
	return sum, nil
}

func (y *Year) add(other Year) (err error) {
	for i := range y {
		if y[i], err = y[i].Add(other[i]); err != nil {
			return err
		}
	}
	return nil
}

// Line has either a category or a movement. A line of a main category covers
// its subcategories.
type Line struct {
	CategoryID string
	Movement   Movement
	Amounts    Year
}

// About is a revision without its lines.
type About struct {
	ID        string // of the revision
	Number    int    // counts the revisions of the budget
	State     State
	Version   int64 // counts the changes of the draft
	CreatedBy string
	CreatedAt time.Time
	AdoptedBy string // empty for drafts
	AdoptedAt time.Time
}

// Budget covers twelve months from the first one.
type Budget struct {
	ID        string
	First     string // month, for example "2027-01"
	Currency  string
	Scale     int
	Revisions []About // newest first
}

// Totals are the sums of all lines.
type Totals struct {
	Income, Expenses, Sent, Received Year
	// Left is what remains of income and received payments.
	Left Year
}

// Revision is what was planned at one time.
type Revision struct {
	About
	BudgetID        string
	First, Currency string
	Scale           int
	Lines           []Line
	Totals          Totals
	// Proposal is what a draft was started with, or nil. It does not change with
	// the lines.
	Proposal *Proposal
}

// Store persists budgets. Every change adds an audit event in the same
// transaction. Functions for one revision return ErrNotFound if there is none
// in this space.
type Store interface {
	// Budgets returns the newest period first.
	Budgets(ctx context.Context, scope space.Scope) ([]Budget, error)
	// BudgetRevision returns lines without totals.
	BudgetRevision(ctx context.Context, scope space.Scope, id string) (Revision, error)
	// StartBudget adds a draft and, for a new period, the budget. It returns
	// ErrDraft, ErrOverlap, or ErrCurrency if the budget has another one than
	// the lines. The draft in replaces, if any, is deleted at the same time; it
	// must be one of the same period.
	StartBudget(ctx context.Context, scope space.Scope, op ledger.Operation, r Revision, replaces Version) (id string, err error)
	// SaveBudget replaces all lines of a draft. Like DiscardBudget and
	// AdoptBudget, it returns ErrState unless it is a draft, and
	// ledger.ErrConflict for an old version.
	SaveBudget(ctx context.Context, scope space.Scope, id string, version int64, lines []Line) error
	// DiscardBudget deletes a draft, and the budget if nothing is left of it.
	DiscardBudget(ctx context.Context, scope space.Scope, id string, version int64) error
	// AdoptBudget archives the revision that was adopted before. It returns
	// ErrEmpty, or a ClosedError for categories that were not in that one.
	AdoptBudget(ctx context.Context, scope space.Scope, op ledger.Operation, id string, version int64, at time.Time) error
}

// Ledger knows the categories and what happened.
type Ledger interface {
	Accounts(ctx context.Context, scope space.Scope) ([]ledger.Account, error)
	MonthIn(ctx context.Context, scope space.Scope, month, currency string) (ledger.Month, error)
	History(ctx context.Context, scope space.Scope, from, to ledger.Date, currency string) ([]ledger.HistoryPart, error)
	Records(ctx context.Context, scope space.Scope) (map[string]ledger.Records, error)
	Converted(ctx context.Context, scope space.Scope, a money.Amount, day ledger.Date, currency string) (money.Amount, bool, error)
}

// Spaces knows the currency of a space.
type Spaces interface {
	Get(ctx context.Context, scope space.Scope) (space.Space, error)
}

// Service implements the use cases.
type Service struct {
	store     Store
	ledger    Ledger
	spaces    Spaces
	recurring Recurring
	now       func() time.Time
}

// NewService returns a service on a store.
func NewService(store Store, accounts Ledger, spaces Spaces, payments Recurring) *Service {
	return &Service{store, accounts, spaces, payments, time.Now}
}

// Budgets returns all budgets with their revisions.
func (s *Service) Budgets(ctx context.Context, scope space.Scope) ([]Budget, error) {
	return s.store.Budgets(ctx, scope)
}

// Revision returns one revision with its lines and totals.
func (s *Service) Revision(ctx context.Context, scope space.Scope, id string) (Revision, error) {
	r, err := s.store.BudgetRevision(ctx, scope, id)
	if err != nil {
		return Revision{}, err
	}
	types, err := s.categories(ctx, scope)
	if err != nil {
		return Revision{}, err
	}
	r.Totals, err = total(r, types)
	return r, err
}

func (s *Service) categories(ctx context.Context, scope space.Scope) (map[string]ledger.Account, error) {
	accounts, err := s.ledger.Accounts(ctx, scope)
	if err != nil {
		return nil, err
	}
	out := map[string]ledger.Account{}
	for _, a := range accounts {
		if a.Kind == ledger.Category {
			out[a.ID] = a
		}
	}
	return out, nil
}

func total(r Revision, categories map[string]ledger.Account) (t Totals, err error) {
	zero, err := money.Restore(0, r.Currency, r.Scale)
	if err != nil {
		return t, err
	}
	for i := range Months {
		t.Income[i], t.Expenses[i], t.Sent[i], t.Received[i] = zero, zero, zero, zero
	}
	for _, l := range r.Lines {
		sum := &t.Expenses
		switch {
		case l.Movement == Sent:
			sum = &t.Sent
		case l.Movement == Received:
			sum = &t.Received
		case categories[l.CategoryID].Type == ledger.Income:
			sum = &t.Income
		}
		if err := sum.add(l.Amounts); err != nil {
			return t, err
		}
	}
	t.Left = t.Income
	if err := t.Left.add(t.Received); err != nil {
		return t, err
	}
	for _, less := range []Year{t.Expenses, t.Sent} {
		for i := range less {
			less[i] = less[i].Neg()
		}
		if err := t.Left.add(less); err != nil {
			return t, err
		}
	}
	return t, nil
}

// Start makes a draft for the twelve months from first. It is empty, or a copy
// of another revision of this space.
func (s *Service) Start(ctx context.Context, scope space.Scope, operation, first, copyID string) (Revision, error) {
	if !scope.Can(space.Prepare) {
		return Revision{}, space.ErrForbidden
	}
	op, err := ledger.NewOperation(scope, operation, "budget.start", []string{first, copyID})
	if err != nil {
		return Revision{}, err
	}
	if _, err := ledger.ParseDate(first + "-01"); err != nil {
		return Revision{}, ErrMonth
	}
	about, err := s.spaces.Get(ctx, scope)
	if err != nil {
		return Revision{}, err
	}
	zero, err := money.New(0, about.Currency)
	if err != nil {
		return Revision{}, err
	}
	r := Revision{About: About{ID: uuid.NewV7().String(), CreatedBy: scope.PersonID(), CreatedAt: s.now()},
		BudgetID: uuid.NewV7().String(), First: first, Currency: about.Currency, Scale: zero.Scale()}
	if copyID != "" {
		from, err := s.store.BudgetRevision(ctx, scope, copyID)
		if err != nil {
			return Revision{}, err
		}
		// An existing budget keeps its currency, also if that of the space changed.
		if r.Lines = from.Lines; from.First == first {
			r.Currency, r.Scale = from.Currency, from.Scale
		} else if from.Currency != r.Currency || from.Scale != r.Scale {
			return Revision{}, ErrCurrency
		}
	}
	id, err := s.store.StartBudget(ctx, scope, op, r, Version{})
	if err != nil {
		return Revision{}, err
	}
	return s.Revision(ctx, scope, id)
}

// LineInput is a line as a person enters it.
type LineInput struct {
	CategoryID string   `json:"category_id"`
	Movement   Movement `json:"movement"`
	Amounts    []string `json:"amounts"`
}

// Save replaces all lines of a draft.
func (s *Service) Save(ctx context.Context, scope space.Scope, id string, version int64, in []LineInput) (Revision, error) {
	if !scope.Can(space.Prepare) {
		return Revision{}, space.ErrForbidden
	}
	r, err := s.store.BudgetRevision(ctx, scope, id)
	if err != nil {
		return Revision{}, err
	}
	categories, err := s.categories(ctx, scope)
	if err != nil {
		return Revision{}, err
	}
	lines, err := readLines(in, r.Currency, categories)
	if err != nil {
		return Revision{}, err
	}
	r.Lines = lines
	if _, err := total(r, categories); err != nil {
		return Revision{}, err
	}
	if err := s.store.SaveBudget(ctx, scope, id, version, lines); err != nil {
		return Revision{}, err
	}
	return s.Revision(ctx, scope, id)
}

// readLines accepts closed categories, because a copy can have some. They
// matter when the draft is adopted.
func readLines(in []LineInput, currency string, categories map[string]ledger.Account) ([]Line, error) {
	lines, seen := []Line{}, map[string]bool{}
	for _, l := range in {
		key := l.CategoryID + string(l.Movement)
		c, known := categories[l.CategoryID]
		valid := l.Movement == "" && known && !c.Uncategorized ||
			l.CategoryID == "" && (l.Movement == Sent || l.Movement == Received)
		if !valid || seen[key] || len(l.Amounts) != Months {
			return nil, ErrLines
		}
		seen[key] = true
		line := Line{CategoryID: l.CategoryID, Movement: l.Movement}
		for i, text := range l.Amounts {
			a, err := money.Parse(text, currency)
			if err != nil {
				return nil, err
			}
			if a.Sign() < 0 || a.Minor() > ledger.MaxMinor {
				return nil, ErrLines
			}
			line.Amounts[i] = a
		}
		lines = append(lines, line)
	}
	for _, l := range lines {
		if parent := categories[l.CategoryID].ParentID; parent != "" && seen[parent] {
			return nil, TwiceError{l.CategoryID}
		}
	}
	return lines, nil
}

// Discard deletes a draft.
func (s *Service) Discard(ctx context.Context, scope space.Scope, id string, version int64) error {
	if !scope.Can(space.Prepare) {
		return space.ErrForbidden
	}
	return s.store.DiscardBudget(ctx, scope, id, version)
}

// Adopt makes a draft the budget that counts. The one before is archived.
func (s *Service) Adopt(ctx context.Context, scope space.Scope, operation, id string, version int64) (Revision, error) {
	if !scope.CanAsPerson(space.Post) {
		return Revision{}, space.ErrForbidden
	}
	op, err := ledger.NewOperation(scope, operation, "budget.adopt", []any{id, version})
	if err != nil {
		return Revision{}, err
	}
	if err := s.store.AdoptBudget(ctx, scope, op, id, version, s.now()); err != nil {
		return Revision{}, err
	}
	return s.Revision(ctx, scope, id)
}
