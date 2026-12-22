package sqlite

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"testing"
	"uuid"

	"github.com/pblumer/moolah/internal/budget"
	"github.com/pblumer/moolah/internal/forecast"
	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/recurring"
)

func (p planner) balances(t *testing.T, in forecast.Settings) forecast.Balances {
	t.Helper()
	out, err := p.forecasts().Balances(t.Context(), p.scope, in)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func (p planner) transfer(t *testing.T, in recurring.TransferInput, payments ...string) {
	t.Helper()
	if err := recurring.NewTransfers(p.s, p.book.Service).Add(t.Context(), p.scope, uuid.New().String(), in, payments); err != nil {
		t.Fatal(err)
	}
}

func courseText(c *forecast.Course) (first string, days []string) {
	for _, d := range c.Days {
		days = append(days, d.Decimal())
	}
	return string(c.First), days
}

// addsUp checks that the accounts change by what the forecast still expects.
func addsUp(t *testing.T, f forecast.Forecast, b forecast.Balances) {
	t.Helper()
	for _, e := range []struct {
		name     string
		estimate func(forecast.Row) *budget.Year
		course   func(forecast.Balance) *forecast.Course
	}{
		{"planned", func(r forecast.Row) *budget.Year { return r.Planned }, func(b forecast.Balance) *forecast.Course { return b.Planned }},
		{"usual", func(r forecast.Row) *budget.Year { return r.Usual }, func(b forecast.Balance) *forecast.Course { return b.Usual }},
	} {
		if e.estimate(f.Totals.Left) == nil {
			continue
		}
		expected, changed := int64(0), int64(0)
		for i, m := range f.Months {
			if m.Open {
				expected += e.estimate(f.Totals.Left)[i].Minor() - f.Totals.Left.Happened[i].Minor()
			}
		}
		for _, one := range b.Accounts {
			changed += e.course(one).End.Minor() - one.Start.Minor()
		}
		if expected != changed || len(b.Unplaced) > 0 {
			t.Errorf("%s: the accounts change by %d, the forecast expects %d, unplaced %v", e.name, changed, expected, b.Unplaced)
		}
	}
}

// TestBalances compares the program with values that testdata/balances.py
// calculated.
func TestBalances(t *testing.T) {
	t.Parallel()
	content, err := os.ReadFile("testdata/balances.json")
	if err != nil {
		t.Fatal(err)
	}
	var want struct {
		Accounts, Repeats [][]any
		Categories        [][2]string
		Saving            string
		Scenarios         []struct {
			Name, Today string
			Plan        map[string][]string
			History     [][6]string
			Accounts    map[string]struct {
				Recorded, Start, First string
				Days                   []string
			}
			Total struct {
				First string
				Days  []string
			}
		}
	}
	if err := json.Unmarshal(content, &want); err != nil {
		t.Fatal(err)
	}
	for _, c := range want.Scenarios {
		t.Run(c.Name, func(t *testing.T) {
			t.Parallel()
			p := newPlanner(t)
			ids, names := map[string]string{}, map[string]string{}
			for _, a := range want.Accounts {
				name := a[0].(string)
				kind := map[string]ledger.Type{"bank": ledger.Asset, "card": ledger.Liability}[a[1].(string)]
				ids[name] = p.account(t, kind, "CHF")
				names[ids[name]] = name
				if a[2] != "0.00" {
					p.record(t, ledger.Input{Kind: ledger.OpeningBalance, Date: "2025-09-30", AccountID: ids[name], Amount: a[2].(string)})
				}
			}
			for _, one := range want.Categories {
				ids[one[0]] = p.category(t, ledger.Type(one[1]), one[0]+" B", "")
			}
			for _, h := range c.History {
				in := spend(ids[h[2]], h[0], ids[h[3]], h[4])
				switch h[1] {
				case "income":
					in.Kind = ledger.Earning
				case "transfer":
					in = ledger.Input{Kind: ledger.Transfer, Date: ledger.Date(h[0]), AccountID: ids[h[2]], ToAccountID: ids[h[3]], Amount: h[4]}
				}
				if h[5] != "" {
					in.Labels = &ledger.LabelInput{Counterparty: h[5]}
				}
				p.record(t, in)
			}
			for _, r := range want.Repeats {
				p.repeat(t, r[0].(string), ids[r[1].(string)], int(r[2].(float64)), r[3].(string), r[4].(string))
			}
			p.transfer(t, recurring.TransferInput{State: recurring.Confirmed, FromID: ids["Giro"], ToID: ids["Savings"], Interval: 1, Due: "2025-10-26",
				Amount: want.Saving, Currency: "CHF"})
			p.transfer(t, recurring.TransferInput{State: recurring.Confirmed, FromID: ids["Giro"], ToID: ids["Card"], Interval: 1, Due: "2025-10-20", Currency: "CHF"})
			var lines []budget.LineInput
			for name, amounts := range c.Plan {
				lines = append(lines, budget.LineInput{CategoryID: ids[name], Amounts: amounts})
			}
			p.adopt(t, p.save(t, p.start(t, "2027-01", ""), lines...))

			in := forecast.Settings{Today: ledger.Date(c.Today)}
			got := p.balances(t, in)
			if len(got.Accounts) != len(c.Accounts) {
				t.Fatalf("%d accounts", len(got.Accounts))
			}
			for _, b := range got.Accounts {
				w := c.Accounts[names[b.AccountID]]
				first, days := courseText(b.Planned)
				if string(b.Recorded) != w.Recorded || b.Start.Decimal() != w.Start || first != w.First {
					t.Errorf("%s: recorded %s with %s, first %s", names[b.AccountID], b.Recorded, b.Start, first)
				}
				for i := range max(len(days), len(w.Days)) {
					if i >= len(days) || i >= len(w.Days) || days[i] != w.Days[i] {
						t.Errorf("%s: %d days, want %d; day %d differs", names[b.AccountID], len(days), len(w.Days), i)
						break
					}
				}
			}
			if first, days := courseText(got.Total.Planned); first != c.Total.First || !slices.Equal(days, c.Total.Days) {
				t.Errorf("total from %s, want %s:\n%v\n%v", first, c.Total.First, days, c.Total.Days)
			}
			addsUp(t, p.forecast(t, in), got)
			if again := p.balances(t, in); !reflect.DeepEqual(again, got) {
				t.Error("another result for the same input")
			}
		})
	}
}

// TestBalanceLimits warns once a balance falls below the limit.
func TestBalanceLimits(t *testing.T) {
	t.Parallel()
	p := newPlanner(t)
	giro, card := p.account(t, ledger.Asset, "CHF"), p.account(t, ledger.Liability, "CHF")
	rent, food := p.category(t, ledger.Expense, "Rent L", ""), p.category(t, ledger.Expense, "Food L", "")
	p.record(t, ledger.Input{Kind: ledger.OpeningBalance, Date: "2097-01-01", AccountID: giro, Amount: "6000"})
	for _, m := range []string{"2097-01", "2097-02", "2097-03"} {
		in := spend(giro, m+"-05", rent, "1500")
		in.Labels = &ledger.LabelInput{Counterparty: "Landlord"}
		p.record(t, in)
		p.record(t, spend(card, m+"-10", food, "300"))
	}
	p.repeat(t, "Landlord", rent, 1, "2097-01-05", "1500")
	b := p.balances(t, forecast.Settings{Today: "2097-03-31"})
	if len(b.Accounts) != 2 || b.Accounts[0].Limit == nil || b.Accounts[0].Limit.Decimal() != "0.00" || b.Accounts[1].Limit != nil {
		t.Fatalf("%+v", b.Accounts)
	}
	below := b.Accounts[0].Usual.Below
	if below == nil || below.Date != "2097-05-05" || below.Amount.Decimal() != "-1500.00" {
		t.Fatalf("below %+v", below)
	}
	if ch := b.Accounts[0].Usual.Changes; len(ch) != 1 || ch[0].Kind != forecast.Payment || ch[0].Amount.Decimal() != "-1500.00" {
		t.Errorf("changes %+v", ch)
	}
	if low := b.Accounts[0].Usual.Low; low.Date != "2097-12-05" || low.Amount.Decimal() != "-12000.00" {
		t.Errorf("low %+v", low)
	}

	// A person chooses another limit, and goes back to the usual one.
	forecasts := p.forecasts()
	if err := forecasts.SetLimit(t.Context(), p.scope, giro, 0, "-3000"); err != nil {
		t.Fatal(err)
	}
	if err := forecasts.SetLimit(t.Context(), p.scope, giro, 0, "-3000"); err == nil {
		t.Error("a second first limit")
	}
	b = p.balances(t, forecast.Settings{Today: "2097-03-31"})
	if got := b.Accounts[0]; got.LimitVersion != 1 || got.Usual.Below == nil || got.Usual.Below.Date != "2097-07-05" {
		t.Errorf("%+v %+v", got, got.Usual.Below)
	}
	for _, wrong := range []struct{ account, amount string }{{giro, "x"}, {food, "1"}, {giro, "1.001"}, {giro, "99999999999999999"}} {
		if err := forecasts.SetLimit(t.Context(), p.scope, wrong.account, 1, wrong.amount); err == nil {
			t.Error("accepted", wrong)
		}
	}
	if err := forecasts.SetLimit(t.Context(), p.scope, card, 0, "-5000"); err != nil {
		t.Fatal(err)
	}
	if err := forecasts.SetLimit(t.Context(), p.scope, giro, 1, ""); err != nil {
		t.Fatal(err)
	}
	if err := forecasts.SetLimit(t.Context(), p.scope, giro, 1, ""); err == nil {
		t.Error("removed twice")
	}
	b = p.balances(t, forecast.Settings{Today: "2097-03-31"})
	if b.Accounts[0].LimitVersion != 0 || b.Accounts[0].Limit.Decimal() != "0.00" || b.Accounts[1].Limit.Decimal() != "-5000.00" {
		t.Errorf("%+v", b.Accounts)
	}
	if got := p.count(t, "balance_limit"); got != 1 {
		t.Error(got, "limits")
	}
}

// TestBalanceCurrencies keeps each account in its currency and converts the
// total with the last rate.
func TestBalanceCurrencies(t *testing.T) {
	t.Parallel()
	p := newPlanner(t)
	giro, euro := p.account(t, ledger.Asset, "CHF"), p.account(t, ledger.Asset, "EUR")
	food := p.category(t, ledger.Expense, "Food C", "")
	p.record(t, ledger.Input{Kind: ledger.OpeningBalance, Date: "2097-01-01", AccountID: giro, Amount: "5000"})
	p.record(t, ledger.Input{Kind: ledger.OpeningBalance, Date: "2097-01-01", AccountID: euro, Amount: "100"})
	var club []string
	for _, m := range []string{"2097-01", "2097-02", "2097-03"} {
		p.record(t, spend(giro, m+"-10", food, "310"))
		in := spend(euro, m+"-15", food, "20")
		in.Labels = &ledger.LabelInput{Counterparty: "Club"}
		club = append(club, p.record(t, in).ID)
	}
	// Somebody confirmed it in francs, although the euro account pays it.
	if err := recurring.NewService(p.s, p.book.Service).Add(t.Context(), p.scope, uuid.New().String(), recurring.Input{State: recurring.Confirmed,
		Counterparty: "Club", CategoryID: food, Interval: 1, Due: "2097-01-15", Amount: "20", Currency: "CHF"}, club); err != nil {
		t.Fatal(err)
	}
	b := p.balances(t, forecast.Settings{Today: "2097-03-31"})
	// The euro account does not get the payment in francs, and is not in the total.
	if b.Accounts[1].Usual.End.String() != "EUR 40.00" || !slices.Equal(b.Total.Unconverted, []string{euro}) ||
		b.Total.Usual.End != b.Accounts[0].Usual.End {
		t.Errorf("%v, %v, total %v", b.Accounts[1].Usual.End, b.Total.Unconverted, b.Total.Usual.End)
	}
	if _, err := p.book.AddRate(t.Context(), p.scope, uuid.New().String(), "2097-02-01", "EUR", "CHF", "0.9", "Bank"); err != nil {
		t.Fatal(err)
	}
	after := p.balances(t, forecast.Settings{Today: "2097-03-31"})
	euros, err := after.Total.Usual.End.Sub(after.Accounts[0].Usual.End)
	if err != nil || euros.Decimal() != "36.00" || len(after.Total.Unconverted) != 0 {
		t.Errorf("converted %s, %v", euros, after.Total.Unconverted)
	}
}

// TestBalancePayers checks which account gets what is spread over a month.
func TestBalancePayers(t *testing.T) {
	t.Parallel()
	p := newPlanner(t)
	euro, giro, card := p.account(t, ledger.Asset, "EUR"), p.account(t, ledger.Asset, "CHF"), p.account(t, ledger.Liability, "CHF")
	food, rent := p.category(t, ledger.Expense, "Food P", ""), p.category(t, ledger.Expense, "Rent P", "")
	market := p.category(t, ledger.Expense, "Market P", food)
	p.adopt(t, p.save(t, p.start(t, "2097-01", ""), each(food, "300")))
	changes := func() (out []string) {
		t.Helper()
		b := p.balances(t, forecast.Settings{Today: "2097-01-10"})
		for _, one := range b.Accounts {
			change, err := one.Planned.End.Sub(one.Start)
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, change.Decimal())
		}
		return out
	}
	// Without a history, the first bank account in the currency pays.
	if got := changes(); !slices.Equal(got, []string{"0.00", "-3600.00", "0.00"}) {
		t.Error("without a history:", got)
	}
	// What was paid more than a year ago does not count.
	p.record(t, spend(card, "2095-06-01", market, "500"))
	if got := changes(); !slices.Equal(got, []string{"0.00", "-3600.00", "0.00"}) {
		t.Error("long ago:", got)
	}
	// The card paid a subcategory of the line, although the bank account paid more.
	p.record(t, spend(card, "2096-12-05", market, "80"))
	p.record(t, spend(giro, "2096-12-06", market, "30"))
	p.record(t, spend(giro, "2096-12-01", rent, "1000"))
	p.record(t, spend(euro, "2096-12-02", market, "2000"))
	if got := changes(); !slices.Equal(got, []string{"0.00", "0.00", "-3600.00"}) {
		t.Error("subcategory:", got)
	}
}
