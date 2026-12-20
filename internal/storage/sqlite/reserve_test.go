package sqlite

import (
	"fmt"
	"maps"
	"testing"
	"time"

	"github.com/pblumer/moolah/internal/forecast"
	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/recurring"
	"uuid"
)

// TestReserves checks that a yearly bill is set aside month by month, but
// leaves the balance once and in full on its day.
func TestReserves(t *testing.T) {
	t.Parallel()
	p := newPlanner(t)
	giro := p.account(t, ledger.Asset, "CHF")
	insurance, rent := p.category(t, ledger.Expense, "Insurance R", ""), p.category(t, ledger.Expense, "Rent R", "")
	bonus := p.category(t, ledger.Income, "Bonus R", "")
	p.record(t, ledger.Input{Kind: ledger.OpeningBalance, Date: "2095-01-01", AccountID: giro, Amount: "50000"})
	paid := func(in ledger.Input, party string) {
		in.Labels = &ledger.LabelInput{Counterparty: party}
		p.record(t, in)
	}
	for _, year := range []string{"2095", "2096"} {
		paid(spend(giro, year+"-11-10", insurance, "1200"), "Insurer")
		paid(ledger.Input{Kind: ledger.Earning, Date: ledger.Date(year + "-12-20"), AccountID: giro,
			Parts: []ledger.InputPart{{CategoryID: bonus, Amount: "2000"}}}, "Employer")
	}
	for m := time.Date(2096, 1, 5, 0, 0, 0, 0, time.UTC); m.Before(time.Date(2097, 4, 1, 0, 0, 0, 0, time.UTC)); m = m.AddDate(0, 1, 0) {
		paid(spend(giro, m.Format(time.DateOnly), rent, "1500"), "Landlord")
		if m.Month() == 1 || m.Month() == 7 {
			paid(spend(giro, m.AddDate(0, 0, 10).Format(time.DateOnly), insurance, "330"), "Water")
		}
	}
	p.repeat(t, "Insurer", insurance, 12, "2096-11-10", "1200")
	p.repeat(t, "Landlord", rent, 1, "2097-01-05", "1500")
	p.repeat(t, "Water", insurance, 6, "2096-01-15", "300") // the payments are newer, and say 330
	if err := recurring.NewService(p.s, p.book.Service).Add(t.Context(), p.scope, uuid.New().String(), recurring.Input{
		State: recurring.Confirmed, Counterparty: "Employer", CategoryID: bonus, Interval: 12, Due: "2096-12-20", Amount: "2000", Currency: "CHF"}, nil); err != nil {
		t.Fatal(err)
	}

	// Only the expenses that are not monthly need a reserve: four of twelve
	// parts of the insurance by March, and two of six of the water.
	r, err := recurring.NewService(p.s, p.book.Service).Reserves(t.Context(), p.scope, "2097-03-31")
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Reserves) != 2 || len(r.Totals) != 1 {
		t.Fatalf("%+v", r)
	}
	if water := r.Reserves[0]; fmt.Sprintln(water.Counterparty, water.Next, water.Monthly, water.Months, water.Now) != "Water 2097-07-15 CHF 55.00 2 CHF 110.00\n" {
		t.Error(water)
	}
	one := r.Reserves[1]
	if got := fmt.Sprintln(one.Counterparty, one.Previous, one.Next, one.Monthly, one.Months, one.Now, r.Totals[0].Monthly, r.Totals[0].Now); got !=
		"Insurer 2096-11-10 2097-11-10 CHF 100.00 4 CHF 400.00 CHF 155.00 CHF 510.00\n" {
		t.Error(got)
	}

	// The balance changes only on the days of payment.
	b := p.balances(t, forecast.Settings{Today: "2097-03-31"})
	course := b.Accounts[0].Usual
	changes := map[string]string{}
	first, _ := time.Parse(time.DateOnly, string(course.First))
	before := b.Accounts[0].Start
	for i, day := range course.Days {
		change, err := day.Sub(before)
		if err != nil {
			t.Fatal(err)
		}
		if change.Sign() != 0 {
			changes[first.AddDate(0, 0, i).Format(time.DateOnly)] = change.Decimal()
		}
		before = day
	}
	want := map[string]string{"2097-07-15": "-330.00", "2097-11-10": "-1200.00", "2097-12-20": "2000.00"}
	for m := 4; m <= 12; m++ {
		want[fmt.Sprintf("2097-%02d-05", m)] = "-1500.00"
	}
	if !maps.Equal(changes, want) {
		t.Errorf("%v", changes)
	}
}
