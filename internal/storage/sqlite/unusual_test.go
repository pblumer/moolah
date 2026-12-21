package sqlite

import (
	"errors"
	"fmt"
	"testing"
	"uuid"

	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/recurring"
	"github.com/pblumer/moolah/internal/space"
	"github.com/pblumer/moolah/internal/unusual"
)

func (b book) unusual() *unusual.Service {
	return unusual.NewService(b.store, recurring.NewService(b.store, b.Service))
}

func (b book) findings(t *testing.T, today ledger.Date) unusual.List {
	t.Helper()
	l, err := b.unusual().List(t.Context(), b.scope, today)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func describeFindings(list []unusual.Finding) (out []string) {
	for _, f := range list {
		one := fmt.Sprint(f.Kind, " ", f.Date, " ", f.Counterparty, " ", f.Amount)
		if f.Usual != nil {
			one += fmt.Sprint(" usual ", *f.Usual, " of ", f.Count)
		}
		if f.Low != nil {
			one += fmt.Sprint(" low ", *f.Low)
		}
		if f.Recorded != "" {
			one += " recorded " + string(f.Recorded)
		}
		out = append(out, one)
	}
	return out
}

// TestUnusual checks the reading from the ledger and the decisions. The rules
// themselves are tested with invented households in internal/unusual.
func TestUnusual(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	b := newBook(t, s, "anna")
	giro, card := b.account(t, ledger.Asset, "CHF"), b.account(t, ledger.Liability, "CHF")
	food, rent, wages := b.account(t, ledger.Expense, ""), b.account(t, ledger.Expense, ""), b.account(t, ledger.Income, "")
	pay := func(account, date, category, amount, party string) string {
		in := spend(account, date, category, amount)
		in.Labels = &ledger.LabelInput{Counterparty: party}
		return b.record(t, in).ID
	}
	for _, m := range []string{"2097-01", "2097-02", "2097-03", "2097-04", "2097-05"} {
		pay(card, m+"-03", food, "50", "Shop")
		rise := map[bool]string{false: "1500", true: "1700"}[m == "2097-05"]
		pay(giro, m+"-01", rent, rise, "Landlord")
		in := ledger.Input{Kind: ledger.Earning, Date: ledger.Date(m + "-25"), AccountID: giro, Parts: []ledger.InputPart{{CategoryID: wages, Amount: "90000"}}}
		in.Labels = &ledger.LabelInput{Counterparty: "Employer"}
		b.record(t, in)
	}
	if err := recurring.NewService(s, b.Service).Add(t.Context(), b.scope, uuid.New().String(), recurring.Input{State: recurring.Confirmed,
		Counterparty: "Landlord", CategoryID: rent, Interval: 1, Due: "2097-01-01", Amount: "1500", Currency: "CHF"}, nil); err != nil {
		t.Fatal(err)
	}
	// Rent rises in May and does not come in June; the shop charges far more
	// and twice; income is never unusual.
	pay(giro, "2097-06-01", rent, "0.5", "Other") // the account is recorded in June
	b.record(t, spend(giro, "2097-06-20", food, "3"))
	high := pay(card, "2097-06-10", food, "400", "Shop")
	// The largest part says the category; a transfer is no expense.
	in := ledger.Input{Kind: ledger.Spending, Date: "2097-06-12", AccountID: card,
		Parts: []ledger.InputPart{{CategoryID: rent, Amount: "5"}, {CategoryID: food, Amount: "395"}}, Labels: &ledger.LabelInput{Counterparty: "Shop"}}
	twice := b.record(t, in).ID
	moved := b.record(t, ledger.Input{Kind: ledger.Transfer, Date: "2097-06-12", AccountID: giro, ToAccountID: card, Amount: "400"}).ID
	all, err := s.Movements(t.Context(), b.scope, "2097-06-12", "2097-06-12")
	if err != nil || len(all) != 1 || all[0].TransactionID != twice || all[0].CategoryID != food || all[0].Amount.Decimal() != "400.00" {
		t.Errorf("movements %+v %v, not %s", all, err, moved)
	}
	list := b.findings(t, "2097-06-30")
	want := []string{
		"duplicate 2097-06-12 Shop CHF 400.00",
		"high 2097-06-10 Shop CHF 400.00 usual CHF 50.00 of 5",
		"missing 2097-06-01 Landlord CHF 1700.00 recorded 2097-06-20",
		"changed 2097-05-01 Landlord CHF 1700.00 usual CHF 1500.00 of 4 low CHF 1500.00",
	}
	if got := describeFindings(list.Findings); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("got %q", got)
	}
	if list.Findings[0].Other != high || list.Findings[0].Subject != twice {
		t.Errorf("%+v", list.Findings[0])
	}

	// Fine does not come back, and can be taken back; only for what is found.
	service := b.unusual()
	if err := service.SetFine(t.Context(), b.scope, "2097-06-30", unusual.High, high, true); err != nil {
		t.Fatal(err)
	}
	if err := service.SetFine(t.Context(), b.scope, "2097-06-30", unusual.High, high, true); err != nil {
		t.Error("twice:", err)
	}
	list = b.findings(t, "2097-06-30")
	if len(list.Findings) != 3 || len(list.Fine) != 1 || list.Fine[0].Subject != high {
		t.Errorf("%q, fine %q", describeFindings(list.Findings), describeFindings(list.Fine))
	}
	for name, c := range map[string]struct {
		kind    unusual.Kind
		subject string
	}{"another kind": {unusual.New, high}, "not found": {unusual.High, twice}, "invented": {unusual.Missing, "x"}} {
		if err := service.SetFine(t.Context(), b.scope, "2097-06-30", c.kind, c.subject, true); !errors.Is(err, unusual.ErrNotFound) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := service.SetFine(t.Context(), b.scope, "2097-06-30", unusual.Duplicate, twice, true); err != nil {
		t.Fatal(err)
	}
	if err := service.SetFine(t.Context(), b.scope, "2097-06-30", unusual.High, high, false); err != nil {
		t.Fatal(err)
	}
	if list = b.findings(t, "2097-06-30"); len(list.Findings) != 3 || len(list.Fine) != 1 || list.Fine[0].Kind != unusual.Duplicate {
		t.Errorf("taken back: %q, fine %q", describeFindings(list.Findings), describeFindings(list.Fine))
	}
	if err := service.SetFine(t.Context(), b.scope, "2097-06-30", unusual.Duplicate, twice, false); err != nil {
		t.Fatal(err)
	}

	// Only the last 90 days count.
	if list = b.findings(t, "2097-09-30"); len(list.Findings) != 0 {
		t.Errorf("later: %q", describeFindings(list.Findings))
	}

	// A viewer sees, but cannot decide; another space sees nothing.
	if _, err := s.db.Exec("UPDATE membership SET role = ? WHERE person_id = 'anna'", space.Viewer); err != nil {
		t.Fatal(err)
	}
	viewer, err := space.NewService(s).Authorize(t.Context(), "anna", b.scope.SpaceID(), space.View)
	if err != nil {
		t.Fatal(err)
	}
	if l, err := service.List(t.Context(), viewer, "2097-06-30"); err != nil || len(l.Findings) != 4 {
		t.Error("viewer:", l, err)
	}
	if err := service.SetFine(t.Context(), viewer, "2097-06-30", unusual.High, high, true); !errors.Is(err, space.ErrForbidden) {
		t.Error("viewer decided:", err)
	}
	other := newBook(t, s, "ben")
	if l := other.findings(t, "2097-06-30"); len(l.Findings)+len(l.Fine) != 0 {
		t.Errorf("another space: %q", describeFindings(l.Findings))
	}
	if err := other.unusual().SetFine(t.Context(), other.scope, "2097-06-30", unusual.Duplicate, twice, true); !errors.Is(err, unusual.ErrNotFound) {
		t.Error("another space decided:", err)
	}
	var events int
	if err := s.db.QueryRow("SELECT count(*) FROM audit_event WHERE action LIKE 'unusual.%'").Scan(&events); err != nil || events != 5 {
		// before the three below
		t.Error("audit:", events, err)
	}

	// Taking back one keeps the others of the same kind.
	for _, subject := range []string{"a", "b"} {
		if err := s.SetFine(t.Context(), b.scope, unusual.New, subject, true); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SetFine(t.Context(), b.scope, unusual.New, "a", false); err != nil {
		t.Fatal(err)
	}
	if fine, err := s.Fine(t.Context(), b.scope); err != nil || len(fine[unusual.New]) != 1 || !fine[unusual.New]["b"] {
		t.Error("fine:", fine, err)
	}

	// The last counterparty counts: it is no longer the same shop.
	if _, err := s.db.Exec("UPDATE membership SET role = ? WHERE person_id = 'anna'", space.Owner); err != nil {
		t.Fatal(err)
	}
	if _, err := b.SetLabels(t.Context(), b.scope, uuid.New().String(), twice, 1, ledger.LabelInput{Counterparty: "Market"}); err != nil {
		t.Fatal(err)
	}
	if list = b.findings(t, "2097-06-30"); len(list.Findings) != 3 || list.Findings[0].Kind != unusual.High {
		t.Errorf("relabelled: %q", describeFindings(list.Findings))
	}
}
