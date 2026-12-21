package unusual

import (
	"fmt"
	"testing"

	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/recurring"
)

// facts is a small invented ledger: [date, account, counterparty, category,
// amount in cents].
func small(t *testing.T, today ledger.Date, rows ...[5]any) Facts {
	t.Helper()
	f := Facts{Today: today}
	for i, r := range rows {
		f.Movements = append(f.Movements, Movement{TransactionID: fmt.Sprintf("t%02d", i), Date: ledger.Date(r[0].(string)),
			AccountID: r[1].(string), Counterparty: r[2].(string), CategoryID: r[3].(string), Amount: chf(t, int64(r[4].(int)))})
	}
	return f
}

func found(f Facts) (out []string) {
	for _, one := range Find(f) {
		out = append(out, string(one.Kind)+" "+one.Subject)
	}
	return out
}

// many are forty small expenses to different shops.
func many() (out [][5]any) {
	for i := range 40 {
		out = append(out, [5]any{fmt.Sprintf("2097-01-%02d", i%28+1), "card", fmt.Sprintf("Shop %d", i), "food", 1000 + 100*i})
	}
	return out
}

func TestRules(t *testing.T) {
	t.Parallel()
	shop := func(date string, amount int) [5]any { return [5]any{date, "giro", "Shop", "food", amount} }
	for name, c := range map[string]struct {
		rows []([5]any)
		want string
	}{
		"high":                        {[]([5]any){shop("2097-01-01", 50), shop("2097-02-01", 60), shop("2097-03-01", 40), shop("2097-06-01", 240)}, "[high t03]"},
		"not above everything before": {[]([5]any){shop("2097-01-01", 50), shop("2097-02-01", 300), shop("2097-03-01", 40), shop("2097-06-01", 240)}, "[]"},
		"after today":                 {[]([5]any){shop("2097-01-01", 50), shop("2097-02-01", 60), shop("2097-03-01", 40), shop("2097-07-01", 240)}, "[]"},
		"before the window":           {[]([5]any){shop("2097-01-01", 50), shop("2097-02-01", 60), shop("2097-03-01", 40), shop("2097-03-30", 240)}, "[]"},
		"history is two years": {[]([5]any){shop("2094-01-01", 50), shop("2094-02-01", 60), shop("2094-03-01", 40), shop("2097-06-01", 240)},
			"[]"}, // too old to know, and too small to be new
		"new":                  {append(many(), [5]any{"2097-06-10", "card", "Travel", "fun", 20000}), "[new t40]"},
		"new, but few known":   {append(many()[:15], [5]any{"2097-06-10", "card", "Travel", "fun", 20000}), "[]"},
		"twice":                {[]([5]any){shop("2097-06-01", 50), shop("2097-06-03", 50)}, "[duplicate t01]"},
		"four days apart":      {[]([5]any){shop("2097-06-01", 50), shop("2097-06-05", 50)}, "[]"},
		"another account":      {[]([5]any){shop("2097-06-01", 50), {"2097-06-02", "card", "Shop", "food", 50}}, "[]"},
		"another category":     {[]([5]any){shop("2097-06-01", 50), {"2097-06-02", "giro", "Shop", "home", 50}}, "[]"},
		"another counterparty": {[]([5]any){shop("2097-06-01", 50), {"2097-06-02", "giro", "Bakery", "food", 50}}, "[]"},
		"often twice": {[]([5]any){shop("2097-01-01", 50), shop("2097-01-02", 50), shop("2097-02-01", 70), shop("2097-02-02", 70),
			shop("2097-06-01", 30), shop("2097-06-02", 30)}, "[]"},
		// Earlier pairs of others in the category, or on other accounts, do not count.
		"twice, others were too": {[]([5]any){{"2097-01-01", "giro", "", "food", 50}, {"2097-01-02", "giro", "", "food", 50},
			{"2097-02-01", "giro", "Bakery", "food", 70}, {"2097-02-02", "giro", "Bakery", "food", 70},
			{"2097-06-01", "giro", "", "food", 30}, {"2097-06-02", "giro", "", "food", 30}}, "[duplicate t05]"},
		"twice, earlier on two accounts": {[]([5]any){shop("2097-01-01", 50), {"2097-01-02", "card", "Shop", "food", 50},
			shop("2097-02-01", 70), {"2097-02-02", "card", "Shop", "food", 70}, shop("2097-06-01", 30), shop("2097-06-02", 30)}, "[duplicate t05]"},
		// The pair just before does not hide the third.
		"three times": {[]([5]any){shop("2097-01-01", 50), shop("2097-01-02", 50), shop("2097-06-20", 30), shop("2097-06-21", 30),
			shop("2097-06-22", 30)}, "[duplicate t04 duplicate t03]"},
	} {
		if got := fmt.Sprint(found(small(t, "2097-06-30", c.rows...))); got != c.want {
			t.Errorf("%s: %s, want %s", name, got, c.want)
		}
	}
}

// TestRecurringRules checks that a confirmed payment is compared with its
// earlier amounts and not with the counterparty.
func TestRecurringRules(t *testing.T) {
	t.Parallel()
	f := small(t, "2097-06-30",
		[5]any{"2096-06-10", "giro", "Insurer", "insurance", 120000},
		[5]any{"2097-01-05", "giro", "Insurer", "insurance", 1000},
		[5]any{"2097-02-05", "giro", "Insurer", "insurance", 1000},
		[5]any{"2097-03-05", "giro", "Insurer", "insurance", 1000},
		[5]any{"2097-06-10", "giro", "Insurer", "insurance", 125000})
	yearly := recurring.Known{Recurring: recurring.Recurring{ID: "r", State: recurring.Confirmed, Counterparty: "Insurer", CategoryID: "insurance",
		Schedule: recurring.Schedule{Interval: 12, Due: "2096-06-10"}, Amount: chf(t, 120000)}}
	for _, i := range []int{0, 4} {
		m := f.Movements[i]
		p := recurring.Payment{TransactionID: m.TransactionID, Date: m.Date, AccountID: m.AccountID, Counterparty: m.Counterparty, CategoryID: m.CategoryID, Amount: m.Amount}
		yearly.Paid, yearly.Last = append(yearly.Paid, p), &p
	}
	f.Known = []recurring.Known{yearly}
	if got := fmt.Sprint(found(f)); got != "[]" {
		t.Errorf("4%% more: %s", got)
	}
	f.Movements[4].Amount = chf(t, 100000)
	yearly.Paid[1].Amount = chf(t, 100000)
	if got := fmt.Sprint(found(f)); got != "[changed t04]" {
		t.Errorf("less: %s", got)
	}
	yearly.State = recurring.Rejected
	f.Known = []recurring.Known{yearly}
	if got := fmt.Sprint(found(f)); got != "[]" {
		t.Errorf("rejected: %s", got)
	}
	// Without the decision, the bill is far above what the insurer usually gets.
	f.Known, f.Movements[4].Amount = nil, chf(t, 125000)
	if got := fmt.Sprint(found(f)); got != "[high t04]" {
		t.Errorf("undecided: %s", got)
	}
}
