package sqlite

import (
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"uuid"

	"github.com/pblumer/moolah/internal/identity"
	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/money"
	"github.com/pblumer/moolah/internal/space"
)

// book is a space with its ledger.
type book struct {
	*ledger.Service
	store *Store
	scope space.Scope
}

func newBook(t *testing.T, s *Store, person string) book {
	t.Helper()
	first, err := space.New(space.Private, space.Details{Name: "Home", Currency: "CHF", FiscalYearStartMonth: 1})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CreatePerson(t.Context(), "", identity.Person{ID: person, LoginName: person}, first); err != nil {
		t.Fatal(err)
	}
	return openBook(t, s, person, first.ID)
}

func openBook(t *testing.T, s *Store, person, spaceID string) book {
	t.Helper()
	scope, err := space.NewService(s).Authorize(t.Context(), person, spaceID, space.Post)
	if err != nil {
		t.Fatal(err)
	}
	return book{ledger.NewService(s, space.NewService(s)), s, scope}
}

// account adds one directly to the store, with the kind that fits the type.
func (b book) account(t *testing.T, kind ledger.Type, currency string) string {
	t.Helper()
	if kind == ledger.Equity { // every space already has the only one
		return find(t, b, func(a ledger.Account) bool { return a.Kind == ledger.Opening }).ID
	}
	a := ledger.Account{ID: uuid.NewV7().String(), Type: kind, Currency: currency, Details: ledger.Details{Name: "test"}, Version: 1,
		Kind: map[ledger.Type]ledger.Kind{ledger.Asset: ledger.Bank, ledger.Liability: ledger.Card,
			ledger.Income: ledger.Category, ledger.Expense: ledger.Category}[kind]}
	if _, err := b.store.CreateAccount(t.Context(), b.scope, ledger.Operation{ID: a.ID}, a, nil); err != nil {
		t.Fatal(err)
	}
	return a.ID
}

func amount(t *testing.T, text, currency string) money.Amount {
	t.Helper()
	a, err := money.Parse(text, currency)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// draft reads "account amount currency" lines.
func draft(t *testing.T, date string, lines ...[3]string) ledger.Draft {
	t.Helper()
	d := ledger.Draft{Date: ledger.Date(date)}
	for _, l := range lines {
		d.Postings = append(d.Postings, ledger.Posting{AccountID: l[0], Amount: amount(t, l[1], l[2])})
	}
	return d
}

// TestExampleJournal is the table in docs/architecture/domain-model.md.
func TestExampleJournal(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	b := newBook(t, s, "anna")
	id := map[string]string{}
	for name, kind := range map[string]ledger.Type{"bank": ledger.Asset, "cash": ledger.Asset, "card": ledger.Liability,
		"opening": ledger.Equity, "groceries": ledger.Expense, "household": ledger.Expense} {
		currency := "CHF"
		if kind == ledger.Expense || kind == ledger.Equity {
			currency = ""
		}
		id[name] = b.account(t, kind, currency)
	}
	for i, e := range [][][2]string{
		{{"bank", "5000.00"}, {"opening", "-5000.00"}},
		{{"groceries", "100.00"}, {"card", "-100.00"}},
		{{"card", "100.00"}, {"bank", "-100.00"}},
		{{"cash", "50.00"}, {"bank", "-50.00"}},
		{{"groceries", "60.00"}, {"household", "25.00"}, {"bank", "-85.00"}},
		{{"bank", "10.00"}, {"groceries", "-10.00"}},
	} {
		var lines [][3]string
		for _, p := range e {
			lines = append(lines, [3]string{id[p[0]], p[1], "CHF"})
		}
		if _, err := b.Post(t.Context(), b.scope, uuid.New().String(), draft(t, fmt.Sprintf("2026-01-%02d", i+1), lines...)); err != nil {
			t.Fatal(i, err)
		}
	}
	for until, want := range map[ledger.Date]map[string]string{
		"2025-12-31": {},
		"2026-01-02": {"bank": "5000.00", "opening": "-5000.00", "groceries": "100.00", "card": "-100.00"},
		"2026-01-31": {"bank": "4775.00", "opening": "-5000.00", "groceries": "150.00", "card": "0.00", "cash": "50.00", "household": "25.00"},
	} {
		got, err := b.Balances(t.Context(), b.scope, until)
		if err != nil {
			t.Fatal(err)
		}
		expected := map[string][]money.Amount{}
		for name, text := range want {
			expected[id[name]] = []money.Amount{amount(t, text, "CHF")}
		}
		if !reflect.DeepEqual(got, expected) {
			t.Errorf("%s: %v, want %v", until, got, expected)
		}
	}
}

func TestRefusedEntries(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	b, other := newBook(t, s, "anna"), newBook(t, s, "bea")
	bank, food, euro := b.account(t, ledger.Asset, "CHF"), b.account(t, ledger.Expense, ""), b.account(t, ledger.Asset, "EUR")
	foreign := other.account(t, ledger.Asset, "CHF")
	day := "2026-02-28"
	huge := "10000000000000.01"
	for name, c := range map[string]struct {
		draft ledger.Draft
		want  error
	}{
		"unbalanced":        {draft(t, day, [3]string{bank, "-1.00", "CHF"}, [3]string{food, "0.99", "CHF"}), ledger.ErrUnbalanced},
		"across currencies": {draft(t, day, [3]string{bank, "-1.00", "CHF"}, [3]string{euro, "1.00", "EUR"}), ledger.ErrUnbalanced},
		"one posting":       {draft(t, day, [3]string{bank, "1.00", "CHF"}), ledger.ErrPostings},
		"zero":              {draft(t, day, [3]string{bank, "0", "CHF"}, [3]string{food, "0", "CHF"}), ledger.ErrPostings},
		"too large":         {draft(t, day, [3]string{bank, "-" + huge, "CHF"}, [3]string{food, huge, "CHF"}), ledger.ErrPostings},
		"no such day":       {draft(t, "2026-02-29", [3]string{bank, "-1", "CHF"}, [3]string{food, "1", "CHF"}), ledger.ErrDate},
		"date with time":    {draft(t, "2026-02-28T10", [3]string{bank, "-1", "CHF"}, [3]string{food, "1", "CHF"}), ledger.ErrDate},
		"wrong currency":    {draft(t, day, [3]string{bank, "-1", "EUR"}, [3]string{food, "1", "EUR"}), ledger.ErrAccount},
		"unknown account":   {draft(t, day, [3]string{bank, "-1", "CHF"}, [3]string{"?", "1", "CHF"}), ledger.ErrAccount},
		"other space":       {draft(t, day, [3]string{bank, "-1", "CHF"}, [3]string{foreign, "1", "CHF"}), ledger.ErrAccount},
	} {
		if _, err := b.Post(t.Context(), b.scope, uuid.New().String(), c.draft); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	good := draft(t, day, [3]string{bank, "-1", "CHF"}, [3]string{food, "1", "CHF"})
	for _, op := range []string{"", "1", strings.ToUpper(uuid.New().String())} {
		if _, err := b.Post(t.Context(), b.scope, op, good); !errors.Is(err, ledger.ErrOperation) {
			t.Errorf("operation %q: %v", op, err)
		}
	}
	assertCounts(t, s, 0)

	e, err := b.Post(t.Context(), b.scope, uuid.New().String(), good)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.Entry(t.Context(), other.scope, e.ID); !errors.Is(err, ledger.ErrNotFound) {
		t.Error("read from another space:", err)
	}
	if _, err := other.Reverse(t.Context(), other.scope, uuid.New().String(), e.ID); !errors.Is(err, ledger.ErrNotFound) {
		t.Error("reversed from another space:", err)
	}
	if got, err := other.Balances(t.Context(), other.scope, "2030-01-01"); err != nil || len(got) != 0 {
		t.Error("balances of another space:", got, err)
	}
	if got, err := other.Accounts(t.Context(), other.scope); err != nil || slices.ContainsFunc(got, func(a ledger.Account) bool { return a.ID == bank }) {
		t.Error("accounts of another space:", got, err)
	}

	viewer, err := space.NewService(s).Authorize(t.Context(), "anna", b.scope.SpaceID(), space.View)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("UPDATE membership SET role = 'viewer' WHERE person_id = 'anna'"); err != nil {
		t.Fatal(err)
	}
	if viewer, err = space.NewService(s).Authorize(t.Context(), "anna", viewer.SpaceID(), space.View); err != nil {
		t.Fatal(err)
	}
	_, post := b.Post(t.Context(), viewer, uuid.New().String(), good)
	_, reverse := b.Reverse(t.Context(), viewer, uuid.New().String(), e.ID)
	_, create := b.CreateAccount(t.Context(), viewer, uuid.New().String(), ledger.NewAccount{})
	_, category := b.CreateCategory(t.Context(), viewer, uuid.New().String(), ledger.Expense, "X", "")
	_, update := b.UpdateAccount(t.Context(), viewer, bank, 1, ledger.Details{Name: "X"})
	_, closing := b.SetClosed(t.Context(), viewer, bank, 1, true, true)
	starter := b.AddStarterCategories(t.Context(), viewer, "en")
	for _, err := range []error{post, reverse, create, category, update, closing, starter} {
		if !errors.Is(err, space.ErrForbidden) {
			t.Errorf("a viewer changed the ledger: %v", err)
		}
	}
}

func TestRepeatedOperations(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	b := newBook(t, s, "anna")
	bank, food := b.account(t, ledger.Asset, "CHF"), b.account(t, ledger.Expense, "")
	d := draft(t, "2026-01-01", [3]string{bank, "-1", "CHF"}, [3]string{food, "1", "CHF"})

	// Many tabs send the same commands at the same time.
	post, reverse := uuid.New().String(), uuid.New().String()
	ids := make([]string, 16)
	var wg sync.WaitGroup
	for i := range ids {
		wg.Go(func() {
			e, err := b.Post(t.Context(), b.scope, post, d)
			if err != nil {
				t.Error(err)
				return
			}
			r, err := b.Reverse(t.Context(), b.scope, reverse, e.ID)
			if err != nil {
				t.Error(err)
				return
			}
			ids[i] = e.ID + r.ID
		})
	}
	wg.Wait()
	if len(slices.Compact(ids)) != 1 {
		t.Errorf("different results: %v", ids)
	}
	assertCounts(t, s, 2)

	changed := draft(t, "2026-01-02", [3]string{bank, "-1", "CHF"}, [3]string{food, "1", "CHF"})
	if _, err := b.Post(t.Context(), b.scope, post, changed); !errors.Is(err, ledger.ErrOperation) {
		t.Error("other content with the same ID:", err)
	}
	if _, err := b.Post(t.Context(), b.scope, reverse, d); !errors.Is(err, ledger.ErrOperation) {
		t.Error("other command with the same ID:", err)
	}
	e, err := b.Post(t.Context(), b.scope, post, d)
	if err != nil || e.ReversedBy == "" {
		t.Fatal(e, err)
	}
	for _, id := range []string{e.ID, e.ReversedBy} {
		if _, err := b.Reverse(t.Context(), b.scope, uuid.New().String(), id); !errors.Is(err, ledger.ErrReversed) {
			t.Errorf("second reversal: %v", err)
		}
	}

	// Only one of several different reversals can win.
	e, err = b.Post(t.Context(), b.scope, uuid.New().String(), d)
	if err != nil {
		t.Fatal(err)
	}
	won := make(chan bool, 8)
	for range cap(won) {
		wg.Go(func() {
			_, err := b.Reverse(t.Context(), b.scope, uuid.New().String(), e.ID)
			if err != nil && !errors.Is(err, ledger.ErrReversed) {
				t.Error(err)
			}
			won <- err == nil
		})
	}
	wg.Wait()
	close(won)
	winners := 0
	for w := range won {
		if w {
			winners++
		}
	}
	if winners != 1 {
		t.Errorf("%d reversals", winners)
	}
	assertCounts(t, s, 4)
}

// TestRandomEntries compares the ledger with a simple model.
func TestRandomEntries(t *testing.T) {
	t.Parallel()
	s := newVolumeStore(t)
	b := newBook(t, s, "anna")
	r := rand.New(rand.NewPCG(5, 6))
	currencies := []string{"CHF", "EUR", "JPY"}
	fixed := map[string][]string{} // accounts by currency
	for _, c := range currencies {
		fixed[c] = []string{b.account(t, ledger.Asset, c), b.account(t, ledger.Liability, c)}
	}
	open := []string{b.account(t, ledger.Expense, ""), b.account(t, ledger.Income, ""), b.account(t, ledger.Equity, "")}
	model := map[string]map[string]int64{}
	apply := func(e ledger.Entry) {
		for _, p := range e.Postings {
			if model[p.AccountID] == nil {
				model[p.AccountID] = map[string]int64{}
			}
			model[p.AccountID][p.Amount.Currency()] += p.Amount.Minor()
		}
	}
	var entries []ledger.Entry
	for range rounds(400) {
		date := ledger.Date(fmt.Sprintf("2026-%02d-%02d", 1+r.IntN(12), 1+r.IntN(28)))
		if len(entries) > 0 && r.IntN(4) == 0 {
			i := r.IntN(len(entries))
			e, err := b.Reverse(t.Context(), b.scope, uuid.New().String(), entries[i].ID)
			if err != nil {
				t.Fatal(err)
			}
			entries = slices.Delete(entries, i, i+1)
			apply(e)
			continue
		}
		d := ledger.Draft{Date: date}
		for _, c := range currencies[:1+r.IntN(3)] {
			var rest int64
			for range 1 + r.IntN(4) {
				minor := r.Int64N(2*ledger.MaxMinor/10) - ledger.MaxMinor/10
				if minor == 0 || rest+minor == 0 {
					minor++
				}
				rest += minor
				accounts := slices.Concat(fixed[c], open)
				d.Postings = append(d.Postings, posting(t, accounts[r.IntN(len(accounts))], minor, c))
			}
			d.Postings = append(d.Postings, posting(t, open[r.IntN(len(open))], -rest, c))
		}
		r.Shuffle(len(d.Postings), func(i, j int) { d.Postings[i], d.Postings[j] = d.Postings[j], d.Postings[i] })
		e, err := b.Post(t.Context(), b.scope, uuid.New().String(), d)
		if err != nil {
			t.Fatal(d, err)
		}
		if !reflect.DeepEqual(e.Draft, d) {
			t.Fatalf("stored %v, want %v", e.Draft, d)
		}
		entries = append(entries, e)
		apply(e)
	}
	balances, err := b.Balances(t.Context(), b.scope, "2026-12-31")
	if err != nil {
		t.Fatal(err)
	}
	got, total := map[string]map[string]int64{}, map[string]int64{}
	for id, amounts := range balances {
		got[id] = map[string]int64{}
		for _, a := range amounts {
			got[id][a.Currency()] = a.Minor()
			total[a.Currency()] += a.Minor()
		}
	}
	if !reflect.DeepEqual(got, model) {
		t.Errorf("got %v\nwant %v", got, model)
	}
	for c, sum := range total {
		if sum != 0 {
			t.Errorf("all accounts together have %d %s", sum, c)
		}
	}
	assertCounts(t, s, rounds(400))
}

func posting(t *testing.T, account string, minor int64, currency string) ledger.Posting {
	t.Helper()
	a, err := money.New(minor, currency)
	if err != nil {
		t.Fatal(err)
	}
	return ledger.Posting{AccountID: account, Amount: a}
}

// assertCounts checks that entries, operations and audit events belong together.
func assertCounts(t *testing.T, s *Store, entries int) {
	t.Helper()
	for name, query := range map[string]string{
		"sealed entries": "SELECT count(*) FROM entry WHERE sealed = 1",
		"all entries":    "SELECT count(*) FROM entry",
		"operations":     "SELECT count(*) FROM operation JOIN entry ON entry.id = result_id",
		"audit events":   "SELECT count(*) FROM audit_event JOIN entry ON entry.id = subject_id AND entry.space_id = audit_event.space_id",
	} {
		var n int
		if err := s.db.QueryRow(query).Scan(&n); err != nil || n != entries {
			t.Errorf("%s: %d, want %d, %v", name, n, entries, err)
		}
	}
}

// TestTriggers goes around the application. The database must still refuse.
func TestTriggers(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	b, other := newBook(t, s, "anna"), newBook(t, s, "bea")
	bank, food, foreign := b.account(t, ledger.Asset, "CHF"), b.account(t, ledger.Expense, ""), other.account(t, ledger.Asset, "CHF")
	old, err := b.Post(t.Context(), b.scope, uuid.New().String(), draft(t, "2026-01-01", [3]string{bank, "-1", "CHF"}, [3]string{food, "1", "CHF"}))
	if err != nil {
		t.Fatal(err)
	}
	reversal, err := b.Reverse(t.Context(), b.scope, uuid.New().String(), old.ID)
	if err != nil {
		t.Fatal(err)
	}
	second, err := b.Post(t.Context(), b.scope, uuid.New().String(), draft(t, "2026-01-01", [3]string{bank, "-1", "CHF"}, [3]string{food, "1", "CHF"}))
	if err != nil {
		t.Fatal(err)
	}
	mine := b.scope.SpaceID()
	entry := func(date, reverses string) string {
		return fmt.Sprintf(`INSERT INTO entry (id, space_id, date, reverses_id, created_by, created_at, kind, transaction_id)
			VALUES ('new', '%s', '%s', nullif('%s', ''), 'anna', '', 'journal', coalesce(nullif('%s', ''), 'new'))`, mine, date, reverses, reverses)
	}
	version := func(kind, transaction, refunds string) string {
		return fmt.Sprintf(`INSERT INTO entry (id, space_id, date, created_by, created_at, kind, transaction_id, refunds_id)
			VALUES ('new', '%s', '2026-01-01', 'anna', '', '%s', '%s', %s)`, mine, kind, transaction, refunds)
	}
	foreignEntry, err := other.Post(t.Context(), other.scope, uuid.New().String(), draft(t, "2026-01-01",
		[3]string{foreign, "-1", "CHF"}, [3]string{other.account(t, ledger.Expense, ""), "1", "CHF"}))
	if err != nil {
		t.Fatal(err)
	}
	line := func(id string, position int, account string, minor int, currency string, scale int) string {
		return fmt.Sprintf("INSERT INTO posting SELECT '%s', %d, '%s', '%s', %d, '%s', %d, coalesce((SELECT date FROM entry WHERE id = '%[1]s'), '')", id, position, mine, account, minor, currency, scale)
	}
	const seal = "UPDATE entry SET sealed = 1 WHERE id = 'new'"
	exchanging := find(t, b, func(a ledger.Account) bool { return a.Kind == ledger.Exchanging }).ID
	for _, c := range []struct {
		name, want string
		steps      []string
	}{
		{"valid", "", []string{entry("2026-01-01", ""), line("new", 0, bank, -100, "CHF", 2), line("new", 1, food, 100, "CHF", 2), seal}},
		{"valid reversal", "", []string{entry("2026-01-01", second.ID), line("new", 0, bank, 100, "CHF", 2), line("new", 1, food, -100, "CHF", 2), seal}},
		{"unbalanced", "does not balance", []string{entry("2026-01-01", ""), line("new", 0, bank, -100, "CHF", 2), line("new", 1, food, 99, "CHF", 2), seal}},
		{"mixed scales", "does not balance", []string{entry("2026-01-01", ""), line("new", 0, bank, -100, "CHF", 2), line("new", 1, food, 100, "CHF", 3), seal}},
		{"one posting", "two postings", []string{entry("2026-01-01", ""), line("new", 0, bank, -100, "CHF", 2), seal}},
		{"no such day", "CHECK", []string{entry("2026-02-30", "")}},
		{"currency of the account", "another currency", []string{entry("2026-01-01", ""), line("new", 0, bank, -100, "EUR", 2)}},
		{"account of another space", "FOREIGN KEY", []string{entry("2026-01-01", ""), line("new", 0, foreign, -100, "CHF", 2)}},
		{"too large", "CHECK", []string{entry("2026-01-01", ""), line("new", 0, bank, ledger.MaxMinor+1, "CHF", 2)}},
		{"wrong reversal", "exact opposite", []string{entry("2026-01-01", second.ID), line("new", 0, bank, 50, "CHF", 2), line("new", 1, food, -50, "CHF", 2), seal}},
		{"reversal of a reversal", "exact opposite", []string{strings.Replace(entry("2026-01-01", reversal.ID), "coalesce(nullif('"+reversal.ID+"', ''), 'new')", "'"+old.ID+"'", 1), line("new", 0, bank, -100, "CHF", 2), line("new", 1, food, 100, "CHF", 2), seal}},
		{"second reversal", "UNIQUE", []string{entry("2026-01-01", old.ID)}},
		{"reversal on another day", "same transaction and day", []string{entry("2026-01-02", second.ID)}},
		{"second current version", "one current version", []string{version("journal", second.ID, "NULL"), line("new", 0, bank, -100, "CHF", 2), line("new", 1, food, 100, "CHF", 2), seal}},
		{"unknown transaction", "no such transaction", []string{version("journal", "?", "NULL")}},
		{"transaction of another space", "no such transaction", []string{version("journal", foreignEntry.ID, "NULL")}},
		{"refund of a non-expense", "only expenses", []string{version("refund", "new", "'"+second.ID+"'")}},
		{"refund without expense", "needs an expense", []string{version("refund", "new", "NULL")}},
		{"unknown kind", "unknown kind", []string{version("gift", "new", "NULL")}},
		{"movement without clearing account", "clearing account", []string{version("sent", "new", "NULL"), line("new", 0, bank, -100, "CHF", 2), line("new", 1, food, 100, "CHF", 2), seal}},
		{"exchange without its account", "account for exchanges", []string{version("exchange", "new", "NULL"), line("new", 0, bank, -100, "CHF", 2), line("new", 1, food, 100, "CHF", 2), seal}},
		{"expense through the account for exchanges", "account for exchanges", []string{version("expense", "new", "NULL"), line("new", 0, bank, -100, "CHF", 2), line("new", 1, exchanging, 100, "CHF", 2), seal}},
		{"balanced only across currencies", "does not balance", []string{version("exchange", "new", "NULL"), line("new", 0, bank, -100, "CHF", 2), line("new", 1, exchanging, 100, "EUR", 2), seal}},
		{"sealed from the start", "sealed after", []string{"INSERT INTO entry (id, space_id, date, created_by, created_at, kind, transaction_id, sealed) VALUES ('new', '" + mine + "', '2026-01-01', 'anna', '', 'journal', 'new', 1)"}},
		{"change entry", "cannot be changed", []string{"UPDATE entry SET date = '2026-01-02' WHERE id = '" + old.ID + "'"}},
		{"open entry", "cannot be changed", []string{"UPDATE entry SET sealed = 0 WHERE id = '" + old.ID + "'"}},
		{"delete entry", "cannot be deleted", []string{"DELETE FROM entry WHERE id = '" + old.ID + "'"}},
		{"add posting", "cannot be changed", []string{line(old.ID, 9, bank, 1, "CHF", 2)}},
		{"change posting", "cannot be changed", []string{"UPDATE posting SET minor = 5 WHERE entry_id = '" + old.ID + "'"}},
		{"delete posting", "cannot be deleted", []string{"DELETE FROM posting WHERE entry_id = '" + old.ID + "'"}},
		{"change account", "cannot change", []string{"UPDATE account SET currency = 'EUR' WHERE id = '" + bank + "'"}},
	} {
		tx, err := s.db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		for i, step := range c.steps {
			if _, err = tx.Exec(step); err != nil && i < len(c.steps)-1 {
				t.Errorf("%s failed too early: %v", c.name, err)
				break
			}
		}
		if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
		_ = tx.Rollback()
	}
}

// A migration that rebuilds a table silently drops its triggers.
func TestTriggersExist(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	rows, err := s.db.Query("SELECT name FROM sqlite_schema WHERE type = 'trigger'")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	got := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		got[name] = true
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	want := []string{"account_fixed", "account_insert", "account_uncategorized_fixed", "account_uncategorized_insert", "administrator_no_delete", "administrator_not_blocked", "agent_blocked",
		"agent_fixed", "agent_grant_account_space", "agent_grant_fixed", "agent_grant_owner", "agent_no_delete", "agent_revoked", "audit_event_no_delete", "audit_event_no_update", "balance_limit_insert", "balance_limit_update",
		"budget_insert", "budget_line_delete", "budget_line_insert", "budget_line_update", "budget_proposal_delete", "budget_proposal_insert", "budget_proposal_update", "budget_revision_delete", "budget_revision_insert", "budget_revision_update", "budget_update", "entry_insert", "entry_no_delete", "entry_seal",
		"entry_starts_open", "label_insert", "label_name_no_delete", "label_name_no_update", "label_no_delete", "label_no_update",
		"label_tag_insert", "label_tag_no_delete", "label_tag_no_update", "membership_fixed", "membership_private", "movement_link_insert", "movement_link_no_delete", "movement_link_update",
		"original_insert", "original_update", "person_state_block", "person_state_block_new",
		"posting_insert", "posting_no_delete",
		"posting_no_update", "proposal_fixed", "proposal_no_delete", "rate_no_delete", "rate_update", "recurring_insert", "recurring_payment_insert", "recurring_payment_update", "recurring_update", "regular_transfer_insert", "regular_transfer_payment_insert", "regular_transfer_payment_update", "regular_transfer_update", "rule_insert", "rule_update", "session_blocked", "space_kind_fixed",
		"statement_import_delete", "statement_import_insert", "statement_import_original", "statement_import_update", "statement_row_category", "statement_row_delete", "statement_row_insert", "statement_row_new_transfer", "statement_row_transfer", "statement_row_update"}
	if names := slices.Sorted(maps.Keys(got)); !slices.Equal(names, want) {
		t.Errorf("got %v", names)
	}
}

// TestKillDuringPosting also repeats the commands whose answer was lost.
func TestKillDuringPosting(t *testing.T) {
	t.Parallel()
	s, path, key := newStore(t)
	b := newBook(t, s, "anna")
	b.account(t, ledger.Asset, "CHF")
	b.account(t, ledger.Expense, "")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	confirmed := 0
	for round := 1; round <= 6; round++ {
		// Each child starts with operation 0 and so repeats earlier ones.
		confirmed = max(confirmed, crash(t, "ledger:"+b.scope.SpaceID(), path, key, crashDelay(round)))
		s, err := Open(t.Context(), path, key)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Check(t.Context()); err != nil {
			t.Fatal(err)
		}
		var n int
		if err := s.db.QueryRow("SELECT count(*) FROM entry").Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n < confirmed || n > confirmed+1 {
			t.Errorf("round %d: %d entries, %d confirmed", round, n, confirmed)
		}
		assertCounts(t, s, n)
		confirmed = n
		balances, err := ledger.NewService(s, space.NewService(s)).Balances(t.Context(), b.scope, "2026-12-31")
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range balances {
			if m := a[0].Minor(); m != int64(n) && m != -int64(n) {
				t.Errorf("round %d: balance %d after %d entries", round, m, n)
			}
		}
		_ = s.Close()
	}
	t.Logf("%d entries survived 6 kills", confirmed)
}
