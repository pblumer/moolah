package sqlite

import (
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"slices"
	"testing"
	"uuid"

	"github.com/pblumer/moolah/internal/budget"
	"github.com/pblumer/moolah/internal/forecast"
	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/recurring"
	"github.com/pblumer/moolah/internal/space"
)

func (p planner) forecast(t *testing.T, in forecast.Settings) forecast.Forecast {
	t.Helper()
	out, err := p.forecasts().Year(t.Context(), p.scope, in)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func (p planner) forecasts() *forecast.Service {
	return forecast.NewService(p.book.Service, p.Service, space.NewService(p.s), p.s, recurring.NewTransfers(p.s, p.book.Service), p.s, p.s)
}

func (p planner) repeat(t *testing.T, party, category string, interval int, due, amount string) {
	t.Helper()
	if err := recurring.NewService(p.s, p.book.Service).Add(t.Context(), p.scope, uuid.New().String(), recurring.Input{State: recurring.Confirmed,
		Counterparty: party, CategoryID: category, Interval: interval, Due: ledger.Date(due), Amount: amount, Currency: "CHF"}, nil); err != nil {
		t.Fatal(err)
	}
}

func yearText(y *budget.Year) (out []string) {
	if y != nil {
		for _, a := range y {
			out = append(out, a.Decimal())
		}
	}
	return out
}

func rowText(r forecast.Row) map[string][]string {
	out := map[string][]string{"happened": yearText(&r.Happened)}
	for name, y := range map[string]*budget.Year{"budget": r.Budget, "planned": r.Planned, "usual": r.Usual} {
		if y != nil {
			out[name] = yearText(y)
		}
	}
	return out
}

// TestForecast compares the program with values that testdata/forecast.py
// calculated.
func TestForecast(t *testing.T) {
	t.Parallel()
	content, err := os.ReadFile("testdata/forecast.json")
	if err != nil {
		t.Fatal(err)
	}
	var want struct {
		Categories, History [][3]string
		Repeats             [][]any
		Scenarios           []struct {
			Name, Today, First     string
			Complete, Open, Months []string
			History                [][4]string
			Plan                   map[string][]string
			Rows                   map[string]map[string][]string
			Left                   map[string]string
		}
	}
	if err := json.Unmarshal(content, &want); err != nil {
		t.Fatal(err)
	}
	for _, c := range want.Scenarios {
		t.Run(c.Name, func(t *testing.T) {
			t.Parallel()
			p := newPlanner(t)
			giro := p.account(t, ledger.Asset, "CHF")
			ids, names := map[string]string{}, map[string]string{}
			for _, one := range want.Categories {
				ids[one[0]] = p.category(t, ledger.Type(one[2]), one[0]+" F", ids[one[1]])
				names[ids[one[0]]] = one[0]
			}
			for _, one := range c.History {
				in := spend(giro, one[0], ids[one[1]], one[2])
				if one[1] == "Wages" {
					in.Kind = ledger.Earning
				}
				if one[3] != "" {
					in.Labels = &ledger.LabelInput{Counterparty: one[3]}
				}
				p.record(t, in)
			}
			for _, r := range want.Repeats {
				p.repeat(t, r[0].(string), ids[r[1].(string)], int(r[2].(float64)), r[3].(string), r[4].(string))
			}
			if c.Plan != nil {
				var lines []budget.LineInput
				for name, amounts := range c.Plan {
					lines = append(lines, budget.LineInput{CategoryID: ids[name], Amounts: amounts})
				}
				p.adopt(t, p.save(t, p.start(t, "2027-01", ""), lines...))
			}
			in := forecast.Settings{Today: ledger.Date(c.Today), First: c.First, Complete: c.Complete}
			got := p.forecast(t, in)
			var months, open []string
			for _, m := range got.Months {
				if months = append(months, m.Month); m.Open {
					open = append(open, m.Month)
				}
			}
			if !slices.Equal(months, c.Months) || !slices.Equal(open, c.Open) {
				t.Errorf("months %v, open %v, want %v", months, open, c.Open)
			}
			rows := map[string]map[string][]string{}
			for _, r := range got.Rows {
				rows[names[r.CategoryID]] = rowText(r)
			}
			for name, r := range c.Rows {
				for kind, amounts := range r {
					if !slices.Equal(rows[name][kind], amounts) {
						t.Errorf("%s, %s:\n%v, want\n%v", name, kind, rows[name][kind], amounts)
					}
				}
				if len(r) != len(rows[name]) {
					t.Errorf("%s has %d kinds, want %d", name, len(rows[name]), len(r))
				}
			}
			if len(rows) != len(c.Rows) {
				t.Errorf("%d rows, want %d", len(rows), len(c.Rows))
			}
			for kind, amounts := range map[string]*budget.Year{"happened": &got.Totals.Left.Happened, "budget": got.Totals.Left.Budget, "planned": got.Totals.Left.Planned, "usual": got.Totals.Left.Usual} {
				if amounts == nil {
					if c.Left[kind] != "" {
						t.Error(kind, "is missing")
					}
				} else if sum, err := amounts.Total(); err != nil || sum.Decimal() != c.Left[kind] {
					t.Errorf("left %s: %s, want %s, %v", kind, sum, c.Left[kind], err)
				}
			}
			if again := p.forecast(t, in); !reflect.DeepEqual(again, got) {
				t.Error("another result for the same input")
			}
		})
	}
}

// TestForecastInputs changes one thing after the other.
func TestForecastInputs(t *testing.T) {
	t.Parallel()
	p := newPlanner(t)
	giro, euro := p.account(t, ledger.Asset, "CHF"), p.account(t, ledger.Asset, "EUR")
	food, gone := p.category(t, ledger.Expense, "Food F", ""), p.category(t, ledger.Expense, "Gone F", "")
	in := forecast.Settings{Today: "2097-06-15"}
	got := p.forecast(t, in)
	if got.Settings.First != "2097-01" || got.Currency != "CHF" || len(got.Months) != 12 || len(got.Rows) != 0 || got.Totals.Left.Planned != nil || got.Totals.Left.Usual != nil {
		t.Errorf("nothing recorded: %+v", got)
	}
	for _, m := range []string{"2097-03", "2097-04", "2097-05", "2097-06"} {
		p.record(t, spend(giro, m+"-01", food, "400"))
		p.record(t, spend(giro, m+"-02", gone, "50"))
	}
	usual := func() string {
		t.Helper()
		f := p.forecast(t, in)
		if f.Totals.Expenses.Usual == nil {
			return "none"
		}
		sum, err := f.Totals.Expenses.Usual.Total()
		if err != nil {
			t.Fatal(err)
		}
		return sum.Decimal()
	}
	// January and February are not recorded, so they count like the others.
	if got := usual(); got != "5400.00" {
		t.Error(got)
	}
	in.Complete = []string{"2097-02", "2097-01", "2097-02"}
	if got := usual(); got != "4500.00" {
		t.Error("two months without spending:", got)
	}
	// A contract that is due counts, and one of a closed category does not.
	p.repeat(t, "Insurer", food, 12, "2097-09-10", "1000")
	p.repeat(t, "Club", gone, 1, "2097-01-20", "50")
	if got := usual(); got != "5850.00" { // 3 × 450, 7 × 500 and 1000; the club is not among the other 50
		t.Error(got)
	}
	accounts, err := p.Accounts(t.Context(), p.scope)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(accounts, func(a ledger.Account) bool { return a.ID == gone })
	if _, err := p.SetClosed(t.Context(), p.scope, gone, accounts[i].Version, true, true); err != nil {
		t.Fatal(err)
	}
	if got := usual(); got != "5200.00" { // what happened stays, 4 × 450, and then only food
		t.Error("closed category:", got)
	}
	// What has no rate is named and not in the sums.
	before := usual()
	p.record(t, spend(euro, "2097-06-03", food, "10"))
	if f := p.forecast(t, in); usual() != before || len(f.Missing) != 1 || f.Missing[0].Expenses.Decimal() != "10.00" || f.Missing[0].Currency != "EUR" {
		t.Errorf("%s, before %s, %+v", usual(), before, f.Missing)
	}
	for name, bad := range map[string]forecast.Settings{
		"no day":           {Today: "x"},
		"no month":         {Today: in.Today, First: "2097-13"},
		"too late":         {Today: in.Today, First: "2097-07"},
		"too early":        {Today: in.Today, First: "2096-06"},
		"not over":         {Today: in.Today, Complete: []string{"2097-06"}},
		"another month":    {Today: in.Today, Complete: []string{"2096-12"}},
		"nothing sensible": {Today: in.Today, Complete: []string{"x"}},
	} {
		if _, err := p.forecasts().Year(t.Context(), p.scope, bad); !errors.Is(err, forecast.ErrSettings) && !errors.Is(err, ledger.ErrDate) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// TestForecastSources checks which budgets, months and payments count.
func TestForecastSources(t *testing.T) {
	t.Parallel()
	p := newPlanner(t)
	giro, food := p.account(t, ledger.Asset, "CHF"), p.category(t, ledger.Expense, "Food F", "")
	sum := func(y *budget.Year) string {
		t.Helper()
		if y == nil {
			return "none"
		}
		total, err := y.Total()
		if err != nil {
			t.Fatal(err)
		}
		return total.Decimal()
	}
	check := func(name string, in forecast.Settings, first, currency, planned, usual string) forecast.Forecast {
		t.Helper()
		f := p.forecast(t, in)
		if got := f.Totals.Left; f.Settings.First != first || f.Currency != currency || sum(got.Planned) != planned || sum(got.Usual) != usual {
			t.Errorf("%s: from %s in %s, planned %s, usual %s", name, f.Settings.First, f.Currency, sum(got.Planned), sum(got.Usual))
		}
		return f
	}
	// A draft does not count, not even its first month.
	today := ledger.Date("2097-06-15")
	draft := p.start(t, "2097-04", "")
	check("draft", forecast.Settings{Today: today}, "2097-01", "CHF", "none", "none")
	if err := p.Discard(t.Context(), p.scope, draft.ID, draft.Version); err != nil {
		t.Fatal(err)
	}
	// Payments to and from other spaces have no category.
	p.record(t, ledger.Input{Kind: ledger.Sent, Date: "2097-06-02", AccountID: giro, Amount: "300"})
	p.record(t, ledger.Input{Kind: ledger.Received, Date: "2097-06-03", AccountID: giro, Amount: "70"})
	p.adopt(t, p.save(t, p.start(t, "2097-01", ""), each(food, "100"), budget.LineInput{Movement: budget.Sent, Amounts: each("", "200").Amounts}))
	f := check("movements", forecast.Settings{Today: today}, "2097-01", "CHF", "-3630.00", "none") // 12 × 100, 11 × 200 + 300, less 70
	if len(f.Rows) != 3 || f.Rows[1].Movement != budget.Received || f.Rows[2].Movement != budget.Sent || sum(f.Totals.Received.Planned) != "70.00" || sum(f.Totals.Sent.Planned) != "2500.00" {
		t.Errorf("%+v", f.Rows)
	}
	// Half of these months have neither a budget nor a history.
	check("half a budget", forecast.Settings{Today: today, First: "2097-06"}, "2097-06", "CHF", "none", "none")

	// A bill of December arrives in January, so the plan of January does not
	// have it. Another one is due later and not on the list yet.
	p.repeat(t, "Insurer", food, 3, "2096-12-28", "300")
	p.record(t, spend(giro, "2097-01-05", food, "50"))
	in := spend(giro, "2097-01-05", food, "300")
	in.Labels = &ledger.LabelInput{Counterparty: "Insurer"}
	p.record(t, in)
	f = p.forecast(t, forecast.Settings{Today: "2097-01-10"})
	if got := f.Rows[0].Planned[0].Decimal(); got != "400.00" || len(f.Rows[0].Due) != 0 {
		t.Errorf("January %s, due %+v", got, f.Rows[0].Due)
	}
	if f = p.forecast(t, forecast.Settings{Today: today}); len(f.Rows[0].Due) != 2 || f.Rows[0].Due[0].Date != "2097-03-28" {
		t.Errorf("due until June: %+v", f.Rows[0].Due)
	}

	// The budget keeps its currency when the space gets another one.
	spaces := space.NewService(p.s)
	admin, err := spaces.Authorize(t.Context(), "anna", p.scope.SpaceID(), space.Manage)
	if err != nil {
		t.Fatal(err)
	}
	about, err := spaces.Get(t.Context(), admin)
	if err != nil {
		t.Fatal(err)
	}
	about.Currency = "EUR"
	if _, err := spaces.Update(t.Context(), admin, about.Version, about.Details); err != nil {
		t.Fatal(err)
	}
	if f = p.forecast(t, forecast.Settings{Today: today}); f.Currency != "CHF" || f.Totals.Left.Planned == nil {
		t.Errorf("year of the budget: %s", f.Currency)
	}
	if f = p.forecast(t, forecast.Settings{Today: today, First: "2097-02"}); f.Currency != "EUR" || f.Totals.Left.Planned != nil || f.Months[0].Budgeted {
		t.Errorf("another budget year: %s", f.Currency)
	}
}

// TestForecastLeftOut keeps what a person left out of the budget.
func TestForecastLeftOut(t *testing.T) {
	t.Parallel()
	p := newPlanner(t)
	giro, food := p.account(t, ledger.Asset, "CHF"), p.category(t, ledger.Expense, "Food F", "")
	for _, m := range []string{"2097-01", "2097-02", "2097-03"} {
		p.record(t, spend(giro, m+"-01", food, "400"))
	}
	sofa := p.record(t, spend(giro, "2097-01-20", food, "3000")).ID
	july := func() string {
		return p.forecast(t, forecast.Settings{Today: "2097-03-15"}).Rows[0].Usual[6].Decimal()
	}
	if got := july(); got != "1900.00" {
		t.Error("everything:", got)
	}
	in := budget.Settings{Today: "2097-03-15", First: "2097-01", LeftOut: []string{sofa}}
	fingerprint, err := p.propose(t, in).Fingerprint()
	if err != nil {
		t.Fatal(err)
	}
	draft, err := p.StartProposed(t.Context(), p.scope, uuid.New().String(), in, fingerprint, budget.Version{})
	if err != nil {
		t.Fatal(err)
	}
	p.adopt(t, draft)
	if got := july(); got != "400.00" {
		t.Error("without the sofa:", got)
	}
}
