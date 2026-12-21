package sqlite

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"uuid"

	"github.com/pblumer/moolah/internal/budget"
	"github.com/pblumer/moolah/internal/forecast"
	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/recurring"
	"github.com/pblumer/moolah/internal/space"
)

// dump returns all rows of the tables that a scenario must not change.
func (p planner) dump(t *testing.T) string {
	t.Helper()
	var out strings.Builder
	for _, table := range []string{"account", "entry", "posting", "movement_link", "label", "label_name", "label_tag", "rate",
		"budget", "budget_revision", "budget_line", "budget_proposal", "recurring", "recurring_payment",
		"regular_transfer", "regular_transfer_payment", "balance_limit"} {
		rows, err := p.s.db.QueryContext(t.Context(), "SELECT * FROM "+table+" ORDER BY 1, 2")
		if err != nil {
			t.Fatal(err)
		}
		columns, err := rows.Columns()
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			values := make([]any, len(columns))
			to := make([]any, len(columns))
			for i := range values {
				to[i] = &values[i]
			}
			if err := rows.Scan(to...); err != nil {
				t.Fatal(err)
			}
			fmt.Fprintf(&out, "%s %q\n", table, values)
		}
		if err := rows.Close(); err != nil {
			t.Fatal(err)
		}
	}
	return out.String()
}

func minor(t *testing.T, y *budget.Year) (out [budget.Months]int64) {
	t.Helper()
	if y == nil {
		t.Fatal("no estimate")
	}
	for i, a := range y {
		out[i] = a.Minor()
	}
	return out
}

// as changes the role of anna in the space of p.
func (p planner) as(t *testing.T, role space.Role) space.Scope {
	t.Helper()
	if _, err := p.s.db.Exec("UPDATE membership SET role = ? WHERE person_id = 'anna' AND space_id = ?", role, p.scope.SpaceID()); err != nil {
		t.Fatal(err)
	}
	scope, err := space.NewService(p.s).Authorize(t.Context(), "anna", p.scope.SpaceID(), space.View)
	if err != nil {
		t.Fatal(err)
	}
	return scope
}

// TestScenario changes nothing but the scenario, and the forecast changes by
// what the changes add up to.
func TestScenario(t *testing.T) {
	t.Parallel()
	p := newPlanner(t)
	giro := p.account(t, ledger.Asset, "CHF")
	food, fun := p.category(t, ledger.Expense, "Food S", ""), p.category(t, ledger.Expense, "Fun S", "")
	rent, salary := p.category(t, ledger.Expense, "Rent S", ""), p.category(t, ledger.Income, "Salary S", "")
	p.record(t, ledger.Input{Kind: ledger.OpeningBalance, Date: "2096-12-31", AccountID: giro, Amount: "3000"})
	for _, m := range []string{"01", "02", "03", "04", "05", "06"} {
		in := spend(giro, "2097-"+m+"-10", salary, "5000")
		in.Kind = ledger.Earning
		p.record(t, in)
		p.record(t, spend(giro, "2097-"+m+"-11", food, "400"))
		p.record(t, spend(giro, "2097-"+m+"-12", fun, "100"))
	}
	p.repeat(t, "Landlord", rent, 1, "2097-07-05", "1500")
	year := func(a string) []string { return strings.Split(strings.Repeat(a+" ", budget.Months-1)+a, " ") }
	p.adopt(t, p.save(t, p.start(t, "2097-01", ""), budget.LineInput{CategoryID: food, Amounts: year("450")},
		budget.LineInput{CategoryID: fun, Amounts: year("100")}, budget.LineInput{CategoryID: rent, Amounts: year("1500")},
		budget.LineInput{CategoryID: salary, Amounts: year("5000")}))
	overview, err := recurring.NewService(p.s, p.book.Service).Overview(t.Context(), p.scope, "2097-06-15")
	if err != nil || len(overview.Confirmed) != 1 {
		t.Fatal(err, overview.Confirmed)
	}
	landlord := overview.Confirmed[0].ID

	s, in := p.forecasts(), forecast.Settings{Today: "2097-06-15"}
	before := p.dump(t)
	changes := []forecast.ScenarioChange{
		{Kind: forecast.Once, CategoryID: food, From: "2097-09", Amount: "600", Note: "New bike"},
		{Kind: forecast.Regular, CategoryID: fun, From: "2097-07", To: "2097-12", Amount: "50"},
		{Kind: forecast.Repeat, RecurringID: landlord, From: "2097-10", Amount: "1700"},
		{Kind: forecast.Instead, CategoryID: salary, From: "2097-08", Amount: "5500"},
		{Kind: forecast.Once, CategoryID: food, From: "2098-03", Amount: "999"}, // after the twelve months
	}
	id, err := s.Add(t.Context(), p.scope, uuid.New().String(), forecast.ScenarioInput{Name: " Move ", Changes: changes})
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.Compare(t.Context(), p.scope, id, in)
	if err != nil {
		t.Fatal(err)
	}
	if c.Scenario.Name != "Move" || c.Scenario.Changes[0].Amount != "600.00" {
		t.Errorf("stored as %+v", c.Scenario)
	}

	// Calculated separately: in centimes, more expense is less left.
	var want [budget.Months]int64
	for i := range want {
		if i >= 6 { // July to December
			want[i] -= 5000
		}
		if i == 8 {
			want[i] -= 60000
		}
		if i >= 9 {
			want[i] -= 20000
		}
		if i >= 7 {
			want[i] += 50000
		}
	}
	for name, estimate := range map[string]func(forecast.Row) *budget.Year{
		"planned": func(r forecast.Row) *budget.Year { return r.Planned },
		"usual":   func(r forecast.Row) *budget.Year { return r.Usual },
	} {
		without, with := minor(t, estimate(c.Without.Totals.Left)), minor(t, estimate(c.With.Totals.Left))
		var got [budget.Months]int64
		sum, total := int64(0), int64(0)
		for i := range got {
			got[i] = with[i] - without[i]
			total += want[i]
			sum += got[i]
		}
		if name == "planned" && got != want {
			t.Errorf("%s changed by %v, want %v", name, got, want)
		}
		if name == "usual" && got[8]-got[7] != -60000 { // the usual estimate has other amounts, but the same bike
			t.Errorf("%s changed by %v", name, got)
		}
		course := func(b forecast.Balances) int64 {
			if name == "planned" {
				return b.Total.Planned.End.Minor()
			}
			return b.Total.Usual.End.Minor()
		}
		if end := course(c.After) - course(c.Before); end != sum {
			t.Errorf("%s: the balance at the end changed by %d, the months by %d", name, end, sum)
		}
		if name == "planned" && sum != total {
			t.Errorf("%s: %d, want %d", name, sum, total)
		}
		addsUp(t, c.With, c.After)
		addsUp(t, c.Without, c.Before)
	}
	if got := c.Planned[food]; got[8].Decimal() != "600.00" || got[7].Sign() != 0 {
		t.Errorf("food changed by %v", yearText(&got))
	}
	plain, err := s.Year(t.Context(), p.scope, in)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(plain, c.Without) {
		t.Error("without the scenario, the forecast is another")
	}

	// Change, copy and delete.
	list, err := s.List(t.Context(), p.scope)
	if err != nil || len(list) != 1 || list[0].Version != 1 || list[0].ChangedBy != "anna" {
		t.Fatal(err, list)
	}
	if err := s.Change(t.Context(), p.scope, id, 1, forecast.ScenarioInput{Name: "Move later", Changes: changes[:1]}); err != nil {
		t.Fatal(err)
	}
	if err := s.Change(t.Context(), p.scope, id, 1, forecast.ScenarioInput{Name: "Move", Changes: changes}); !errors.Is(err, ledger.ErrConflict) {
		t.Error("an old version:", err)
	}
	copied, err := s.Add(t.Context(), p.scope, uuid.New().String(), forecast.ScenarioInput{Name: "Move later", Changes: changes[:1]})
	if err != nil {
		t.Fatal(err)
	}
	if list, _ = s.List(t.Context(), p.scope); len(list) != 2 || list[0].Name != "Move later" || len(list[1].Changes) != 1 {
		t.Errorf("%+v", list)
	}
	if err := s.Delete(t.Context(), p.scope, copied, 1); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(t.Context(), p.scope, copied, 1); !errors.Is(err, forecast.ErrScenarioNotFound) {
		t.Error("twice:", err)
	}
	if _, err := s.Compare(t.Context(), p.scope, copied, in); !errors.Is(err, forecast.ErrScenarioNotFound) {
		t.Error("deleted:", err)
	}
	if after := p.dump(t); after != before {
		t.Error("the ledger, budgets or recurring payments changed")
	}

	// Invalid changes.
	for name, one := range map[string]forecast.ScenarioChange{
		"no kind":           {CategoryID: food, From: "2097-07", Amount: "1"},
		"no category":       {Kind: forecast.Once, From: "2097-07", Amount: "1"},
		"an account":        {Kind: forecast.Once, CategoryID: giro, From: "2097-07", Amount: "1"},
		"no amount":         {Kind: forecast.Once, CategoryID: food, From: "2097-07"},
		"bad amount":        {Kind: forecast.Once, CategoryID: food, From: "2097-07", Amount: "1.234"},
		"bad month":         {Kind: forecast.Once, CategoryID: food, From: "2097-13", Amount: "1"},
		"once with end":     {Kind: forecast.Once, CategoryID: food, From: "2097-07", To: "2097-08", Amount: "1"},
		"regular backwards": {Kind: forecast.Regular, CategoryID: food, From: "2097-07", To: "2097-06", Amount: "1"},
		"regular no end":    {Kind: forecast.Regular, CategoryID: food, From: "2097-07", Amount: "1"},
		"negative instead":  {Kind: forecast.Instead, CategoryID: food, From: "2097-07", Amount: "-1"},
		"repeat nothing":    {Kind: forecast.Repeat, RecurringID: landlord, From: "2097-07"},
		"repeat category":   {Kind: forecast.Repeat, RecurringID: landlord, CategoryID: food, From: "2097-07", Amount: "1"},
		"long note":         {Kind: forecast.Once, CategoryID: food, From: "2097-07", Amount: "1", Note: strings.Repeat("n", 201)},
	} {
		if _, err := s.Add(t.Context(), p.scope, uuid.New().String(), forecast.ScenarioInput{Name: "Bad", Changes: []forecast.ScenarioChange{one}}); err == nil {
			t.Error(name)
		}
	}
	for name, one := range map[string]forecast.ScenarioInput{
		"no name":    {Name: " ", Changes: changes},
		"long name":  {Name: strings.Repeat("n", 65), Changes: changes},
		"no changes": {Name: "Empty"},
	} {
		if _, err := s.Add(t.Context(), p.scope, uuid.New().String(), one); !errors.Is(err, forecast.ErrScenarioInvalid) {
			t.Error(name, err)
		}
	}
	// A payment that ends takes away what is due after it.
	ends, err := s.Add(t.Context(), p.scope, uuid.New().String(), forecast.ScenarioInput{Name: "Buy",
		Changes: []forecast.ScenarioChange{{Kind: forecast.Repeat, RecurringID: landlord, From: "2097-07", To: "2097-10"}}})
	if err != nil {
		t.Fatal(err)
	}
	if c, err = s.Compare(t.Context(), p.scope, ends, in); err != nil {
		t.Fatal(err)
	}
	if got := c.Planned[rent]; yearText(&got)[9] != "0.00" || yearText(&got)[10] != "-1500.00" || yearText(&got)[11] != "-1500.00" {
		t.Errorf("rent ends: %v", yearText(&got))
	}

	// The draft is a new revision of the adopted budget, with the changes
	// that are left: the bike.
	draft, err := s.Draft(t.Context(), p.scope, uuid.New().String(), id, in)
	if err != nil {
		t.Fatal(err)
	}
	r, err := p.Revision(t.Context(), p.scope, draft)
	if err != nil {
		t.Fatal(err)
	}
	if r.State != budget.Draft || len(r.Lines) != 4 {
		t.Errorf("draft %s with %+v", r.State, r.Lines)
	}
	for _, l := range r.Lines {
		if l.CategoryID == food && (l.Amounts[8].Decimal() != "1050.00" || l.Amounts[7].Decimal() != "450.00") {
			t.Errorf("food %v", yearText(&l.Amounts))
		}
	}
	if _, err := s.Draft(t.Context(), p.scope, uuid.New().String(), id, in); !errors.Is(err, budget.ErrDraft) {
		t.Error("a second draft:", err)
	}
	if _, err := s.Draft(t.Context(), p.scope, uuid.New().String(), id, forecast.Settings{Today: "2097-06-15", First: "2096-07"}); !errors.Is(err, forecast.ErrNoBudget) {
		t.Error("no budget of these months:", err)
	}

	// Who may do what.
	viewer := p.as(t, space.Viewer)
	if _, err := s.Compare(t.Context(), viewer, id, in); err != nil {
		t.Error("a viewer compares:", err)
	}
	for name, err := range map[string]error{
		"add": func() error {
			_, err := s.Add(t.Context(), viewer, uuid.New().String(), forecast.ScenarioInput{Name: "V", Changes: changes})
			return err
		}(),
		"change": s.Change(t.Context(), viewer, id, 2, forecast.ScenarioInput{Name: "V", Changes: changes}),
		"delete": s.Delete(t.Context(), viewer, id, 2),
		"draft":  func() error { _, err := s.Draft(t.Context(), viewer, uuid.New().String(), id, in); return err }(),
	} {
		if !errors.Is(err, space.ErrForbidden) {
			t.Error("a viewer may", name, err)
		}
	}
	reviewer := p.as(t, space.Reviewer)
	if _, err := s.Add(t.Context(), reviewer, uuid.New().String(), forecast.ScenarioInput{Name: "R", Changes: changes}); err != nil {
		t.Error("a reviewer prepares:", err)
	}
	other := newPlanner(t)
	if _, err := other.forecasts().Compare(t.Context(), other.scope, id, in); !errors.Is(err, forecast.ErrScenarioNotFound) {
		t.Error("another space:", err)
	}
	if err := other.forecasts().Delete(t.Context(), other.scope, id, 2); !errors.Is(err, forecast.ErrScenarioNotFound) {
		t.Error("another space deletes:", err)
	}
}
