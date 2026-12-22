package sqlite

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"uuid"

	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/space"
)

func (b book) named(t *testing.T, kind ledger.Type, name string) string {
	t.Helper()
	return find(t, b, func(a ledger.Account) bool { return a.Type == kind && a.Name == name }).ID
}

func (b book) record(t *testing.T, in ledger.Input) ledger.History {
	t.Helper()
	h, err := b.Record(t.Context(), b.scope, uuid.New().String(), in)
	if err != nil {
		t.Fatal(in, err)
	}
	return h
}

func (b book) list(t *testing.T, account string, deleted bool) (out []ledger.ListItem) {
	t.Helper()
	var after *ledger.Cursor
	for {
		items, next, err := b.Transactions(t.Context(), b.scope, account, after, deleted)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, items...)
		if next == nil {
			return out
		}
		after = next
	}
}

func spend(account, date, category, amount string) ledger.Input {
	return ledger.Input{Kind: ledger.Spending, Date: ledger.Date(date), AccountID: account,
		Parts: []ledger.InputPart{{CategoryID: category, Amount: amount}}}
}

// TestHousehold compares the program with values that testdata/household.py
// calculated. Transfers and card payments must not appear as expenses.
func TestHousehold(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	b := newBook(t, s, "anna")
	content, err := os.ReadFile("testdata/household.json")
	if err != nil {
		t.Fatal(err)
	}
	var want struct {
		Steps []struct {
			Name, Kind, Date, Account, To, Amount, Refunds string
			Parts                                          []struct{ Category, Amount string }
		}
		Balances map[string]string
		Before   map[string]string `json:"balances_2025"`
		Months   map[string]struct {
			Income, Expenses, Net string
			Categories            map[string]string
		}
	}
	if err := json.Unmarshal(content, &want); err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	for name, kind := range map[string]ledger.Kind{"Bank": ledger.Bank, "Cash": ledger.Cash, "Card": ledger.Card} {
		a, err := b.CreateAccount(t.Context(), b.scope, uuid.New().String(), ledger.NewAccount{Kind: kind, Currency: "CHF",
			Details: ledger.Details{Name: name}, Opening: amount(t, "0", "CHF"), OpeningDate: "2025-11-30"})
		if err != nil {
			t.Fatal(err)
		}
		ids[name] = a.ID
	}
	side := map[string]ledger.Type{"income": ledger.Income, "expenses": ledger.Expense}
	done := map[string]ledger.History{}
	for _, step := range want.Steps {
		before, exists := done[step.Name]
		op := uuid.New().String()
		if step.Kind == "delete" {
			_, err = b.Delete(t.Context(), b.scope, op, before.ID, before.Transaction.Version)
			if err != nil {
				t.Fatal(step, err)
			}
			continue
		}
		in := ledger.Input{Kind: ledger.EntryKind(step.Kind), Date: ledger.Date(step.Date), AccountID: ids[step.Account],
			ToAccountID: ids[step.To], Amount: step.Amount, Refunds: done[step.Refunds].ID}
		kind := ledger.Expense
		if in.Kind == ledger.Earning {
			kind = ledger.Income
		}
		for _, p := range step.Parts {
			in.Parts = append(in.Parts, ledger.InputPart{CategoryID: b.named(t, kind, p.Category), Amount: p.Amount})
		}
		if exists {
			done[step.Name], err = b.Correct(t.Context(), b.scope, op, before.ID, before.Transaction.Version, in)
		} else {
			done[step.Name], err = b.Record(t.Context(), b.scope, op, in)
		}
		if err != nil {
			t.Fatal(step, err)
		}
	}

	for day, expected := range map[ledger.Date]map[string]string{"2025-12-31": want.Before, "2026-12-31": want.Balances} {
		got, err := b.Balances(t.Context(), b.scope, day)
		if err != nil {
			t.Fatal(err)
		}
		for name, text := range expected {
			if a := got[ids[name]]; len(a) != 1 || a[0].Decimal() != text {
				t.Errorf("%s on %s: %v, want %s", name, day, a, text)
			}
		}
	}
	for name, text := range want.Balances {
		if list := b.list(t, ids[name], false); list[0].Balance.Decimal() != text {
			t.Errorf("running balance of %s: %v, want %s", name, list[0].Balance, text)
		}
	}
	for month, expected := range want.Months {
		totals, err := b.Month(t.Context(), b.scope, month)
		if err != nil {
			t.Fatal(err)
		}
		if len(expected.Categories) == 0 {
			if len(totals.Categories) != 0 || totals.Income.Sign() != 0 || totals.Expenses.Sign() != 0 {
				t.Errorf("%s: %v", month, totals)
			}
			continue
		}
		if totals.Foreign || totals.Difference != nil || totals.Income.Decimal() != expected.Income ||
			totals.Expenses.Decimal() != expected.Expenses || totals.Net.Decimal() != expected.Net {
			t.Fatalf("%s: %+v, want %+v", month, totals, expected)
		}
		got := map[string]string{}
		for _, c := range totals.Categories {
			got[c.CategoryID] = c.Amount.Decimal()
		}
		categories := map[string]string{}
		for path, text := range expected.Categories {
			kind, name, _ := strings.Cut(path, "/")
			categories[b.named(t, side[kind], name)] = text
		}
		if !reflect.DeepEqual(got, categories) {
			t.Errorf("%s: %v, want %v", month, got, categories)
		}
	}
}

func TestCorrections(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	b := newBook(t, s, "anna")
	bank, card := b.account(t, ledger.Asset, "CHF"), b.account(t, ledger.Liability, "CHF")
	food, fees := b.named(t, ledger.Expense, "Groceries"), b.named(t, ledger.Expense, "Fees")
	first := b.record(t, spend(bank, "2026-01-31", food, "10"))
	if first.Corrected || first.Deleted || first.ID != first.Transaction.Version || len(first.Versions) != 1 {
		t.Fatal(first)
	}

	// The same content creates no version.
	same, err := b.Correct(t.Context(), b.scope, uuid.New().String(), first.ID, first.Transaction.Version, spend(bank, "2026-01-31", food, "10.00"))
	if err != nil || !reflect.DeepEqual(same, first) {
		t.Error(same, err)
	}

	change := spend(card, "2026-02-01", fees, "12.50")
	op := uuid.New().String()
	second, err := b.Correct(t.Context(), b.scope, op, first.ID, first.Transaction.Version, change)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := b.Correct(t.Context(), b.scope, op, first.ID, first.Transaction.Version, change); err != nil || !reflect.DeepEqual(again, second) {
		t.Error("repeated command:", again, err)
	}
	if second.ID != first.ID || !second.Corrected || second.AccountID != card || second.Amount != amount(t, "12.50", "CHF") || len(second.Versions) != 2 {
		t.Fatalf("%+v", second)
	}
	if v := second.Versions[0]; v.Amount != amount(t, "10", "CHF") || v.By != "anna" || v.EndedBy != "anna" || v.EndedAt.Before(v.At) {
		t.Errorf("%+v", v)
	}
	if _, err := b.Correct(t.Context(), b.scope, uuid.New().String(), first.ID, first.Transaction.Version, spend(bank, "2026-02-01", food, "1")); !errors.Is(err, ledger.ErrReversed) {
		t.Error("old version:", err)
	}
	if _, err := b.Delete(t.Context(), b.scope, uuid.New().String(), first.ID, first.Transaction.Version); !errors.Is(err, ledger.ErrReversed) {
		t.Error("old version:", err)
	}
	// The balance of every day is as if the first version had never existed.
	for day, want := range map[ledger.Date]string{"2026-01-31": "0.00", "2026-02-01": "0.00"} {
		if got, err := b.Balances(t.Context(), b.scope, day); err != nil || got[bank][0].Decimal() != want {
			t.Error(day, got[bank], err)
		}
	}
	if len(b.list(t, bank, false)) != 0 || len(b.list(t, bank, true)) != 0 || len(b.list(t, card, false)) != 1 {
		t.Error("a corrected transaction must only appear in its current account")
	}

	income := ledger.Input{Kind: ledger.Earning, Date: "2026-02-01", AccountID: bank,
		Parts: []ledger.InputPart{{CategoryID: b.named(t, ledger.Income, "Salary"), Amount: "1"}}}
	if _, err := b.Correct(t.Context(), b.scope, uuid.New().String(), first.ID, second.Transaction.Version, income); !errors.Is(err, ledger.ErrTransaction) {
		t.Error("the kind changed:", err)
	}
	// If the new version is refused, the old one must stay.
	if _, err := b.SetClosed(t.Context(), b.scope, bank, 1, true, false); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Correct(t.Context(), b.scope, uuid.New().String(), first.ID, second.Transaction.Version, spend(bank, "2026-02-01", food, "1")); !errors.Is(err, ledger.ErrClosed) {
		t.Error(err)
	}
	if got, err := b.Transaction(t.Context(), b.scope, first.ID); err != nil || !reflect.DeepEqual(got, second) {
		t.Errorf("half a correction: %+v %v", got, err)
	}

	gone, err := b.Delete(t.Context(), b.scope, uuid.New().String(), first.ID, second.Transaction.Version)
	if err != nil || !gone.Deleted || len(gone.Versions) != 2 || gone.Versions[1].EndedBy != "anna" {
		t.Fatalf("%+v %v", gone, err)
	}
	if list := b.list(t, card, true); len(list) != 1 || !list[0].Deleted || len(b.list(t, card, false)) != 0 {
		t.Error("deleted transactions need their own list", list)
	}
	var events string
	if err := s.db.QueryRow(`SELECT group_concat(action, ' ') FROM (SELECT action FROM audit_event
		JOIN entry ON entry.id = subject_id WHERE transaction_id = ? ORDER BY audit_event.id)`, first.ID).Scan(&events); err != nil ||
		events != "entry.posted entry.reversed entry.corrected entry.reversed" {
		t.Error(events, err)
	}
}

func TestSimultaneousCorrections(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	b := newBook(t, s, "anna")
	bank, food := b.account(t, ledger.Asset, "CHF"), b.named(t, ledger.Expense, "Groceries")
	first := b.record(t, spend(bank, "2026-01-01", food, "10"))
	errs := make([]error, 8)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Go(func() {
			_, errs[i] = b.Correct(t.Context(), b.scope, uuid.New().String(), first.ID, first.Transaction.Version,
				spend(bank, "2026-01-01", food, fmt.Sprint(i+1)))
		})
	}
	wg.Wait()
	won := 0
	for _, err := range errs {
		if err == nil {
			won++
		} else if !errors.Is(err, ledger.ErrReversed) {
			t.Error(err)
		}
	}
	if got := len(b.list(t, bank, false)); won != 1 || got != 1 {
		t.Errorf("%d corrections won, %d transactions", won, got)
	}
}

func TestRefunds(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	b := newBook(t, s, "anna")
	bank, cash, euro := b.account(t, ledger.Asset, "CHF"), b.account(t, ledger.Asset, "CHF"), b.account(t, ledger.Asset, "EUR")
	food, fees := b.named(t, ledger.Expense, "Groceries"), b.named(t, ledger.Expense, "Fees")
	expense := b.record(t, spend(bank, "2026-01-01", food, "10"))
	refund := func(account, category, amount, expense string) ledger.Input {
		in := spend(account, "2026-02-01", category, amount)
		in.Kind, in.Refunds = ledger.Refund, expense
		return in
	}
	part := b.record(t, refund(cash, food, "6", expense.ID))
	if got, err := b.Transaction(t.Context(), b.scope, expense.ID); err != nil || len(got.RefundedBy) != 1 || got.RefundedBy[0].ID != part.ID {
		t.Errorf("%+v %v", got, err)
	}
	for name, c := range map[string]struct {
		in   ledger.Input
		want error
	}{
		"too much":          {refund(bank, food, "4.01", expense.ID), ledger.ErrRefund},
		"other category":    {refund(bank, fees, "1", expense.ID), ledger.ErrRefund},
		"other currency":    {refund(euro, food, "1", expense.ID), ledger.ErrRefund},
		"refund of refund":  {refund(bank, food, "1", part.ID), nil},
		"unknown expense":   {refund(bank, food, "1", uuid.New().String()), ledger.ErrNotFound},
		"without reference": {refund(bank, food, "1", ""), ledger.ErrTransaction},
	} {
		_, err := b.Record(t.Context(), b.scope, uuid.New().String(), c.in)
		if err == nil || c.want != nil && !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	version := expense.Transaction.Version
	for _, in := range []ledger.Input{spend(bank, "2026-01-01", food, "5.99"), spend(bank, "2026-01-01", fees, "10")} {
		if _, err := b.Correct(t.Context(), b.scope, uuid.New().String(), expense.ID, version, in); !errors.Is(err, ledger.ErrRefund) {
			t.Error("the refund no longer fits:", err)
		}
	}
	if _, err := b.Delete(t.Context(), b.scope, uuid.New().String(), expense.ID, version); !errors.Is(err, ledger.ErrRefund) {
		t.Error("deleted an expense with a refund:", err)
	}
	if _, err := b.Correct(t.Context(), b.scope, uuid.New().String(), expense.ID, version, spend(cash, "2026-01-02", food, "6")); err != nil {
		t.Error(err)
	}
	gone, err := b.Delete(t.Context(), b.scope, uuid.New().String(), part.ID, part.Transaction.Version)
	if err != nil || !gone.Deleted {
		t.Fatal(err)
	}
	if got, err := b.Transaction(t.Context(), b.scope, expense.ID); err != nil || len(got.RefundedBy) != 0 {
		t.Errorf("%+v %v", got, err)
	}
}

func TestRefusedTransactions(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	b, other := newBook(t, s, "anna"), newBook(t, s, "bea")
	bank, cash, euro := b.account(t, ledger.Asset, "CHF"), b.account(t, ledger.Asset, "CHF"), b.account(t, ledger.Asset, "EUR")
	food, salary := b.named(t, ledger.Expense, "Groceries"), b.named(t, ledger.Income, "Salary")
	foreign, foreignFood := other.account(t, ledger.Asset, "CHF"), other.named(t, ledger.Expense, "Groceries")
	equity := b.account(t, ledger.Equity, "")
	transfer := ledger.Input{Kind: ledger.Transfer, Date: "2026-01-01", AccountID: bank, ToAccountID: cash, Amount: "1"}
	opening := ledger.Input{Kind: ledger.OpeningBalance, Date: "2026-01-01", AccountID: bank, Amount: "-5"}
	with := func(in ledger.Input, change func(*ledger.Input)) ledger.Input {
		in.Parts = slices.Clone(in.Parts)
		change(&in)
		return in
	}
	b.record(t, opening)
	good := spend(bank, "2026-01-01", food, "1")
	for name, c := range map[string]struct {
		in   ledger.Input
		want error
	}{
		"journal":             {with(good, func(i *ledger.Input) { i.Kind = ledger.Journal }), ledger.ErrTransaction},
		"no kind":             {with(good, func(i *ledger.Input) { i.Kind = "" }), ledger.ErrTransaction},
		"income as expense":   {spend(bank, "2026-01-01", salary, "1"), ledger.ErrTransaction},
		"expense as income":   {with(good, func(i *ledger.Input) { i.Kind = ledger.Earning }), ledger.ErrTransaction},
		"category as account": {spend(food, "2026-01-01", food, "1"), ledger.ErrAccount},
		"account as category": {spend(bank, "2026-01-01", cash, "1"), ledger.ErrAccount},
		"opening account":     {spend(equity, "2026-01-01", food, "1"), ledger.ErrAccount},
		"foreign account":     {spend(foreign, "2026-01-01", food, "1"), ledger.ErrAccount},
		"foreign category":    {spend(bank, "2026-01-01", foreignFood, "1"), ledger.ErrAccount},
		"zero":                {spend(bank, "2026-01-01", food, "0"), ledger.ErrPostings},
		"negative":            {spend(bank, "2026-01-01", food, "-1"), ledger.ErrPostings},
		"no parts":            {with(good, func(i *ledger.Input) { i.Parts = nil }), ledger.ErrTransaction},
		"category twice":      {with(good, func(i *ledger.Input) { i.Parts = append(i.Parts, i.Parts[0]) }), ledger.ErrTransaction},
		"amount and parts":    {with(good, func(i *ledger.Input) { i.Amount = "1" }), ledger.ErrTransaction},
		"expense with target": {with(good, func(i *ledger.Input) { i.ToAccountID = cash }), ledger.ErrTransaction},
		"to the same account": {with(transfer, func(i *ledger.Input) { i.ToAccountID = bank }), ledger.ErrTransaction},
		"two currencies":      {with(transfer, func(i *ledger.Input) { i.ToAccountID = euro }), ledger.ErrTransaction},
		"foreign target":      {with(transfer, func(i *ledger.Input) { i.ToAccountID = foreign }), ledger.ErrAccount},
		"negative transfer":   {with(transfer, func(i *ledger.Input) { i.Amount = "-1" }), ledger.ErrPostings},
		"no day":              {with(transfer, func(i *ledger.Input) { i.Date = "2026-02-30" }), ledger.ErrDate},
		"second opening":      {opening, ledger.ErrOpening},
	} {
		if _, err := b.Record(t.Context(), b.scope, uuid.New().String(), c.in); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}

	mine := b.record(t, good)
	if _, err := other.Transaction(t.Context(), other.scope, mine.ID); !errors.Is(err, ledger.ErrNotFound) {
		t.Error("read from another space:", err)
	}
	if _, err := other.Delete(t.Context(), other.scope, uuid.New().String(), mine.ID, mine.ID); !errors.Is(err, ledger.ErrNotFound) {
		t.Error("deleted from another space:", err)
	}
	if _, _, err := other.Transactions(t.Context(), other.scope, bank, nil, false); !errors.Is(err, ledger.ErrAccount) {
		t.Error("listed from another space:", err)
	}
	refund := with(spend(foreign, "2026-01-01", foreignFood, "1"), func(i *ledger.Input) { i.Kind, i.Refunds = ledger.Refund, mine.ID })
	if _, err := other.Record(t.Context(), other.scope, uuid.New().String(), refund); !errors.Is(err, ledger.ErrNotFound) {
		t.Error("refunded from another space:", err)
	}
	if totals, err := other.Month(t.Context(), other.scope, "2026-01"); err != nil || len(totals.Categories) != 0 {
		t.Error("totals of another space:", totals, err)
	}
	for _, month := range []string{"", "2026", "2026-13", "2026-01-01"} {
		if _, err := b.Month(t.Context(), b.scope, month); !errors.Is(err, ledger.ErrDate) {
			t.Errorf("month %q: %v", month, err)
		}
	}

	if _, err := s.db.Exec("UPDATE membership SET role = 'viewer' WHERE person_id = 'anna'"); err != nil {
		t.Fatal(err)
	}
	viewer, err := space.NewService(s).Authorize(t.Context(), "anna", b.scope.SpaceID(), space.View)
	if err != nil {
		t.Fatal(err)
	}
	_, record := b.Record(t.Context(), viewer, uuid.New().String(), good)
	_, correct := b.Correct(t.Context(), viewer, uuid.New().String(), mine.ID, mine.ID, good)
	_, remove := b.Delete(t.Context(), viewer, uuid.New().String(), mine.ID, mine.ID)
	for _, err := range []error{record, correct, remove} {
		if !errors.Is(err, space.ErrForbidden) {
			t.Errorf("a viewer changed a transaction: %v", err)
		}
	}
}

// TestRandomTransactions compares lists and totals with a simple model.
func TestRandomTransactions(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	b := newBook(t, s, "anna")
	r := rand.New(rand.NewPCG(7, 8))
	accounts := []string{b.account(t, ledger.Asset, "CHF"), b.account(t, ledger.Liability, "CHF")}
	expense := []string{b.named(t, ledger.Expense, "Groceries"), b.named(t, ledger.Expense, "Fees"), b.named(t, ledger.Expense, "Other")}
	income := []string{b.named(t, ledger.Income, "Salary"), b.named(t, ledger.Income, "Other")}
	type row struct {
		in      ledger.Input
		history ledger.History
	}
	var model []row
	random := func(kind ledger.EntryKind) ledger.Input {
		from := r.IntN(2)
		in := ledger.Input{Kind: kind, AccountID: accounts[from], Date: ledger.Date(fmt.Sprintf("2026-%02d-%02d", 1+r.IntN(3), 1+r.IntN(31)%28))}
		text := func() string { return fmt.Sprintf("%d.%02d", r.IntN(1000), 1+r.IntN(99)) }
		if kind == ledger.Transfer {
			in.ToAccountID, in.Amount = accounts[1-from], text()
			return in
		}
		categories := expense
		if kind == ledger.Earning {
			categories = income
		}
		for _, i := range r.Perm(len(categories))[:1+r.IntN(len(categories))] {
			in.Parts = append(in.Parts, ledger.InputPart{CategoryID: categories[i], Amount: text()})
		}
		return in
	}
	for range 350 { // enough for several pages of one account
		action := r.IntN(6)
		if len(model) == 0 || action > 1 {
			in := random([]ledger.EntryKind{ledger.Spending, ledger.Earning, ledger.Transfer}[r.IntN(3)])
			model = append(model, row{in, b.record(t, in)})
			continue
		}
		i := r.IntN(len(model))
		old := model[i]
		if action == 0 {
			if _, err := b.Delete(t.Context(), b.scope, uuid.New().String(), old.history.ID, old.history.Transaction.Version); err != nil {
				t.Fatal(err)
			}
			model = slices.Delete(model, i, i+1)
			continue
		}
		in := random(old.in.Kind)
		h, err := b.Correct(t.Context(), b.scope, uuid.New().String(), old.history.ID, old.history.Transaction.Version, in)
		if err != nil {
			t.Fatal(err)
		}
		model[i] = row{in, h}
	}

	cents := func(text string) int64 { return amount(t, text, "CHF").Minor() }
	slices.SortFunc(model, func(a, b row) int {
		return strings.Compare(string(a.in.Date)+a.history.ID, string(b.in.Date)+b.history.ID)
	})
	for _, account := range accounts {
		var want []string
		var balance int64
		for _, m := range model {
			var change int64
			for _, p := range m.in.Parts {
				change += cents(p.Amount)
			}
			if m.in.Kind == ledger.Spending {
				change = -change
			}
			if m.in.Kind == ledger.Transfer {
				change = cents(m.in.Amount)
				if m.in.AccountID == account {
					change = -change
				}
			} else if m.in.AccountID != account {
				continue
			}
			balance += change
			want = append(want, fmt.Sprint(m.history.ID, change, balance))
		}
		slices.Reverse(want)
		var got []string
		for _, item := range b.list(t, account, false) {
			got = append(got, fmt.Sprint(item.ID, item.Change.Minor(), item.Balance.Minor()))
		}
		if len(want) <= 100 {
			t.Fatal("too few transactions to test several pages")
		}
		if !slices.Equal(got, want) {
			t.Errorf("list of %d differs from the model of %d", len(got), len(want))
		}
	}
	for _, month := range []string{"2026-01", "2026-02", "2026-03"} {
		var want [2]int64
		for _, m := range model {
			if strings.HasPrefix(string(m.in.Date), month) {
				for _, p := range m.in.Parts {
					if m.in.Kind == ledger.Earning {
						want[0] += cents(p.Amount)
					} else {
						want[1] += cents(p.Amount)
					}
				}
			}
		}
		totals, err := b.Month(t.Context(), b.scope, month)
		if err != nil || totals.Income.Minor() != want[0] || totals.Expenses.Minor() != want[1] || totals.Net.Minor() != want[0]-want[1] {
			t.Errorf("%s: %+v, want %v, %v", month, totals, want, err)
		}
	}
}

// The opening balance from creating an account is a transaction like others.
func TestCorrectOpeningBalance(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	b := newBook(t, s, "anna")
	in := ledger.NewAccount{Kind: ledger.Bank, Currency: "CHF", Details: ledger.Details{Name: "Bank"}, Opening: amount(t, "5", "CHF"), OpeningDate: "2026-01-01"}
	bank, err := b.CreateAccount(t.Context(), b.scope, uuid.New().String(), in)
	if err != nil {
		t.Fatal(err)
	}
	items := b.list(t, bank.ID, false)
	if len(items) != 1 || items[0].Kind != ledger.OpeningBalance || items[0].Balance != in.Opening {
		t.Fatal(items)
	}
	h, err := b.Correct(t.Context(), b.scope, uuid.New().String(), items[0].ID, items[0].Version,
		ledger.Input{Kind: ledger.OpeningBalance, Date: "2025-12-31", AccountID: bank.ID, Amount: "-7.5"})
	if err != nil || h.Amount != amount(t, "-7.50", "CHF") || !h.Corrected {
		t.Fatal(h, err)
	}
}
