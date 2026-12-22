package sqlite

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"uuid"

	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/money"
)

func find(t *testing.T, b book, want func(ledger.Account) bool) ledger.Account {
	t.Helper()
	all, err := b.Accounts(t.Context(), b.scope)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(all, want)
	if i < 0 {
		t.Fatal("no such account")
	}
	return all[i]
}

func TestAccountLifecycle(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	b := newBook(t, s, "anna")
	in := ledger.NewAccount{Kind: ledger.Card, Currency: "CHF", Details: ledger.Details{Name: " Visa ", Institution: "Bank", Reference: "1234"},
		Opening: amount(t, "-250.40", "CHF"), OpeningDate: "2026-01-31"}
	op := uuid.New().String()
	card, err := b.CreateAccount(t.Context(), b.scope, op, in)
	if err != nil || card.Name != "Visa" || card.Type != ledger.Liability || card.Version != 1 {
		t.Fatal(card, err)
	}
	if again, err := b.CreateAccount(t.Context(), b.scope, op, in); err != nil || again != card {
		t.Error("repeated command:", again, err)
	}
	in.Opening = amount(t, "-1", "CHF")
	if _, err := b.CreateAccount(t.Context(), b.scope, op, in); !errors.Is(err, ledger.ErrOperation) {
		t.Error(err)
	}
	in.Kind, in.Currency, in.Opening = ledger.Bank, "EUR", amount(t, "10", "EUR")
	bank, err := b.CreateAccount(t.Context(), b.scope, uuid.New().String(), in)
	if err != nil {
		t.Fatal(err)
	}
	equity := find(t, b, func(a ledger.Account) bool { return a.Kind == ledger.Opening })
	balances, err := b.Balances(t.Context(), b.scope, "2026-01-31")
	if err != nil || balances[card.ID][0] != amount(t, "-250.40", "CHF") || len(balances[equity.ID]) != 2 {
		t.Fatal(balances, err)
	}
	if early, err := b.Balances(t.Context(), b.scope, "2026-01-30"); err != nil || len(early) != 0 {
		t.Error(early, err)
	}
	var events int
	if err := s.db.QueryRow("SELECT count(*) FROM audit_event JOIN entry ON entry.id = subject_id WHERE action = 'entry.posted'").Scan(&events); err != nil || events != 2 {
		t.Errorf("%d audit events for opening balances, %v", events, err)
	}

	if _, err := b.SetClosed(t.Context(), b.scope, card.ID, 1, true, false); !errors.Is(err, ledger.ErrNotEmpty) {
		t.Error(err)
	}
	closed, err := b.SetClosed(t.Context(), b.scope, card.ID, 1, true, true)
	if err != nil || !closed.Closed || closed.Version != 2 {
		t.Fatal(closed, err)
	}
	food := find(t, b, func(a ledger.Account) bool { return a.Name == "Groceries" })
	buy := draft(t, "2026-02-01", [3]string{card.ID, "-1", "CHF"}, [3]string{food.ID, "1", "CHF"})
	if _, err := b.Post(t.Context(), b.scope, uuid.New().String(), buy); !errors.Is(err, ledger.ErrClosed) {
		t.Error("posted to a closed account:", err)
	}
	if _, err := b.SetClosed(t.Context(), b.scope, card.ID, 1, false, false); !errors.Is(err, ledger.ErrConflict) {
		t.Error("old version:", err)
	}
	if _, err := b.SetClosed(t.Context(), b.scope, card.ID, 2, false, false); err != nil {
		t.Error(err)
	}
	if _, err := b.Post(t.Context(), b.scope, uuid.New().String(), buy); err != nil {
		t.Error(err)
	}
	if _, err := b.UpdateAccount(t.Context(), b.scope, bank.ID, 1, ledger.Details{Name: "Savings"}); err != nil {
		t.Error(err)
	}
	if _, err := b.UpdateAccount(t.Context(), b.scope, bank.ID, 1, ledger.Details{Name: "Other"}); !errors.Is(err, ledger.ErrConflict) {
		t.Error("old version:", err)
	}
	if _, err := b.UpdateAccount(t.Context(), b.scope, equity.ID, 1, ledger.Details{Name: "X"}); err == nil {
		t.Error("the opening account was renamed")
	}
	if _, err := b.SetClosed(t.Context(), b.scope, equity.ID, 1, true, true); err == nil {
		t.Error("the opening account was closed")
	}
}

func TestRefusedAccounts(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	b := newBook(t, s, "anna")
	for name, c := range map[string]struct {
		change func(*ledger.NewAccount)
		want   error
	}{
		"category":       {func(a *ledger.NewAccount) { a.Kind = ledger.Category }, ledger.ErrDetails},
		"opening":        {func(a *ledger.NewAccount) { a.Kind = ledger.Opening }, ledger.ErrDetails},
		"no name":        {func(a *ledger.NewAccount) { a.Name = " " }, ledger.ErrDetails},
		"long name":      {func(a *ledger.NewAccount) { a.Name = strings.Repeat("ä", 65) }, ledger.ErrDetails},
		"control":        {func(a *ledger.NewAccount) { a.Institution = "a\nb" }, ledger.ErrDetails},
		"full number":    {func(a *ledger.NewAccount) { a.Reference = "CH9300762011623852957" }, ledger.ErrDetails},
		"no currency":    {func(a *ledger.NewAccount) { a.Currency = "" }, money.ErrCurrency},
		"other currency": {func(a *ledger.NewAccount) { a.Currency = "EUR" }, money.ErrCurrency},
		"no amount":      {func(a *ledger.NewAccount) { a.Opening = money.Amount{} }, money.ErrCurrency},
		"too large":      {func(a *ledger.NewAccount) { a.Opening = amount(t, "10000000000000.01", "CHF") }, ledger.ErrPostings},
		"no date":        {func(a *ledger.NewAccount) { a.OpeningDate = "" }, ledger.ErrDate},
	} {
		in := ledger.NewAccount{Kind: ledger.Bank, Currency: "CHF", Details: ledger.Details{Name: "Bank"}, Opening: amount(t, "0", "CHF"), OpeningDate: "2026-01-01"}
		c.change(&in)
		if _, err := b.CreateAccount(t.Context(), b.scope, uuid.New().String(), in); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestCategories(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	b, other := newBook(t, s, "anna"), newBook(t, s, "bea")
	create := func(kind ledger.Type, name, parent string) (ledger.Account, error) {
		return b.CreateCategory(t.Context(), b.scope, uuid.New().String(), kind, name, parent)
	}
	housing := find(t, b, func(a ledger.Account) bool { return a.Name == "Housing" })
	foreign := find(t, other, func(a ledger.Account) bool { return a.Name == "Housing" })
	rent, err := create(ledger.Expense, "Rent", housing.ID)
	if err != nil || rent.ParentID != housing.ID {
		t.Fatal(rent, err)
	}
	for name, c := range map[string]struct {
		kind   ledger.Type
		parent string
		want   error
	}{
		"third level":   {ledger.Expense, rent.ID, ledger.ErrParent},
		"other type":    {ledger.Income, housing.ID, ledger.ErrParent},
		"not a parent":  {ledger.Expense, b.account(t, ledger.Asset, "CHF"), ledger.ErrParent},
		"another space": {ledger.Expense, foreign.ID, ledger.ErrAccount},
		"asset":         {ledger.Asset, "", ledger.ErrDetails},
	} {
		if _, err := create(c.kind, "X", c.parent); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}

	state := func(id string) bool { return find(t, b, func(a ledger.Account) bool { return a.ID == id }).Closed }
	if _, err := b.SetClosed(t.Context(), b.scope, housing.ID, 1, true, false); err != nil || !state(rent.ID) {
		t.Fatal("subcategories must be closed with their parent", err)
	}
	if _, err := create(ledger.Expense, "X", housing.ID); !errors.Is(err, ledger.ErrClosed) {
		t.Error(err)
	}
	if _, err := b.SetClosed(t.Context(), b.scope, rent.ID, 2, false, false); err != nil || state(housing.ID) {
		t.Fatal("reopening must include the parent", err)
	}
	if _, err := b.UpdateAccount(t.Context(), b.scope, rent.ID, 3, ledger.Details{Name: "Rent", Institution: "Bank"}); !errors.Is(err, ledger.ErrDetails) {
		t.Error(err)
	}

	count := func() int {
		all, err := b.Accounts(t.Context(), b.scope)
		if err != nil {
			t.Fatal(err)
		}
		return len(all)
	}
	before := count()
	if err := b.AddStarterCategories(t.Context(), b.scope, "en"); err != nil || count() != before {
		t.Errorf("starter categories were duplicated: %d, then %d, %v", before, count(), err)
	}
	if en, de := ledger.StarterCategories("en"), ledger.StarterCategories("de"); len(en) != 20 || len(de) != len(en) {
		t.Errorf("%d English and %d German categories", len(en), len(de))
	}

	for _, statement := range []string{
		"INSERT INTO account (id, space_id, kind, type, name, parent_id, created_at) VALUES ('x', '" + b.scope.SpaceID() + "', 'category', 'expense', 'X', '" + foreign.ID + "', '')",
		"INSERT INTO account (id, space_id, kind, type, name, parent_id, created_at) VALUES ('x', '" + b.scope.SpaceID() + "', 'category', 'expense', 'X', '" + rent.ID + "', '')",
		"INSERT INTO account (id, space_id, kind, type, name, created_at) VALUES ('x', '" + b.scope.SpaceID() + "', 'bank', 'asset', 'X', '')",
		"INSERT INTO account (id, space_id, kind, type, currency, name, created_at) VALUES ('x', '" + b.scope.SpaceID() + "', 'card', 'asset', 'CHF', 'X', '')",
		"UPDATE account SET parent_id = NULL WHERE id = '" + rent.ID + "'",
		"UPDATE account SET reference = '12345' WHERE id = '" + rent.ID + "'",
	} {
		if _, err := s.db.Exec(statement); err == nil {
			t.Errorf("accepted: %s", statement)
		}
	}
}
