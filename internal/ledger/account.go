package ledger

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
	"uuid"

	"github.com/pblumer/moolah/internal/money"
	"github.com/pblumer/moolah/internal/space"
)

const maxNameLength = 64

// Kind is what a person sees in an account; the type follows from it.
type Kind string

const (
	Bank     Kind = "bank"
	Cash     Kind = "cash"
	Card     Kind = "card"
	Category Kind = "category" // of income or expenses
	Opening  Kind = "opening"  // counterpart of opening balances, one per space
	Clearing Kind = "clearing" // counterpart of movements between spaces, one per space
	// Exchanging collects both sides of exchanges between currencies.
	Exchanging Kind = "exchange"
)

// Details can change at any time.
type Details struct {
	Name        string `json:"name"`
	Institution string `json:"institution"`
	// Reference helps to recognize an account. It has at most the last four
	// characters of the number, so that full numbers are never stored.
	Reference string `json:"reference"`
}

// Account collects postings. Without a currency it accepts all of them.
type Account struct {
	ID       string
	Kind     Kind
	Type     Type
	Currency string
	Details
	ParentID string // of a subcategory
	Closed   bool
	Version  int64
	// Uncategorized marks the category for imported rows without one.
	Uncategorized bool
}

func (a Account) holdsMoney() bool { return a.Kind == Bank || a.Kind == Cash || a.Kind == Card }

var reference = regexp.MustCompile(`^[0-9A-Za-z]{0,4}$`)

func (d Details) normalize(category bool) (Details, error) {
	d = Details{strings.TrimSpace(d.Name), strings.TrimSpace(d.Institution), strings.TrimSpace(d.Reference)}
	if d.Name == "" || !printable(d.Name) || !printable(d.Institution) || !reference.MatchString(d.Reference) ||
		category && (d.Institution != "" || d.Reference != "") {
		return Details{}, ErrDetails
	}
	return d, nil
}

func printable(s string) bool {
	return utf8.ValidString(s) && utf8.RuneCountInString(s) <= maxNameLength &&
		!strings.ContainsFunc(s, func(r rune) bool { return !unicode.IsPrint(r) })
}

// NewAccount is the input for a bank, cash or card account.
type NewAccount struct {
	Kind     Kind
	Currency string
	Details
	// Opening is the balance at the end of OpeningDate; debts are negative.
	Opening     money.Amount
	OpeningDate Date
}

// CreateAccount adds an account and records its opening balance.
func (s *Service) CreateAccount(ctx context.Context, scope space.Scope, operation string, in NewAccount) (Account, error) {
	if !scope.CanAsPerson(space.Post) {
		return Account{}, space.ErrForbidden
	}
	a := Account{ID: uuid.NewV7().String(), Kind: in.Kind, Currency: in.Currency, Version: 1}
	switch in.Kind {
	case Bank, Cash:
		a.Type = Asset
	case Card:
		a.Type = Liability
	default:
		return Account{}, ErrDetails
	}
	var err error
	if a.Details, err = in.normalize(false); err != nil {
		return Account{}, err
	}
	if !money.Supported(in.Currency) || in.Opening.Currency() != in.Currency {
		return Account{}, money.ErrCurrency
	}
	if _, err := ParseDate(string(in.OpeningDate)); err != nil {
		return Account{}, err
	}
	if m := in.Opening.Minor(); m > MaxMinor || m < -MaxMinor {
		return Account{}, ErrPostings
	}
	op, err := NewOperation(scope, operation, "account.create",
		[]any{a.Kind, a.Currency, a.Details, in.Opening.Minor(), in.Opening.Scale(), in.OpeningDate})
	if err != nil {
		return Account{}, err
	}
	var opening *Entry
	if in.Opening.Sign() != 0 {
		accounts, err := s.store.Accounts(ctx, scope)
		if err != nil {
			return Account{}, err
		}
		i := slices.IndexFunc(accounts, func(a Account) bool { return a.Kind == Opening })
		if i < 0 {
			return Account{}, ErrAccount
		}
		e := s.stamp(scope, Entry{Kind: OpeningBalance, Draft: Draft{Date: in.OpeningDate, Postings: []Posting{
			{a.ID, in.Opening}, {accounts[i].ID, in.Opening.Neg()}}}})
		opening = &e
	}
	return s.created(ctx, scope, op, a, opening)
}

// CreateCategory adds a category of income or expenses. Only categories
// without a parent can have subcategories.
func (s *Service) CreateCategory(ctx context.Context, scope space.Scope, operation string, t Type, name, parentID string) (Account, error) {
	if !scope.CanAsPerson(space.Post) {
		return Account{}, space.ErrForbidden
	}
	if t != Income && t != Expense {
		return Account{}, ErrDetails
	}
	d, err := Details{Name: name}.normalize(true)
	if err != nil {
		return Account{}, err
	}
	op, err := NewOperation(scope, operation, "category.create", []string{string(t), d.Name, parentID})
	if err != nil {
		return Account{}, err
	}
	return s.created(ctx, scope, op, Account{
		ID: uuid.NewV7().String(), Kind: Category, Type: t, Details: d, ParentID: parentID, Version: 1}, nil)
}

func (s *Service) created(ctx context.Context, scope space.Scope, op Operation, a Account, opening *Entry) (Account, error) {
	id, err := s.store.CreateAccount(ctx, scope, op, a, opening)
	if err != nil {
		return Account{}, err
	}
	return s.store.Account(ctx, scope, id)
}

// Accounts returns all accounts and categories of the space, oldest first.
func (s *Service) Accounts(ctx context.Context, scope space.Scope) ([]Account, error) {
	return s.store.Accounts(ctx, scope)
}

// UpdateAccount changes the details if version is still current.
func (s *Service) UpdateAccount(ctx context.Context, scope space.Scope, id string, version int64, d Details) (Account, error) {
	if !scope.CanAsPerson(space.Post) {
		return Account{}, space.ErrForbidden
	}
	a, err := s.store.Account(ctx, scope, id)
	if err != nil {
		return Account{}, err
	}
	if d, err = d.normalize(a.Kind == Category); err != nil {
		return Account{}, err
	}
	if err := s.store.UpdateAccount(ctx, scope, id, version, d); err != nil {
		return Account{}, err
	}
	return s.store.Account(ctx, scope, id)
}

// SetClosed closes or reopens an account or category. An account that still
// has a balance needs confirmation. Subcategories are closed with their parent,
// and reopening one also reopens the parent.
func (s *Service) SetClosed(ctx context.Context, scope space.Scope, id string, version int64, closed, confirmed bool) (Account, error) {
	if !scope.CanAsPerson(space.Post) {
		return Account{}, space.ErrForbidden
	}
	a, err := s.store.Account(ctx, scope, id)
	if err != nil {
		return Account{}, err
	}
	// The balance of a category is its history, not something left to settle.
	mustBeEmpty := closed && !confirmed && a.Kind != Category
	if err := s.store.SetClosed(ctx, scope, id, version, closed, mustBeEmpty); err != nil {
		return Account{}, err
	}
	return s.store.Account(ctx, scope, id)
}

// AddStarterCategories adds those that are missing. New spaces already have them.
func (s *Service) AddStarterCategories(ctx context.Context, scope space.Scope, locale string) error {
	if !scope.CanAsPerson(space.Post) {
		return space.ErrForbidden
	}
	return s.store.AddCategories(ctx, scope, StarterCategories(locale))
}

var starter = map[string]map[Type][]string{
	"en": {
		Expense: {"Housing", "Groceries", "Household", "Transport", "Health", "Insurance", "Taxes", "Communication",
			"Leisure", "Holidays", "Clothing", "Education", "Gifts and donations", "Fees", "Other"},
		Income: {"Salary", "Side income", "Interest and dividends", "Gifts", "Other"},
	},
	"de": {
		Expense: {"Wohnen", "Lebensmittel", "Haushalt", "Mobilität", "Gesundheit", "Versicherungen", "Steuern", "Kommunikation",
			"Freizeit", "Ferien", "Kleidung", "Bildung", "Geschenke und Spenden", "Gebühren", "Sonstiges"},
		Income: {"Lohn", "Nebeneinkünfte", "Zinsen und Erträge", "Geschenke", "Sonstiges"},
	},
}

// StarterCategories returns new categories in a language, or in English.
func StarterCategories(locale string) (out []Account) {
	names, ok := starter[locale]
	if !ok {
		names = starter["en"]
	}
	for _, t := range []Type{Expense, Income} {
		for _, name := range names[t] {
			out = append(out, Account{ID: uuid.NewV7().String(), Kind: Category, Type: t, Details: Details{Name: name}, Version: 1})
		}
	}
	return out
}
