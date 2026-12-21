package sqlite

import (
	"errors"
	"reflect"
	"testing"
	"uuid"

	"github.com/pblumer/moolah/internal/budget"
	"github.com/pblumer/moolah/internal/goal"
	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/recurring"
	"github.com/pblumer/moolah/internal/space"
)

func (p planner) goals() *goal.Service {
	return goal.NewService(p.s, p.book.Service, p.forecasts(), recurring.NewService(p.s, p.book.Service), space.NewService(p.s))
}

// TestGoal assigns money without changing a balance, an expense or the net
// worth, and refuses or names money that counts twice.
func TestGoal(t *testing.T) {
	t.Parallel()
	p := newPlanner(t)
	giro, savings := p.account(t, ledger.Asset, "CHF"), p.account(t, ledger.Asset, "CHF")
	euro, card := p.account(t, ledger.Asset, "EUR"), p.account(t, ledger.Liability, "CHF")
	food := p.category(t, ledger.Expense, "Food G", "")
	for account, amount := range map[string]string{giro: "10400", savings: "5000", euro: "300"} {
		p.record(t, ledger.Input{Kind: ledger.OpeningBalance, Date: "2096-12-31", AccountID: account, Amount: amount})
	}
	p.record(t, spend(giro, "2097-06-02", food, "400"))
	year := []string{"400", "400", "400", "400", "400", "400", "400", "400", "400", "400", "400", "400"}
	p.adopt(t, p.save(t, p.start(t, "2097-06", ""), budget.LineInput{CategoryID: food, Amounts: year}))
	s, today := p.goals(), ledger.Date("2097-06-15")
	add := func(in goal.Input) (string, error) {
		in.Currency = "CHF"
		return s.Add(t.Context(), p.scope, uuid.New().String(), in)
	}
	worth := func() []any {
		w, err := p.Worth(t.Context(), p.scope, today)
		if err != nil {
			t.Fatal(err)
		}
		m, err := p.MonthIn(t.Context(), p.scope, "2097-06", "CHF")
		if err != nil {
			t.Fatal(err)
		}
		return []any{w, m}
	}
	before, worthBefore := p.dump(t), worth()

	car, err := add(goal.Input{Name: " Car ", Amount: "20000", Due: "2098-06-30", AccountID: savings})
	if err != nil {
		t.Fatal(err)
	}
	holiday, err := add(goal.Input{Name: "Holiday", Amount: "3000", Parts: []goal.PartInput{{AccountID: giro, Amount: "1000"}}})
	if err != nil {
		t.Fatal(err)
	}
	// Money that would count twice is refused.
	for name, in := range map[string]goal.Input{
		"whole twice":         {Name: "Twice", Amount: "1", AccountID: savings},
		"by hand from whole":  {Name: "Hand", Amount: "1", Parts: []goal.PartInput{{AccountID: savings, Amount: "1"}}},
		"whole from assigned": {Name: "Whole", Amount: "1", AccountID: giro},
	} {
		if _, err := add(in); !errors.Is(err, goal.ErrTaken) {
			t.Error(name, err)
		}
	}
	for name, in := range map[string]goal.Input{
		"other currency": {Name: "Euro", Amount: "1", AccountID: euro},
		"a card":         {Name: "Card", Amount: "1", AccountID: card},
		"a category":     {Name: "Food", Amount: "1", AccountID: food},
		"same account":   {Name: "Same", Amount: "1", Parts: []goal.PartInput{{AccountID: giro, Amount: "1"}, {AccountID: giro, Amount: "2"}}},
	} {
		if _, err := add(in); !errors.Is(err, ledger.ErrAccount) {
			t.Error(name, err)
		}
	}
	for name, in := range map[string]goal.Input{
		"no name":   {Name: " ", Amount: "1"},
		"zero":      {Name: "Zero", Amount: "0"},
		"both":      {Name: "Both", Amount: "1", AccountID: savings, Parts: []goal.PartInput{{AccountID: giro, Amount: "1"}}},
		"zero part": {Name: "Part", Amount: "1", Parts: []goal.PartInput{{AccountID: giro, Amount: "0"}}},
	} {
		if _, err := add(in); !errors.Is(err, goal.ErrInvalid) {
			t.Error(name, err)
		}
	}
	// More assigned than the account has is named.
	bike, err := add(goal.Input{Name: "Bike", Amount: "1000", Due: "2097-09-01", Parts: []goal.PartInput{{AccountID: giro, Amount: "9500"}}})
	if err != nil {
		t.Fatal(err)
	}

	o, err := s.List(t.Context(), p.scope, today)
	if err != nil {
		t.Fatal(err)
	}
	if len(o.Goals) != 3 || o.Goals[0].Name != "Bike" || o.Goals[1].Name != "Car" {
		t.Fatalf("%+v", o.Goals)
	}
	b, c, h := o.Goals[0], o.Goals[1], o.Goals[2]
	if c.Saved.Decimal() != "5000.00" || c.Missing.Decimal() != "15000.00" || c.Months != 12 || c.PerMonth.Decimal() != "1250.00" {
		t.Errorf("car %+v", c)
	}
	if h.Saved.Decimal() != "1000.00" || h.Missing.Decimal() != "2000.00" || h.PerMonth != nil {
		t.Errorf("holiday %+v", h)
	}
	if b.Saved.Decimal() != "9500.00" || b.Missing.Decimal() != "0.00" || b.Months != 3 || b.PerMonth.Decimal() != "0.00" {
		t.Errorf("bike %+v", b)
	}
	if len(o.Over) != 1 || o.Over[0].AccountID != giro || o.Over[0].Assigned.Decimal() != "10500.00" || o.Over[0].Balance.Decimal() != "10000.00" {
		t.Errorf("over %+v", o.Over)
	}
	if o.Money.Decimal() != "15000.00" || len(o.LeftOut) != 1 || o.LeftOut[0] != euro || o.Assigned.Decimal() != "15500.00" ||
		o.Reserved.Decimal() != "0.00" || o.Free.Decimal() != "-500.00" || o.PerMonth.Decimal() != "1250.00" {
		t.Errorf("overview %+v", o)
	}
	if o.Left == nil || o.Left.Decimal() != "-400.00" || o.Estimate != "planned" { // what the budget leaves
		t.Errorf("left %v %s", o.Left, o.Estimate)
	}

	// Rounded up, so that the months reach the goal.
	if err := s.Change(t.Context(), p.scope, bike, 1, goal.Input{Name: "Bike", Amount: "10500", Currency: "CHF", Due: "2097-09-01",
		Parts: []goal.PartInput{{AccountID: giro, Amount: "9499.99"}}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Change(t.Context(), p.scope, bike, 1, goal.Input{Name: "Bike", Amount: "1", Currency: "CHF"}); !errors.Is(err, ledger.ErrConflict) {
		t.Error("an old version:", err)
	}
	if o, err = s.List(t.Context(), p.scope, today); err != nil || o.Goals[0].PerMonth.Decimal() != "333.34" {
		t.Error(err, o.Goals[0].PerMonth)
	}
	if err := s.Change(t.Context(), p.scope, holiday, 1, goal.Input{Name: "Holiday", Amount: "3000", Currency: "CHF", AccountID: giro}); !errors.Is(err, goal.ErrTaken) {
		t.Error("whole while the bike has a part:", err)
	}
	if err := s.Delete(t.Context(), p.scope, bike, 2); err != nil {
		t.Fatal(err)
	}
	if err := s.Change(t.Context(), p.scope, holiday, 1, goal.Input{Name: "Holiday", Amount: "3000", Currency: "CHF", AccountID: giro}); err != nil {
		t.Error("whole once the bike is gone:", err)
	}
	if err := s.Delete(t.Context(), p.scope, bike, 2); !errors.Is(err, goal.ErrNotFound) {
		t.Error("twice:", err)
	}

	// Who may do what.
	other := newPlanner(t)
	if err := other.goals().Delete(t.Context(), other.scope, car, 1); !errors.Is(err, goal.ErrNotFound) {
		t.Error("another space:", err)
	}
	if o, err := other.goals().List(t.Context(), other.scope, today); err != nil || len(o.Goals) != 0 {
		t.Error("another space sees", o.Goals, err)
	}
	viewer := p.as(t, space.Viewer)
	if o, err := s.List(t.Context(), viewer, today); err != nil || len(o.Goals) != 2 {
		t.Error("a viewer sees:", err)
	}
	if _, err := s.Add(t.Context(), viewer, uuid.New().String(), goal.Input{Name: "V", Amount: "1", Currency: "CHF"}); !errors.Is(err, space.ErrForbidden) {
		t.Error("a viewer adds:", err)
	}
	if err := s.Delete(t.Context(), p.as(t, space.Reviewer), car, 1); !errors.Is(err, space.ErrForbidden) {
		t.Error("a reviewer deletes:", err)
	}

	if after := p.dump(t); after != before {
		t.Error("a goal changed the ledger")
	}
	if w := worth(); !reflect.DeepEqual(w, worthBefore) {
		t.Errorf("net worth or expenses changed: %s, before %s", w, worthBefore)
	}
	var audited int
	if err := p.s.db.QueryRow("SELECT count(*) FROM audit_event WHERE action LIKE 'goal.%'").Scan(&audited); err != nil || audited != 6 {
		t.Error("audited", audited, err)
	}
}
