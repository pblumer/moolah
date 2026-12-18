// Package ledger records balanced, unchangeable journal entries. Amounts are
// signed: debit is positive, credit is negative. See ADR-0002 and ADR-0010.
package ledger

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"time"
	"uuid"

	"github.com/pblumer/moolah/internal/money"
	"github.com/pblumer/moolah/internal/space"
)

const (
	// MaxMinor keeps sums far away from the limits of int64: ten trillion
	// francs per posting.
	MaxMinor    = 1_000_000_000_000_000
	maxPostings = 500
)

var (
	ErrNotFound   = errors.New("no such entry")
	ErrOperation  = errors.New("the operation ID is missing or was used for something else")
	ErrDate       = errors.New("not a calendar date such as 2026-12-31")
	ErrPostings   = errors.New("an entry needs 2 to 500 postings with amounts that are not zero or too large")
	ErrUnbalanced = errors.New("the postings do not add up to zero in every currency")
	ErrAccount    = errors.New("no such account, or it has another currency")
	ErrType       = errors.New("not a valid account type or currency")
	ErrReversed   = errors.New("the entry is already reversed or is itself a reversal")
)

// Type of an account.
type Type string

const (
	Asset     Type = "asset"
	Liability Type = "liability"
	Income    Type = "income"
	Expense   Type = "expense"
	Equity    Type = "equity"
)

// Account collects postings. Without a currency it accepts all of them.
type Account struct {
	ID       string
	Type     Type
	Currency string
}

// Date is a calendar day without time or zone, for example "2026-12-31".
type Date string

// ParseDate checks that the day exists.
func ParseDate(text string) (Date, error) {
	if t, err := time.Parse(time.DateOnly, text); err != nil || t.Year() < 1900 {
		return "", ErrDate
	}
	return Date(text), nil
}

// Posting adds an amount to an account.
type Posting struct {
	AccountID string
	Amount    money.Amount
}

// Draft is an entry before it is recorded.
type Draft struct {
	Date     Date
	Postings []Posting
}

func (d Draft) validate() error {
	if _, err := ParseDate(string(d.Date)); err != nil {
		return err
	}
	if len(d.Postings) < 2 || len(d.Postings) > maxPostings {
		return ErrPostings
	}
	sums := map[string]money.Amount{}
	for _, p := range d.Postings {
		if m := p.Amount.Minor(); m == 0 || m > MaxMinor || m < -MaxMinor {
			return ErrPostings
		}
		sum, ok := sums[p.Amount.Currency()]
		if !ok {
			sums[p.Amount.Currency()] = p.Amount
			continue
		}
		sum, err := sum.Add(p.Amount)
		if err != nil {
			return err
		}
		sums[p.Amount.Currency()] = sum
	}
	for _, sum := range sums {
		if sum.Sign() != 0 {
			return ErrUnbalanced
		}
	}
	return nil
}

// Entry is a recorded draft.
type Entry struct {
	ID string
	Draft
	Reverses   string // ID of the entry this one cancels, if any
	ReversedBy string // ID of the entry that cancels this one, if any
	CreatedBy  string // person
	CreatedAt  time.Time
}

// Operation identifies a command, so that repeating it has no further effect.
type Operation struct {
	ID string
	// Hash covers everything the command does.
	Hash [sha256.Size]byte
}

func newOperation(scope space.Scope, id, kind string, input any) (Operation, error) {
	parsed, err := uuid.Parse(id)
	if err != nil || parsed.String() != id {
		return Operation{}, ErrOperation
	}
	content, err := json.Marshal([]any{kind, scope.PersonID(), input})
	if err != nil {
		return Operation{}, err
	}
	return Operation{id, sha256.Sum256(content)}, nil
}

// Store persists the ledger. A change records operation and audit event in the
// same transaction. If the operation was already done, it changes nothing and
// returns the ID of the first result; with another hash it is ErrOperation.
type Store interface {
	CreateAccount(ctx context.Context, scope space.Scope, op Operation, a Account) (id string, err error)
	Accounts(ctx context.Context, scope space.Scope) ([]Account, error)
	// Post checks the accounts. It returns ErrAccount, or ErrReversed if
	// e.Reverses cannot be reversed.
	Post(ctx context.Context, scope space.Scope, op Operation, e Entry) (id string, err error)
	// Entry returns ErrNotFound for entries of other spaces, too.
	Entry(ctx context.Context, scope space.Scope, id string) (Entry, error)
	// Balances adds up the postings until the end of a day.
	Balances(ctx context.Context, scope space.Scope, until Date) (map[string][]money.Amount, error)
}

// Service implements the use cases.
type Service struct {
	store Store
	now   func() time.Time
}

// NewService returns a service on a store.
func NewService(store Store) *Service { return &Service{store, time.Now} }

// CreateAccount adds an account.
func (s *Service) CreateAccount(ctx context.Context, scope space.Scope, operation string, t Type, currency string) (Account, error) {
	if !scope.Can(space.Post) {
		return Account{}, space.ErrForbidden
	}
	switch t {
	case Asset, Liability, Income, Expense, Equity:
	default:
		return Account{}, ErrType
	}
	if currency != "" && !money.Supported(currency) {
		return Account{}, ErrType
	}
	op, err := newOperation(scope, operation, "account.create", []string{string(t), currency})
	if err != nil {
		return Account{}, err
	}
	a := Account{uuid.NewV7().String(), t, currency}
	a.ID, err = s.store.CreateAccount(ctx, scope, op, a)
	return a, err
}

// Accounts returns all accounts of the space.
func (s *Service) Accounts(ctx context.Context, scope space.Scope) ([]Account, error) {
	return s.store.Accounts(ctx, scope)
}

// Post records an entry.
func (s *Service) Post(ctx context.Context, scope space.Scope, operation string, d Draft) (Entry, error) {
	if !scope.Can(space.Post) {
		return Entry{}, space.ErrForbidden
	}
	if err := d.validate(); err != nil {
		return Entry{}, err
	}
	type line struct {
		Account, Currency string
		Minor             int64
		Scale             int
	}
	content := []any{d.Date}
	for _, p := range d.Postings {
		content = append(content, line{p.AccountID, p.Amount.Currency(), p.Amount.Minor(), p.Amount.Scale()})
	}
	op, err := newOperation(scope, operation, "entry.post", content)
	if err != nil {
		return Entry{}, err
	}
	return s.post(ctx, scope, op, Entry{Draft: d})
}

// Reverse cancels an entry with a new one that has the opposite amounts.
func (s *Service) Reverse(ctx context.Context, scope space.Scope, operation, entryID string, date Date) (Entry, error) {
	if !scope.Can(space.Post) {
		return Entry{}, space.ErrForbidden
	}
	if _, err := ParseDate(string(date)); err != nil {
		return Entry{}, err
	}
	op, err := newOperation(scope, operation, "entry.reverse", []string{entryID, string(date)})
	if err != nil {
		return Entry{}, err
	}
	original, err := s.store.Entry(ctx, scope, entryID)
	if err != nil {
		return Entry{}, err
	}
	opposite := Entry{Draft: Draft{Date: date}, Reverses: original.ID}
	for _, p := range original.Postings {
		opposite.Postings = append(opposite.Postings, Posting{p.AccountID, p.Amount.Neg()})
	}
	return s.post(ctx, scope, op, opposite)
}

func (s *Service) post(ctx context.Context, scope space.Scope, op Operation, e Entry) (Entry, error) {
	e.ID, e.CreatedBy, e.CreatedAt = uuid.NewV7().String(), scope.PersonID(), s.now()
	id, err := s.store.Post(ctx, scope, op, e)
	if err != nil {
		return Entry{}, err
	}
	return s.store.Entry(ctx, scope, id)
}

// Entry returns one entry.
func (s *Service) Entry(ctx context.Context, scope space.Scope, id string) (Entry, error) {
	return s.store.Entry(ctx, scope, id)
}

// Balances returns the balance of each account with postings, one amount per
// currency.
func (s *Service) Balances(ctx context.Context, scope space.Scope, until Date) (map[string][]money.Amount, error) {
	if _, err := ParseDate(string(until)); err != nil {
		return nil, err
	}
	return s.store.Balances(ctx, scope, until)
}
