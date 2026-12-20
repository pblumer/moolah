package sqlite

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"uuid"

	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/recurring"
)

type repeater struct {
	book
	*recurring.Service
	s *Store
}

func newRepeater(t *testing.T) repeater {
	t.Helper()
	s, _, _ := newStore(t)
	b := newBook(t, s, "anna")
	return repeater{b, recurring.NewService(s, b.Service), s}
}

// unsorted adds the category for what has none, like the first import does.
func (r repeater) unsorted(t *testing.T) string {
	t.Helper()
	a := ledger.Account{ID: uuid.NewV7().String(), Type: ledger.Expense, Kind: ledger.Category, Details: ledger.Details{Name: "Not categorized"}, Version: 1, Uncategorized: true}
	if _, err := r.store.CreateAccount(t.Context(), r.scope, ledger.Operation{ID: a.ID}, a, nil); err != nil {
		t.Fatal(err)
	}
	return a.ID
}

// pay records an expense of a counterparty.
func (r repeater) pay(t *testing.T, account, date, counterparty, category, amount string) string {
	t.Helper()
	in := spend(account, date, category, amount)
	in.Labels = &ledger.LabelInput{Counterparty: counterparty}
	return r.record(t, in).ID
}

func (r repeater) overview(t *testing.T, today string) recurring.Overview {
	t.Helper()
	o, err := r.Overview(t.Context(), r.scope, ledger.Date(today))
	if err != nil {
		t.Fatal(err)
	}
	return o
}

// decide confirms or rejects a candidate.
func (r repeater) decide(t *testing.T, state recurring.State, s recurring.Series) {
	t.Helper()
	in, ids := asInput(state, s)
	if err := r.Add(t.Context(), r.scope, uuid.New().String(), in, ids); err != nil {
		t.Fatal(err)
	}
}

func asInput(state recurring.State, s recurring.Series) (in recurring.Input, ids []string) {
	for _, p := range s.Payments {
		ids = append(ids, p.TransactionID)
	}
	last := s.Last()
	return recurring.Input{State: state, Counterparty: last.Counterparty, CategoryID: last.CategoryID, Interval: s.Interval,
		Due: s.Due, Amount: last.Amount.Decimal(), Currency: last.Amount.Currency()}, ids
}

// describe is short: confirmed, rejected, candidates and due days.
func describe(o recurring.Overview) string {
	var out []string
	names := map[string]string{}
	for _, k := range o.Confirmed {
		names[k.ID] = k.Counterparty
		last := ""
		if k.Last != nil {
			last = " last " + k.Last.Amount.Decimal()
		}
		out = append(out, "+"+k.Counterparty+last)
	}
	for _, x := range o.Rejected {
		out = append(out, "-"+x.Counterparty)
	}
	for _, s := range o.Candidates {
		out = append(out, fmt.Sprintf("?%s/%d %s", s.Last().Counterparty, s.Interval, s.Last().Amount.Decimal()))
	}
	for _, d := range o.Due {
		out = append(out, names[d.RecurringID]+" "+string(d.Date))
	}
	return strings.Join(out, ", ")
}

func TestRecurring(t *testing.T) {
	t.Parallel()
	r := newRepeater(t)
	bank, home, fun := r.account(t, ledger.Asset, "CHF"), r.named(t, ledger.Expense, "Housing"), r.named(t, ledger.Expense, "Leisure")
	expect := func(today, want string) recurring.Overview {
		t.Helper()
		o := r.overview(t, today)
		if got := describe(o); got != want {
			t.Fatalf("%s: %s, want %s", today, got, want)
		}
		return o
	}
	var first string
	for _, month := range []string{"01", "02", "03"} {
		id := r.pay(t, bank, "2026-"+month+"-05", "Magazine", fun, "12")
		first = max(first, id)
		r.record(t, spend(bank, "2026-"+month+"-07", home, "77")) // nobody knows who got this
	}
	o := expect("2026-03-10", "?Magazine/1 12.00")

	// A rejected one does not come back, whatever changes afterwards.
	r.decide(t, recurring.Rejected, o.Candidates[0])
	expect("2026-03-10", "-Magazine")
	r.pay(t, bank, "2026-04-05", "Magazine", fun, "14")
	expect("2026-04-10", "-Magazine")
	if _, err := r.SetLabels(t.Context(), r.scope, uuid.New().String(), first, 1, ledger.LabelInput{Counterparty: "Publisher"}); err != nil {
		t.Fatal(err)
	}
	expect("2026-04-10", "-Magazine")
	for _, month := range []string{"04", "05", "06", "07"} {
		r.pay(t, bank, "2026-"+month+"-06", "PUBLISHER", fun, "15")
	}
	expect("2026-07-10", "-Magazine")

	// Until somebody forgets the decision.
	old := r.overview(t, "2026-07-10").Rejected[0]
	if err := r.Delete(t.Context(), r.scope, old.ID, old.Version+1); !errors.Is(err, ledger.ErrConflict) {
		t.Error(err)
	}
	if err := r.Delete(t.Context(), r.scope, old.ID, old.Version); err != nil {
		t.Fatal(err)
	}
	o = expect("2026-07-10", "?Publisher/1 15.00")
	r.decide(t, recurring.Confirmed, o.Candidates[0])
	expect("2026-07-10", "+Publisher last 15.00, Publisher 2026-08-06")
	expect("2026-08-01", "+Publisher last 15.00, Publisher 2026-08-06, Publisher 2026-09-06")

	// A new price shows up, and a payment that came early is not due any more.
	r.pay(t, bank, "2026-08-04", "Publisher", fun, "16")
	o = expect("2026-08-04", "+Publisher last 16.00, Publisher 2026-09-06")
	if o.Confirmed[0].Amount.Decimal() != "15.00" {
		t.Error("the amount of a person changed by itself")
	}
	changed, _ := asInput(recurring.Confirmed, recurring.Series{Schedule: o.Confirmed[0].Schedule, Payments: []recurring.Payment{*o.Confirmed[0].Last}})
	changed.Counterparty = "Evening news"
	if err := r.Change(t.Context(), r.scope, o.Confirmed[0].ID, 1, changed); err != nil {
		t.Fatal(err)
	}
	o = expect("2026-08-05", "+Evening news last 16.00, Evening news 2026-08-06, Evening news 2026-09-06")
	if k := o.Confirmed[0]; k.Version != 2 || k.Amount.Decimal() != "16.00" || k.ChangedBy != "anna" || len(k.Payments) == 0 {
		t.Errorf("%+v", k)
	}
	if err := r.Change(t.Context(), r.scope, o.Confirmed[0].ID, 1, changed); !errors.Is(err, ledger.ErrConflict) {
		t.Error(err)
	}
	if err := r.Delete(t.Context(), r.scope, uuid.New().String(), 1); !errors.Is(err, recurring.ErrNotFound) {
		t.Error(err)
	}
}

// TestRecurringPayments checks which transactions count, and when a missing
// payment means the end.
func TestRecurringPayments(t *testing.T) {
	t.Parallel()
	r := newRepeater(t)
	bank, card, home := r.account(t, ledger.Asset, "CHF"), r.account(t, ledger.Liability, "CHF"), r.named(t, ledger.Expense, "Housing")
	wages, unsorted := r.named(t, ledger.Income, "Salary"), r.unsorted(t)
	for _, month := range []string{"01", "02", "03"} {
		id := r.pay(t, bank, "2026-"+month+"-01", "Landlord", home, "1500")
		r.correct(t, id, spend(bank, "2026-"+month+"-02", home, "1600"))
		r.pay(t, bank, "2026-"+month+"-03", "Unknown", unsorted, "20")
		in := ledger.Input{Kind: ledger.Earning, Date: ledger.Date("2026-" + month + "-25"), AccountID: bank, Parts: []ledger.InputPart{{CategoryID: wages, Amount: "5000"}},
			Labels: &ledger.LabelInput{Counterparty: "Employer"}}
		r.record(t, in)
		deleted := r.pay(t, bank, "2026-"+month+"-04", "Mistake", home, "9")
		if _, err := r.book.Delete(t.Context(), r.scope, uuid.New().String(), deleted, deleted); err != nil {
			t.Fatal(err)
		}
		split := spend(bank, "2026-"+month+"-10", home, "100")
		split.Parts = append(split.Parts, ledger.InputPart{CategoryID: r.named(t, ledger.Expense, "Leisure"), Amount: "30"})
		split.Labels = &ledger.LabelInput{Counterparty: "Cable"}
		r.record(t, split)
	}
	want := "?Cable/1 100.00, ?Cable/1 30.00, ?Employer/1 5000.00, ?Landlord/1 1600.00"
	got := func(today string) string {
		// The two parts of a transaction have no order.
		return strings.Replace(describe(r.overview(t, today)), "?Cable/1 30.00, ?Cable/1 100.00", "?Cable/1 100.00, ?Cable/1 30.00", 1)
	}
	if text := got("2026-03-31"); text != want {
		t.Error(text)
	}
	// The statements of the bank are not there yet; the card does not matter.
	r.record(t, spend(card, "2026-06-20", home, "3"))
	if text := got("2026-06-30"); text != want {
		t.Error(text)
	}
	r.record(t, spend(bank, "2026-06-20", home, "3"))
	if text := got("2026-06-30"); text != "" {
		t.Error("ended:", text)
	}
	if text := got("2026-03-31"); text != want {
		t.Error("the future counts:", text)
	}
	// One part of a transaction can be rejected alone.
	o := r.overview(t, "2026-03-31")
	for _, s := range o.Candidates {
		if s.Last().Amount.Decimal() == "30.00" {
			r.decide(t, recurring.Rejected, s)
		}
	}
	if text := got("2026-03-31"); text != "-Cable, ?Cable/1 100.00, ?Employer/1 5000.00, ?Landlord/1 1600.00" {
		t.Error(text)
	}
	a, err := r.store.Account(t.Context(), r.scope, home)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.SetClosed(t.Context(), r.scope, home, a.Version, true, true); err != nil {
		t.Fatal(err)
	}
	if text := got("2026-03-31"); text != "-Cable, ?Employer/1 5000.00" {
		t.Error("archived category:", text)
	}
}

func TestRefusedRecurring(t *testing.T) {
	t.Parallel()
	r := newRepeater(t)
	bank, home := r.account(t, ledger.Asset, "CHF"), r.named(t, ledger.Expense, "Housing")
	unsorted := r.unsorted(t)
	paid := r.pay(t, bank, "2026-01-01", "Landlord", home, "1500")
	transfer := r.record(t, ledger.Input{Kind: ledger.Transfer, Date: "2026-01-01", AccountID: bank, ToAccountID: r.account(t, ledger.Asset, "CHF"), Amount: "5"}).ID
	stranger := newBook(t, r.s, "ben")
	foreign := stranger.record(t, spend(stranger.account(t, ledger.Asset, "CHF"), "2026-01-01", stranger.named(t, ledger.Expense, "Housing"), "5")).ID
	good := recurring.Input{State: recurring.Confirmed, Counterparty: "Landlord", CategoryID: home, Interval: 1, Due: "2026-01-31", Amount: "1500", Currency: "CHF"}
	for name, c := range map[string]struct {
		change   func(*recurring.Input)
		payments []string
		want     error
	}{
		"no state":            {func(in *recurring.Input) { in.State = "" }, nil, recurring.ErrInvalid},
		"rejected by hand":    {func(in *recurring.Input) { in.State = recurring.Rejected }, nil, recurring.ErrInvalid},
		"no counterparty":     {func(in *recurring.Input) { in.Counterparty = " " }, nil, recurring.ErrInvalid},
		"long counterparty":   {func(in *recurring.Input) { in.Counterparty = strings.Repeat("ü", 65) }, nil, recurring.ErrInvalid},
		"control characters":  {func(in *recurring.Input) { in.Counterparty = "a\nb" }, nil, recurring.ErrInvalid},
		"every four months":   {func(in *recurring.Input) { in.Interval = 4 }, nil, recurring.ErrInvalid},
		"no such day":         {func(in *recurring.Input) { in.Due = "2026-02-30" }, nil, ledger.ErrDate},
		"nothing":             {func(in *recurring.Input) { in.Amount = "0" }, nil, recurring.ErrInvalid},
		"negative":            {func(in *recurring.Input) { in.Amount = "-5" }, nil, recurring.ErrInvalid},
		"account":             {func(in *recurring.Input) { in.CategoryID = bank }, nil, ledger.ErrAccount},
		"without a category":  {func(in *recurring.Input) { in.CategoryID = unsorted }, nil, ledger.ErrAccount},
		"category of another": {func(in *recurring.Input) { in.CategoryID = stranger.named(t, ledger.Expense, "Housing") }, nil, ledger.ErrAccount},
		"payment of another":  {func(*recurring.Input) {}, []string{paid, foreign}, ledger.ErrNotFound},
		"transfer":            {func(*recurring.Input) {}, []string{transfer}, ledger.ErrNotFound},
		"too many payments": {func(*recurring.Input) {}, func() (ids []string) {
			for range 101 {
				ids = append(ids, uuid.New().String())
			}
			return ids
		}(), recurring.ErrInvalid},
	} {
		in := good
		c.change(&in)
		if err := r.Add(t.Context(), r.scope, uuid.New().String(), in, c.payments); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if o := r.overview(t, "2026-01-31"); !reflect.DeepEqual(o, recurring.Overview{}) {
		t.Errorf("something was stored: %+v", o)
	}

	// Two people decide at once, and one repeats the request.
	operations := []string{uuid.New().String(), uuid.New().String()}
	results := make([]error, 4)
	var wait sync.WaitGroup
	for i := range results {
		wait.Go(func() { results[i] = r.Add(t.Context(), r.scope, operations[i%2], good, []string{paid, paid}) })
	}
	wait.Wait()
	for i, err := range results {
		if (err == nil) != (results[i%2] == nil) || err != nil && !errors.Is(err, ledger.ErrConflict) {
			t.Error(i, err)
		}
	}
	if (results[0] == nil) == (results[1] == nil) {
		t.Error("both or none decided", results)
	}
	if got := describe(r.overview(t, "2026-01-31")); got != "+Landlord, Landlord 2026-01-31, Landlord 2026-02-28" {
		t.Error(got)
	}
}

func TestRecurringTriggers(t *testing.T) {
	t.Parallel()
	r := newRepeater(t)
	bank, home := r.account(t, ledger.Asset, "CHF"), r.named(t, ledger.Expense, "Housing")
	paid := r.pay(t, bank, "2026-01-01", "Landlord", home, "1500")
	if err := r.Add(t.Context(), r.scope, uuid.New().String(), recurring.Input{State: recurring.Confirmed, Counterparty: "Landlord", CategoryID: home,
		Interval: 1, Due: "2026-01-31", Amount: "1500", Currency: "CHF"}, []string{paid}); err != nil {
		t.Fatal(err)
	}
	transfer := r.record(t, ledger.Input{Kind: ledger.Transfer, Date: "2026-01-01", AccountID: bank, ToAccountID: r.account(t, ledger.Asset, "CHF"), Amount: "5"}).ID
	const columns = "INSERT INTO recurring (id, space_id, state, counterparty, category_id, months, due, minor, currency, scale, changed_by, changed_at) SELECT 'x', space_id, "
	for _, statement := range []string{
		columns + "state, counterparty, '" + bank + "', months, due, minor, currency, scale, changed_by, changed_at FROM recurring",
		columns + "state, counterparty, category_id, 4, due, minor, currency, scale, changed_by, changed_at FROM recurring",
		columns + "state, counterparty, category_id, months, '2026-02-30', minor, currency, scale, changed_by, changed_at FROM recurring",
		columns + "state, counterparty, category_id, months, due, 0, currency, scale, changed_by, changed_at FROM recurring",
		"UPDATE recurring SET category_id = '" + bank + "'",
		"UPDATE recurring SET id = 'x'",
		"UPDATE recurring_payment SET transaction_id = 'x'",
		"INSERT INTO recurring_payment SELECT space_id, '" + transfer + "', category_id, recurring_id FROM recurring_payment",
		"INSERT INTO recurring_payment SELECT * FROM recurring_payment",
		"DELETE FROM recurring",
	} {
		if _, err := r.s.db.ExecContext(t.Context(), statement); err == nil {
			t.Error("accepted:", statement)
		}
	}
}

// TestRecurringEnds checks closed accounts and counterparties that were removed.
func TestRecurringEnds(t *testing.T) {
	t.Parallel()
	r := newRepeater(t)
	bank, fun := r.account(t, ledger.Asset, "CHF"), r.named(t, ledger.Expense, "Leisure")
	for _, month := range []string{"01", "02", "03"} {
		r.pay(t, bank, "2026-"+month+"-05", "Gym", fun, "80")
		id := r.pay(t, bank, "2026-"+month+"-08", "Wrong", fun, "30")
		if _, err := r.SetLabels(t.Context(), r.scope, uuid.New().String(), id, 1, ledger.LabelInput{Note: "nobody"}); err != nil {
			t.Fatal(err)
		}
	}
	// A corrected payment counts once.
	for month, amount := range map[string]string{"01": "50", "02": "52", "03": "90"} {
		id := r.pay(t, bank, "2026-"+month+"-12", "Phone", fun, amount)
		if month == "03" {
			r.correct(t, id, spend(bank, "2026-03-12", fun, "51"))
		}
	}
	if got := describe(r.overview(t, "2026-06-30")); got != "?Gym/1 80.00, ?Phone/1 51.00" {
		t.Error(got)
	}
	// After half a year without anything new, waiting makes no sense.
	if got := describe(r.overview(t, "2026-12-31")); got != "" {
		t.Error("silent account:", got)
	}
	if _, err := r.SetClosed(t.Context(), r.scope, bank, 1, true, true); err != nil {
		t.Fatal(err)
	}
	if got := describe(r.overview(t, "2026-06-30")); got != "" {
		t.Error("closed account:", got)
	}
}
