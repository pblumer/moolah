package sqlite

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"testing"
	"uuid"

	"github.com/pblumer/moolah/internal/budget"
	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/money"
	"github.com/pblumer/moolah/internal/recurring"
	"github.com/pblumer/moolah/internal/space"
)

// planner is a book with its budgets.
type planner struct {
	book
	*budget.Service
	s *Store
}

func newPlanner(t *testing.T) planner {
	t.Helper()
	s, _, _ := newStore(t)
	return plannerOn(t, s)
}

// newVolumePlanner is newPlanner on a store for tests of volume or quality.
func newVolumePlanner(t *testing.T) planner {
	t.Helper()
	return plannerOn(t, newVolumeStore(t))
}

func plannerOn(t *testing.T, s *Store) planner {
	t.Helper()
	b := newBook(t, s, "anna")
	return planner{b, budget.NewService(s, b.Service, space.NewService(s), recurring.NewService(s, b.Service)), s}
}

func (p planner) category(t *testing.T, kind ledger.Type, name, parent string) string {
	t.Helper()
	c, err := p.book.CreateCategory(t.Context(), p.scope, uuid.New().String(), kind, name, parent)
	if err != nil {
		t.Fatal(err)
	}
	return c.ID
}

func (p planner) start(t *testing.T, first, from string) budget.Revision {
	t.Helper()
	r, err := p.Start(t.Context(), p.scope, uuid.New().String(), first, from)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func (p planner) save(t *testing.T, r budget.Revision, lines ...budget.LineInput) budget.Revision {
	t.Helper()
	r, err := p.Save(t.Context(), p.scope, r.ID, r.Version, lines)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func (p planner) adopt(t *testing.T, r budget.Revision) budget.Revision {
	t.Helper()
	r, err := p.Adopt(t.Context(), p.scope, uuid.New().String(), r.ID, r.Version)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// states lists the revisions of all budgets, newest first.
func (p planner) states(t *testing.T) string {
	t.Helper()
	all, err := p.Budgets(t.Context(), p.scope)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, b := range all {
		for _, r := range b.Revisions {
			out = append(out, fmt.Sprintf("%s/%d %s", b.First, r.Number, r.State))
		}
	}
	return strings.Join(out, ", ")
}

// each has the same amount in every month.
func each(category, amount string) budget.LineInput {
	return budget.LineInput{CategoryID: category, Amounts: slices.Repeat([]string{amount}, budget.Months)}
}

func (p planner) count(t *testing.T, table string) (n int) {
	t.Helper()
	if err := p.s.db.QueryRow("SELECT count(*) FROM " + table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestBudgetRevisions(t *testing.T) {
	t.Parallel()
	p := newPlanner(t)
	food := p.category(t, ledger.Expense, "Food at home", "")
	draft := p.start(t, "2027-01", "")
	if draft.State != budget.Draft || draft.Number != 1 || draft.Version != 1 || draft.Currency != "CHF" || len(draft.Lines) != 0 ||
		draft.Totals.Left[11].Decimal() != "0.00" || draft.CreatedBy != "anna" || draft.AdoptedBy != "" {
		t.Fatalf("%+v", draft)
	}
	if _, err := p.Adopt(t.Context(), p.scope, uuid.New().String(), draft.ID, draft.Version); !errors.Is(err, budget.ErrEmpty) {
		t.Error("empty:", err)
	}
	if _, err := p.Start(t.Context(), p.scope, uuid.New().String(), "2027-01", ""); !errors.Is(err, budget.ErrDraft) {
		t.Error("second draft:", err)
	}

	saved := p.save(t, draft, each(food, "100"))
	if _, err := p.Save(t.Context(), p.scope, draft.ID, draft.Version, nil); !errors.Is(err, ledger.ErrConflict) {
		t.Error("old version saved:", err)
	}
	if _, err := p.Adopt(t.Context(), p.scope, uuid.New().String(), draft.ID, draft.Version); !errors.Is(err, ledger.ErrConflict) {
		t.Error("old version adopted:", err)
	}
	operation := uuid.New().String()
	for range 2 { // the answer was lost
		first, err := p.Adopt(t.Context(), p.scope, operation, saved.ID, saved.Version)
		if err != nil || first.State != budget.Adopted || first.AdoptedBy != "anna" || first.AdoptedAt.IsZero() {
			t.Fatalf("%+v %v", first, err)
		}
	}
	first, err := p.Revision(t.Context(), p.scope, saved.ID)
	if err != nil {
		t.Fatal(err)
	}

	// Nothing about an adopted revision changes, whatever happens to the next.
	for name, err := range map[string]error{
		"save":    func() error { _, err := p.Save(t.Context(), p.scope, first.ID, first.Version, nil); return err }(),
		"discard": p.Discard(t.Context(), p.scope, first.ID, first.Version),
		"adopt": func() error {
			_, err := p.Adopt(t.Context(), p.scope, uuid.New().String(), first.ID, first.Version)
			return err
		}(),
	} {
		if !errors.Is(err, budget.ErrState) {
			t.Errorf("%s an adopted budget: %v", name, err)
		}
	}
	next := p.start(t, "2027-01", first.ID)
	if next.Number != 2 || len(next.Lines) != 1 || next.Lines[0] != first.Lines[0] {
		t.Errorf("copy %+v", next)
	}
	next = p.save(t, next, each(food, "150"))
	if got, err := p.Revision(t.Context(), p.scope, first.ID); err != nil || fmt.Sprint(got) != fmt.Sprint(first) {
		t.Errorf("changed by a draft: %+v %v", got, err)
	}
	if err := p.Discard(t.Context(), p.scope, next.ID, next.Version); err != nil || p.states(t) != "2027-01/1 adopted" {
		t.Error(err, p.states(t))
	}
	second := p.adopt(t, p.save(t, p.start(t, "2027-01", ""), each(food, "200")))
	got, err := p.Revision(t.Context(), p.scope, first.ID)
	if err != nil || got.State != budget.Archived || fmt.Sprint(got.Lines, got.AdoptedAt) != fmt.Sprint(first.Lines, first.AdoptedAt) {
		t.Errorf("archived %+v %v", got, err)
	}

	// Another year, and one that never was
	later := p.start(t, "2028-01", second.ID)
	if states := p.states(t); states != "2028-01/1 draft, 2027-01/2 adopted, 2027-01/1 archived" {
		t.Error(states)
	}
	for _, month := range []string{"2026-02", "2027-12", "2028-12"} {
		if _, err := p.Start(t.Context(), p.scope, uuid.New().String(), month, ""); !errors.Is(err, budget.ErrOverlap) {
			t.Error(month, err)
		}
	}
	p.start(t, "2026-01", "")
	if err := p.Discard(t.Context(), p.scope, later.ID, later.Version); err != nil || p.count(t, "budget") != 2 {
		t.Error(err, p.states(t))
	}
	p.start(t, "2028-06", "") // free again
	for _, month := range []string{"", "2027", "2027-13", "2027-00", "2027-1", "27-01", "2027-01-01"} {
		if _, err := p.Start(t.Context(), p.scope, uuid.New().String(), month, ""); !errors.Is(err, budget.ErrMonth) {
			t.Error(month, err)
		}
	}
	if _, err := p.Revision(t.Context(), p.scope, later.ID); !errors.Is(err, budget.ErrNotFound) {
		t.Error(err)
	}
	if n := p.count(t, "audit_event WHERE action LIKE 'budget.%'"); n != 6+3+2+2 { // started, saved, adopted, discarded
		t.Errorf("%d events", n)
	}
}

func TestBudgetLines(t *testing.T) {
	t.Parallel()
	p := newPlanner(t)
	home := p.category(t, ledger.Expense, "House", "")
	rent, power := p.category(t, ledger.Expense, "Rent", home), p.category(t, ledger.Expense, "Power", home)
	bank := p.account(t, ledger.Asset, "CHF")
	r := p.start(t, "2027-07", "")
	short := each(rent, "1")
	short.Amounts = short.Amounts[1:]
	for name, c := range map[string]struct {
		lines []budget.LineInput
		want  error
	}{
		"main and sub":      {[]budget.LineInput{each(home, "1"), each(rent, "1")}, budget.TwiceError{CategoryID: rent}},
		"sub and main":      {[]budget.LineInput{each(power, "1"), each(home, "1")}, budget.TwiceError{CategoryID: power}},
		"twice":             {[]budget.LineInput{each(rent, "1"), each(rent, "1")}, budget.ErrLines},
		"account":           {[]budget.LineInput{each(bank, "1")}, budget.ErrLines},
		"unknown":           {[]budget.LineInput{each("x", "1")}, budget.ErrLines},
		"no category":       {[]budget.LineInput{each("", "1")}, budget.ErrLines},
		"other movement":    {[]budget.LineInput{{Movement: "lost", Amounts: short.Amounts}}, budget.ErrLines},
		"eleven months":     {[]budget.LineInput{short}, budget.ErrLines},
		"negative":          {[]budget.LineInput{each(rent, "-1")}, budget.ErrLines},
		"too large":         {[]budget.LineInput{each(rent, "10000000000000.01")}, budget.ErrLines},
		"not a number":      {[]budget.LineInput{each(rent, "ten")}, money.ErrFormat},
		"too many decimals": {[]budget.LineInput{each(rent, "0.001")}, money.ErrPrecision},
	} {
		if _, err := p.Save(t.Context(), p.scope, r.ID, r.Version, c.lines); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	both := each(rent, "1")
	both.Movement = budget.Sent
	if _, err := p.Save(t.Context(), p.scope, r.ID, r.Version, []budget.LineInput{both}); !errors.Is(err, budget.ErrLines) {
		t.Error("category and movement:", err)
	}

	// "Not categorized" collects what nobody planned.
	unsorted := ledger.Account{ID: uuid.NewV7().String(), Type: ledger.Expense, Kind: ledger.Category, Details: ledger.Details{Name: "Not categorized"}, Version: 1, Uncategorized: true}
	if _, err := p.store.CreateAccount(t.Context(), p.scope, ledger.Operation{ID: unsorted.ID}, unsorted, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Save(t.Context(), p.scope, r.ID, r.Version, []budget.LineInput{each(unsorted.ID, "1")}); !errors.Is(err, budget.ErrLines) {
		t.Error("not categorized:", err)
	}

	// Zero is a plan, too.
	r = p.save(t, r, each(rent, "10000000000000"), each(power, "0"))
	if len(r.Lines) != 2 {
		t.Error(r.Lines)
	}
	// A category closed before the budget was adopted must go, later it may stay.
	closing := func(closed bool) {
		t.Helper()
		accounts, err := p.Accounts(t.Context(), p.scope)
		if err != nil {
			t.Fatal(err)
		}
		i := slices.IndexFunc(accounts, func(a ledger.Account) bool { return a.ID == power })
		if _, err := p.SetClosed(t.Context(), p.scope, power, accounts[i].Version, closed, true); err != nil {
			t.Fatal(err)
		}
	}
	closing(true)
	r = p.save(t, r, each(rent, "5"), each(power, "7"))
	var closed budget.ClosedError
	if _, err := p.Adopt(t.Context(), p.scope, uuid.New().String(), r.ID, r.Version); !errors.As(err, &closed) || !slices.Equal(closed.CategoryIDs, []string{power}) {
		t.Error(err)
	}
	closing(false)
	r = p.adopt(t, r)
	closing(true)
	p.adopt(t, p.start(t, "2027-07", r.ID))
	if _, err := p.Adopt(t.Context(), p.scope, uuid.New().String(), p.start(t, "2028-07", r.ID).ID, 1); !errors.As(err, &closed) {
		t.Error("next year:", err)
	}
}

// TestBudgetTotals compares with sums of plain numbers.
func TestBudgetTotals(t *testing.T) {
	t.Parallel()
	p := newPlanner(t)
	random := rand.New(rand.NewPCG(1, 2))
	var lines []budget.LineInput
	var want [5][budget.Months + 1]int64 // income, expenses, sent, received, left
	add := func(category string, movement budget.Movement, row int, sign int64) {
		l := budget.LineInput{CategoryID: category, Movement: movement}
		for m := range budget.Months {
			cents := random.Int64N(1_000_000)
			l.Amounts = append(l.Amounts, fmt.Sprintf("%d.%02d", cents/100, cents%100))
			for _, at := range []int{m, budget.Months} {
				want[row][at] += cents
				want[4][at] += sign * cents
			}
		}
		lines = append(lines, l)
	}
	for i := range 20 {
		main := p.category(t, ledger.Expense, fmt.Sprint("Expense ", i), "")
		if i%2 == 0 {
			add(main, "", 1, -1)
			continue
		}
		add(p.category(t, ledger.Expense, "One", main), "", 1, -1)
		add(p.category(t, ledger.Expense, "Two", main), "", 1, -1)
	}
	add(p.category(t, ledger.Income, "Wages A", ""), "", 0, 1)
	add(p.category(t, ledger.Income, "Wages B", ""), "", 0, 1)
	add("", budget.Sent, 2, -1)
	add("", budget.Received, 3, 1)
	r := p.save(t, p.start(t, "2027-01", ""), lines...)
	for row, year := range []budget.Year{r.Totals.Income, r.Totals.Expenses, r.Totals.Sent, r.Totals.Received, r.Totals.Left} {
		sum, err := year.Total()
		if err != nil || sum.Minor() != want[row][budget.Months] {
			t.Errorf("row %d: %s, want %d, %v", row, sum, want[row][budget.Months], err)
		}
		for m, a := range year {
			if a.Minor() != want[row][m] {
				t.Errorf("row %d month %d: %s, want %d", row, m, a, want[row][m])
			}
		}
	}
	for _, l := range r.Lines {
		i := slices.IndexFunc(lines, func(in budget.LineInput) bool { return in.CategoryID == l.CategoryID && in.Movement == l.Movement })
		for m, a := range l.Amounts {
			if a.Decimal() != lines[i].Amounts[m] {
				t.Errorf("%s month %d: %s, want %s", l.CategoryID, m, a, lines[i].Amounts[m])
			}
		}
	}
}

func TestBudgetCurrency(t *testing.T) {
	t.Parallel()
	p := newPlanner(t)
	food := p.category(t, ledger.Expense, "Food at home", "")
	old := p.adopt(t, p.save(t, p.start(t, "2027-01", ""), each(food, "1.50")))
	spaces := space.NewService(p.s)
	about, err := spaces.Get(t.Context(), p.scope)
	if err != nil {
		t.Fatal(err)
	}
	about.Currency = "JPY"
	if _, err := spaces.Update(t.Context(), p.scope, about.Version, about.Details); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Start(t.Context(), p.scope, uuid.New().String(), "2028-01", old.ID); !errors.Is(err, budget.ErrCurrency) {
		t.Error("copied into another currency:", err)
	}
	if r := p.start(t, "2028-01", ""); r.Currency != "JPY" || r.Totals.Left[0].Decimal() != "0" {
		t.Errorf("%+v", r)
	}
	again := p.start(t, "2027-01", old.ID)
	if again.Currency != "CHF" || again.Lines[0].Amounts[0].Decimal() != "1.50" {
		t.Errorf("%+v", again)
	}
	if err := p.Discard(t.Context(), p.scope, again.ID, again.Version); err != nil {
		t.Fatal(err)
	}
	if r := p.start(t, "2027-01", ""); r.Currency != "CHF" {
		t.Error("the budget has another currency:", r.Currency)
	}
	if r := p.start(t, "2029-01", ""); r.Currency != "JPY" {
		t.Error(r.Currency)
	} else if _, err := p.Start(t.Context(), p.scope, uuid.New().String(), "2030-01", r.ID); err != nil {
		t.Error("empty copy:", err)
	}
}

// TestBudgetYears adopts budgets of two years and of two spaces.
func TestBudgetYears(t *testing.T) {
	t.Parallel()
	p := newPlanner(t)
	food := p.category(t, ledger.Expense, "Food at home", "")
	p.adopt(t, p.save(t, p.start(t, "2027-01", ""), each(food, "1")))
	p.adopt(t, p.save(t, p.start(t, "2028-01", ""), each(food, "2")))
	other := newBook(t, p.s, "bea")
	theirs := planner{other, budget.NewService(p.s, other.Service, space.NewService(p.s), recurring.NewService(p.s, other.Service)), p.s}
	r := theirs.adopt(t, theirs.save(t, theirs.start(t, "2027-01", ""), each(theirs.category(t, ledger.Expense, "Food at home", ""), "3")))
	if states := p.states(t) + " | " + theirs.states(t); states != "2028-01/1 adopted, 2027-01/1 adopted | 2027-01/1 adopted" {
		t.Error(states)
	}
	if _, err := p.Start(t.Context(), p.scope, uuid.New().String(), "2029-01", r.ID); !errors.Is(err, budget.ErrNotFound) {
		t.Error("copied from a stranger:", err)
	}
}

// TestBudgetTogether adopts and saves at the same time. One of them wins.
func TestBudgetTogether(t *testing.T) {
	t.Parallel()
	p := newPlanner(t)
	food := p.category(t, ledger.Expense, "Food at home", "")
	r := p.save(t, p.start(t, "2027-01", ""), each(food, "1"))
	var group sync.WaitGroup
	results := make([]error, 10)
	for i := range results {
		group.Go(func() {
			if i%2 == 0 {
				_, results[i] = p.Adopt(t.Context(), p.scope, uuid.New().String(), r.ID, r.Version)
			} else {
				_, results[i] = p.Save(t.Context(), p.scope, r.ID, r.Version, []budget.LineInput{each(food, fmt.Sprint(i))})
			}
		})
	}
	group.Wait()
	won := 0
	for _, err := range results {
		if err == nil {
			won++
		} else if !errors.Is(err, ledger.ErrConflict) && !errors.Is(err, budget.ErrState) {
			t.Error(err)
		}
	}
	if won != 1 {
		t.Errorf("%d won: %v", won, results)
	}
}

// TestBudgetTriggers goes around the checks of the application.
func TestBudgetTriggers(t *testing.T) {
	t.Parallel()
	p := newPlanner(t)
	home := p.category(t, ledger.Expense, "House", "")
	rent, food := p.category(t, ledger.Expense, "Rent", home), p.category(t, ledger.Expense, "Food at home", "")
	adopted := p.adopt(t, p.save(t, p.start(t, "2027-01", ""), each(rent, "1")))
	draft := p.save(t, p.start(t, "2027-01", adopted.ID), each(rent, "1"))
	empty := p.start(t, "2028-01", "")
	stranger := newBook(t, p.s, "bea")
	theirs := stranger.account(t, ledger.Expense, "")
	line := func(revision, category string) string {
		return fmt.Sprintf("INSERT INTO budget_line VALUES ('%s', '%s', '%s', '%s', 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1)", revision, category, p.scope.SpaceID(), category)
	}
	set := func(id, values string) string {
		return fmt.Sprintf("UPDATE budget_revision SET %s WHERE id = '%s'", values, id)
	}
	for _, c := range []struct{ name, want, statement string }{
		{"overlapping budget", "overlap", "INSERT INTO budget SELECT 'x', space_id, '2027-12', currency, scale FROM budget WHERE id = '" + empty.BudgetID + "'"},
		{"no month", "CHECK", "INSERT INTO budget SELECT 'x', space_id, '2035-13', currency, scale FROM budget WHERE id = '" + empty.BudgetID + "'"},
		{"other period", "cannot change", "UPDATE budget SET first_month = '2035-01' WHERE id = '" + empty.BudgetID + "'"},
		{"budget with revisions", "FOREIGN KEY", "DELETE FROM budget WHERE id = '" + empty.BudgetID + "'"},
		{"second draft", "UNIQUE", "INSERT INTO budget_revision SELECT 'x', space_id, budget_id, 9, state, 1, created_by, created_at, NULL, NULL FROM budget_revision WHERE id = '" + draft.ID + "'"},
		{"adopted from the start", "starts as a draft", "INSERT INTO budget_revision SELECT 'x', space_id, budget_id, 9, 'adopted', 1, created_by, created_at, created_by, created_at FROM budget_revision WHERE id = '" + draft.ID + "'"},
		{"second adopted", "UNIQUE", set(draft.ID, "state = 'adopted', adopted_by = 'anna', adopted_at = 'x'")},
		{"empty adopted", "empty", set(empty.ID, "state = 'adopted', adopted_by = 'anna', adopted_at = 'x'")},
		{"adopted by nobody", "CHECK", set(draft.ID, "state = 'adopted'")},
		{"draft archived", "adopted once", set(draft.ID, "state = 'archived', adopted_by = 'anna', adopted_at = 'x'")},
		{"draft again", "adopted once", set(adopted.ID, "state = 'draft', adopted_by = NULL, adopted_at = NULL")},
		{"adopted at another time", "adopted once", set(adopted.ID, "state = 'archived', adopted_at = 'x'")},
		{"other number", "origin", set(draft.ID, "number = 7")},
		{"delete adopted", "only drafts", "DELETE FROM budget_revision WHERE id = '" + adopted.ID + "'"},
		{"line of adopted", "only drafts", line(adopted.ID, food)},
		{"delete line of adopted", "only drafts", "DELETE FROM budget_line WHERE revision_id = '" + adopted.ID + "'"},
		{"change a line", "replaced", "UPDATE budget_line SET m1 = 2"},
		{"main category", "both have a line", line(draft.ID, home)},
		{"line for an account", "needs a category", line(draft.ID, p.account(t, ledger.Asset, "CHF"))},
		{"category of a stranger", "FOREIGN KEY", line(draft.ID, theirs)},
		{"negative", "CHECK", strings.Replace(line(draft.ID, food), ", 1)", ", -1)", 1)},
		{"movement with category", "CHECK", strings.Replace(line(draft.ID, food), "'"+food+"'", "'sent'", 1)},
	} {
		if _, err := p.s.db.Exec(c.statement); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	p.save(t, empty, each(home, "1"))
	if _, err := p.s.db.Exec(line(empty.ID, rent)); err == nil || !strings.Contains(err.Error(), "both have a line") {
		t.Error("subcategory:", err)
	}
}
