package sqlite

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"uuid"

	"github.com/pblumer/moolah/internal/budget"
	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/money"
	"github.com/pblumer/moolah/internal/space"
)

type pairText struct {
	Month  []string `json:"month"`
	ToDate []string `json:"to_date"`
}

func textOf(p budget.Pair) pairText {
	list := func(v budget.Values) []string {
		return []string{v.Planned.Decimal(), v.Actual.Decimal(), v.Difference.Decimal()}
	}
	return pairText{list(p.Month), list(p.ToDate)}
}

func (p planner) compare(t *testing.T, id, month string) budget.Comparison {
	t.Helper()
	c, err := p.Compare(t.Context(), p.scope, id, month)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// TestComparison compares the program with values that testdata/comparison.py
// calculated, and with the monthly reports.
func TestComparison(t *testing.T) {
	t.Parallel()
	p := newVolumePlanner(t)
	content, err := os.ReadFile("testdata/comparison.json")
	if err != nil {
		t.Fatal(err)
	}
	var want struct {
		First      string
		Accounts   map[string]string
		Rates      map[string]string
		Categories map[string]struct{ Type, Parent string }
		Lines      map[string][]string
		Steps      []struct {
			Kind, Date, Account, To, Amount string
			ToAmount                        string `json:"to_amount"`
			Parts                           map[string]string
			Refunds                         *int
		}
		Months map[string]struct {
			Rows map[string]struct {
				Budgeted bool
				pairText
			}
			Totals  map[string]pairText
			Missing map[string]map[string][]string
		}
	}
	if err := json.Unmarshal(content, &want); err != nil {
		t.Fatal(err)
	}
	ids, names := map[string]string{}, map[string]string{"sent": "sent", "received": "received"}
	for name, currency := range want.Accounts {
		ids[name] = p.account(t, ledger.Asset, currency)
	}
	for _, parents := range []bool{true, false} {
		for name, c := range want.Categories {
			if (c.Parent == "") == parents {
				ids[name] = p.category(t, ledger.Type(c.Type), name+" of the test", ids[c.Parent])
				names[ids[name]] = name
			}
		}
	}
	for date, value := range want.Rates {
		p.rate(t, date, "EUR", value, "CHF")
	}
	var recorded []string
	for _, step := range want.Steps {
		in := ledger.Input{Kind: ledger.EntryKind(step.Kind), Date: ledger.Date(step.Date), AccountID: ids[step.Account],
			ToAccountID: ids[step.To], Amount: step.Amount, ToAmount: step.ToAmount}
		for name, amount := range step.Parts {
			in.Parts = append(in.Parts, ledger.InputPart{CategoryID: ids[name], Amount: amount})
		}
		if step.Refunds != nil {
			in.Refunds = recorded[*step.Refunds]
		}
		recorded = append(recorded, p.record(t, in).ID)
	}
	var lines []budget.LineInput
	for name, amounts := range want.Lines {
		line := budget.LineInput{CategoryID: ids[name], Amounts: amounts}
		if ids[name] == "" {
			line.Movement = budget.Movement(name)
		}
		lines = append(lines, line)
	}
	r := p.adopt(t, p.save(t, p.start(t, want.First, ""), lines...))

	check := func() {
		t.Helper()
		file := p.exportedBudget(t, r.ID)
		for month, expected := range want.Months {
			for name, e := range expected.Rows {
				for status, budgeted := range map[string]bool{"budgeted": true, "not_budgeted": false} {
					key := month + " " + status + " " + name + " CHF"
					// What happened in an earlier month only is left out.
					if got := file[key]; e.Budgeted == budgeted && (got != nil || budgeted || e.Month[1] != "0.00") && !reflect.DeepEqual(got, e.Month) {
						t.Errorf("exported %s: %v, want %v", key, got, e.Month)
					}
					delete(file, key)
				}
			}
			for currency, flows := range expected.Missing {
				for name, amounts := range flows {
					key := month + " no_rate " + strings.TrimSuffix(name, "s") + " " + currency
					if amounts[0] != "0.00" && !reflect.DeepEqual(file[key], []string{"", amounts[0], ""}) {
						t.Errorf("exported %s: %v, want %v", key, file[key], amounts[0])
					}
					delete(file, key)
				}
			}
		}
		for key := range file {
			if want.Months[key[:7]].Rows != nil {
				t.Error("exported too much:", key, file[key])
			}
		}
		p.exported(t, slices.Collect(maps.Keys(want.Months))...)
		for month, expected := range want.Months {
			c := p.compare(t, r.ID, month)
			if c.Currency != "CHF" || c.First != want.First || c.Month != month || len(c.Rows) != len(expected.Rows) {
				t.Errorf("%s: %+v", month, c)
			}
			for i, row := range c.Rows {
				name := names[row.CategoryID+string(row.Movement)]
				if e, ok := expected.Rows[name]; !ok || e.Budgeted != row.Budgeted || !reflect.DeepEqual(textOf(row.Pair), e.pairText) {
					t.Errorf("%s, %s: %+v %v, want %+v", month, name, textOf(row.Pair), row.Budgeted, e)
				}
				if i > 0 && row.Budgeted && !c.Rows[i-1].Budgeted {
					t.Errorf("%s: lines must come first", month)
				}
			}
			for name, pair := range map[string]budget.Pair{"income": c.Income, "expenses": c.Expenses, "sent": c.Sent, "received": c.Received, "left": c.Left} {
				if got := textOf(pair); !reflect.DeepEqual(got, expected.Totals[name]) {
					t.Errorf("%s, %s: %v, want %v", month, name, got, expected.Totals[name])
				}
			}
			missing := map[string]map[string][]string{}
			for _, m := range c.Missing {
				missing[m.Currency] = map[string][]string{}
				for name, sums := range map[string][2]money.Amount{"income": {m.Month.Income, m.ToDate.Income}, "expenses": {m.Month.Expenses, m.ToDate.Expenses},
					"sent": {m.Month.Sent, m.ToDate.Sent}, "received": {m.Month.Received, m.ToDate.Received}} {
					if sums[1].Sign() != 0 {
						missing[m.Currency][name] = []string{sums[0].Decimal(), sums[1].Decimal()}
					}
				}
			}
			if !reflect.DeepEqual(missing, expected.Missing) {
				t.Errorf("%s: missing %v, want %v", month, missing, expected.Missing)
			}
		}
	}
	check()
	for month := range want.Months {
		report, c := p.month(t, month), p.compare(t, r.ID, month)
		if report.Income != c.Income.Month.Actual || report.Expenses != c.Expenses.Month.Actual ||
			report.Sent != c.Sent.Month.Actual || report.Received != c.Received.Month.Actual {
			t.Errorf("%s differs from the monthly report", month)
		}
	}

	// The budget keeps its currency, and so do the results.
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
	if p.month(t, "2026-06").Currency != "EUR" {
		t.Fatal("the space has another currency now")
	}
	check()
}

func TestComparisonMonths(t *testing.T) {
	t.Parallel()
	p := newPlanner(t)
	bank, food := p.account(t, ledger.Asset, "CHF"), p.category(t, ledger.Expense, "Food at home", "")
	r := p.save(t, p.start(t, "2026-04", ""), each(food, "100"))
	for _, month := range []string{"2026-03", "2027-04", "2026-4", "", "2026-13"} {
		if _, err := p.Compare(t.Context(), p.scope, r.ID, month); !errors.Is(err, budget.ErrOutside) {
			t.Errorf("%q: %v", month, err)
		}
	}
	if _, err := p.Compare(t.Context(), p.scope, uuid.New().String(), "2026-04"); !errors.Is(err, budget.ErrNotFound) {
		t.Error(err)
	}
	// What cancels itself out over the year is still not left out of its month.
	toy := p.category(t, ledger.Expense, "Toys and games", "")
	bought := p.record(t, spend(bank, "2026-04-10", toy, "30"))
	in := spend(bank, "2026-05-10", toy, "30")
	in.Kind, in.Refunds = ledger.Refund, bought.ID
	p.record(t, in)
	c := p.compare(t, r.ID, "2026-05")
	if len(c.Rows) != 2 || c.Rows[1].CategoryID != toy || c.Rows[1].Budgeted || c.Rows[1].Month.Actual.Decimal() != "-30.00" ||
		c.Rows[1].ToDate.Actual.Sign() != 0 || c.Left.ToDate.Planned.Decimal() != "-200.00" || c.Left.Month.Actual.Decimal() != "30.00" {
		t.Errorf("%+v", c)
	}
	// Somebody else's space
	other := newBook(t, p.s, "ben")
	if _, err := p.Compare(t.Context(), other.scope, r.ID, "2026-05"); !errors.Is(err, budget.ErrNotFound) {
		t.Error(err)
	}
}
