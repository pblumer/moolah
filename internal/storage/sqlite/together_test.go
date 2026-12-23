package sqlite

import (
	"errors"
	"strings"
	"testing"
	"uuid"

	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/space"
	"github.com/pblumer/moolah/internal/together"
)

// several has three spaces of Anna: a private and a shared one in francs, and
// one in euros with a rate of its own and dollars without any rate to francs.
type several struct {
	household
	*together.Service
	abroad                    book
	purse, dollars, food, pay string
}

func newSeveral(t *testing.T) several {
	t.Helper()
	h := newHousehold(t)
	spaces := space.NewService(h.store)
	created, err := spaces.Create(t.Context(), "anna", space.Private, space.Details{Name: "Abroad", Currency: "EUR", FiscalYearStartMonth: 1})
	if err != nil {
		t.Fatal(err)
	}
	s := several{household: h, abroad: openBook(t, h.store, "anna", created.ID)}
	s.Service = together.NewService(h.store, spaces, s.abroad.Service)
	s.purse, s.dollars = s.abroad.account(t, ledger.Asset, "EUR"), s.abroad.account(t, ledger.Asset, "USD")
	s.food, s.pay = s.private.account(t, ledger.Expense, ""), s.private.account(t, ledger.Income, "")
	return s
}

func (s several) both(from book, account string, to book, target, date, amount string) ledger.Input {
	in := movement(ledger.Sent, account, date, amount)
	in.OtherSpaceID, in.OtherAccountID = to.scope.SpaceID(), target
	return in
}

func (s several) report(t *testing.T, person, month string) together.Report {
	t.Helper()
	r, err := s.Report(t.Context(), person, month, "2026-02-10")
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func (s several) choose(t *testing.T, currency string, of ...book) {
	t.Helper()
	c := together.Choice{Currency: currency}
	for _, b := range of {
		c.Spaces = append(c.Spaces, b.scope.SpaceID())
	}
	if err := s.Save(t.Context(), "anna", c); err != nil {
		t.Fatal(err)
	}
}

func totalsText(m ledger.Totals) string {
	return strings.Join([]string{m.Currency, m.Income.Decimal(), m.Expenses.Decimal(), m.Net.Decimal(), m.Sent.Decimal(), m.Received.Decimal()}, " ")
}

// TestTogether compares the report with sums calculated by hand, which stand
// beside the transactions.
func TestTogether(t *testing.T) {
	t.Parallel()
	s := newSeveral(t)
	anna, home, abroad := s.private, s.shared, s.abroad
	groceries, food := home.account(t, ledger.Expense, ""), abroad.account(t, ledger.Expense, "")
	home.rate(t, "2026-01-01", "EUR", "0.95", "CHF")
	home.rate(t, "2026-02-01", "EUR", "0.90", "CHF")
	abroad.rate(t, "2026-01-10", "EUR", "0.97", "CHF")
	abroad.rate(t, "2026-01-10", "USD", "0.80", "EUR") // must not lead to francs

	anna.record(t, opening(s.bank, "2026-01-01", "1000"))
	anna.record(t, earn(s.bank, "2026-01-03", s.pay, "500"))
	anna.record(t, spend(s.bank, "2026-01-10", s.food, "40"))
	anna.record(t, movement(ledger.Sent, s.bank, "2026-01-20", "30")) // to somewhere unknown
	anna.record(t, s.both(anna, s.bank, home, s.joint, "2026-01-05", "200"))
	home.record(t, spend(s.joint, "2026-01-12", groceries, "25.50"))
	home.record(t, opening(s.euro, "2026-01-01", "100"))
	home.record(t, spend(s.euro, "2026-01-12", groceries, "10")) // 9.50
	home.record(t, s.both(home, s.euro, abroad, s.purse, "2026-01-25", "60"))
	abroad.record(t, opening(s.purse, "2026-01-10", "300"))
	abroad.record(t, spend(s.purse, "2026-01-15", food, "20")) // 19.40
	abroad.record(t, opening(s.dollars, "2026-01-10", "50"))
	abroad.record(t, spend(s.dollars, "2026-01-16", food, "5"))

	check := func(name string, r together.Report, worth, month string, complete bool, parts ...string) {
		t.Helper()
		if got := r.Worth.Decimal(); got != worth {
			t.Errorf("%s: worth %s, want %s", name, got, worth)
		}
		if got := totalsText(r.Month); got != month {
			t.Errorf("%s: month %s, want %s", name, got, month)
		}
		if r.Complete != complete || len(r.Parts) != len(parts) || len(r.Parts)+len(r.Excluded) != 3 {
			t.Fatalf("%s: %+v", name, r)
		}
		for i, p := range r.Parts {
			if got := p.Worth.Total.Decimal() + " | " + totalsText(p.Month.Totals); got != parts[i] {
				t.Errorf("%s, %s: %s, want %s", name, p.Space.Name, got, parts[i])
			}
		}
	}
	const (
		inPrivate = "1230.00 | CHF 500.00 40.00 460.00 30.00 0.00"
		inHome    = "201.50 | CHF 0.00 35.00 -35.00 0.00 0.00" // 174.50 and 30 EUR at 0.90
		inAbroad  = "329.80 | CHF 0.00 19.40 -19.40 0.00 0.00" // 340 EUR at 0.97
	)
	all := s.report(t, "anna", "2026-01")
	check("nothing chosen yet", all, "1761.30", "CHF 500.00 94.40 405.60 30.00 0.00", false, inPrivate, inHome, inAbroad)
	last := all.Parts[2]
	if len(last.Worth.Unconverted) != 1 || last.Worth.Unconverted[0] != amount(t, "45", "USD") ||
		len(last.Month.Unconverted) != 1 || totalsText(last.Month.Unconverted[0]) != "USD 0.00 5.00 -5.00 0.00 0.00" {
		t.Errorf("without a rate: %+v", last)
	}

	// Without the shared space, what went there and came from there is visible.
	s.choose(t, "CHF", anna, abroad)
	check("two spaces", s.report(t, "anna", "2026-01"), "1559.80", "CHF 500.00 59.40 440.60 230.00 58.20", false,
		"1230.00 | CHF 500.00 40.00 460.00 230.00 0.00", "329.80 | CHF 0.00 19.40 -19.40 0.00 58.20")
	s.choose(t, "CHF", anna, home)
	r := s.report(t, "anna", "2026-01")
	check("complete", r, "1431.50", "CHF 500.00 75.00 425.00 87.00 0.00", true, inPrivate, "201.50 | CHF 0.00 35.00 -35.00 57.00 0.00")
	if len(r.Excluded) != 1 || r.Excluded[0].Name != "Abroad" {
		t.Errorf("%+v", r.Excluded)
	}

	// In euros, the private space has no rate at all.
	s.choose(t, "EUR", anna, home)
	r = s.report(t, "anna", "2026-01")
	if r.Complete || r.Parts[0].Worth.Total.Sign() != 0 || len(r.Parts[0].Month.Unconverted) != 1 ||
		totalsText(r.Parts[0].Month.Unconverted[0]) != "CHF 500.00 40.00 460.00 30.00 0.00" {
		t.Errorf("%+v", r.Parts[0])
	}
	// Movements alone leave nothing without a rate.
	s.choose(t, "EUR", anna, home, abroad)
	anna.record(t, s.both(anna, s.bank, home, s.joint, "2026-02-02", "10"))
	if r = s.report(t, "anna", "2026-02"); len(r.Parts[0].Month.Unconverted) != 0 || totalsText(r.Month) != "EUR 0.00 0.00 0.00 0.00 0.00" {
		t.Errorf("%+v", r)
	}
}

// TestTogetherSides checks movements that do not cancel out.
func TestTogetherSides(t *testing.T) {
	t.Parallel()
	s := newSeveral(t)
	month := func(name, month, want string) {
		t.Helper()
		if got := totalsText(s.report(t, "anna", month).Month); got != want {
			t.Errorf("%s: %s, want %s", name, got, want)
		}
	}
	link := func(sentOn, sent, receivedOn, received string) (string, string) {
		t.Helper()
		a := s.private.record(t, movement(ledger.Sent, s.bank, sentOn, sent))
		b := s.shared.record(t, movement(ledger.Received, s.joint, receivedOn, received))
		if _, err := s.private.Connect(t.Context(), s.private.scope, uuid.New().String(), a.ID, a.Version, s.shared.scope.SpaceID(), b.ID, b.Version, true); err != nil {
			t.Fatal(err)
		}
		return a.ID, b.ID
	}
	link("2026-01-05", "100", "2026-01-07", "100")
	month("other days", "2026-01", "CHF 0.00 0.00 0.00 0.00 0.00")
	link("2026-01-05", "50", "2026-01-05", "49")
	month("other amounts", "2026-01", "CHF 0.00 0.00 0.00 50.00 49.00")
	id, _ := link("2026-03-31", "70", "2026-04-01", "70")
	month("sent at the end of the month", "2026-03", "CHF 0.00 0.00 0.00 70.00 0.00")
	month("received in the next", "2026-04", "CHF 0.00 0.00 0.00 0.00 70.00")
	s.private.correct(t, id, movement(ledger.Sent, s.bank, "2026-04-01", "70"))
	month("corrected", "2026-04", "CHF 0.00 0.00 0.00 0.00 0.00")
	h := s.private.get(t, id)
	if _, err := s.private.Disconnect(t.Context(), s.private.scope, uuid.New().String(), id, h.Version); err != nil {
		t.Fatal(err)
	}
	month("no longer linked", "2026-04", "CHF 0.00 0.00 0.00 70.00 70.00")
}

// TestTogetherAccess: a space is gone from the sums with the membership, for
// good, and nobody else learns of the choice.
func TestTogetherAccess(t *testing.T) {
	t.Parallel()
	s := newSeveral(t)
	spaces := space.NewService(s.store)
	s.shared.record(t, opening(s.joint, "2026-01-01", "700"))
	s.private.record(t, opening(s.bank, "2026-01-01", "5"))
	worth := func(person string) string { return s.report(t, person, "2026-01").Worth.Decimal() }
	ben := func(ids ...string) error {
		return s.Save(t.Context(), "ben", together.Choice{Currency: "CHF", Spaces: ids})
	}
	home := s.shared.scope.SpaceID()
	for name, c := range map[string]struct {
		err, want error
	}{
		"space of somebody else": {ben(home, s.private.scope.SpaceID()), space.ErrNotFound},
		"unknown space":          {ben("x"), space.ErrNotFound},
		"no space":               {ben(), together.ErrInvalid},
		"unknown currency":       {s.Save(t.Context(), "ben", together.Choice{Currency: "XXX", Spaces: []string{home}}), together.ErrInvalid},
	} {
		if !errors.Is(c.err, c.want) {
			t.Errorf("%s: %v", name, c.err)
		}
	}
	if got := worth("ben"); got != "700.00" || worth("anna") != "705.00" {
		t.Error("everybody sees their own spaces:", got, worth("anna"))
	}
	if err := ben(home, home); err != nil {
		t.Fatal(err)
	}
	if r := s.report(t, "anna", "2026-01"); len(r.Excluded) != 0 {
		t.Error("the choice of Ben counts for Anna")
	}
	var n int
	if err := s.store.db.QueryRow(`SELECT count(*) FROM audit_event WHERE action = 'together.changed' AND (space_id IS NOT NULL OR subject_id IS NOT NULL)`).Scan(&n); err != nil || n != 0 {
		t.Error("the audit log names a space:", n, err)
	}

	manage, err := spaces.Authorize(t.Context(), "anna", home, space.Manage)
	if err != nil {
		t.Fatal(err)
	}
	if err := spaces.RemoveMember(t.Context(), manage, "ben"); err != nil {
		t.Fatal(err)
	}
	gone := func(when string, excluded int) {
		t.Helper()
		r := s.report(t, "ben", "2026-01")
		if r.Worth.Sign() != 0 || len(r.Parts) != 0 || len(r.Excluded) != excluded {
			t.Errorf("%s: %+v", when, r)
		}
	}
	gone("removed", 1)
	letIn(t, spaces, manage, "ben", space.Viewer)
	gone("joined again", 2)
	if _, err := s.Report(t.Context(), "ben", "2026-13", "2026-02-10"); !errors.Is(err, ledger.ErrDate) {
		t.Error(err)
	}
}
