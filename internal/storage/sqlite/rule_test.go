package sqlite

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/pblumer/moolah/internal/importer"
	"github.com/pblumer/moolah/internal/ledger"
)

// named is a mapping with a column for the counterparty.
func named() *importer.Profile {
	p := columns(false)
	p.BankReference, p.Counterparty = importer.Column{}, importer.Column{Title: "Reference"}
	return p
}

func (b book) rule(t *testing.T, in ledger.RuleInput) string {
	t.Helper()
	in.Enabled = true
	id, err := b.AddRule(t.Context(), b.scope, uuid.New().String(), in)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func (b book) categories(t *testing.T) func(id string) string {
	t.Helper()
	all, err := b.Accounts(t.Context(), b.scope)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]string{}
	for _, a := range all {
		names[a.ID] = a.Name
	}
	return func(id string) string { return names[id] }
}

func TestRules(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	b := newBook(t, s, "anna")
	bank, card := b.account(t, ledger.Asset, "CHF"), b.account(t, ledger.Liability, "CHF")
	food, travel, salary := b.named(t, ledger.Expense, "Groceries"), b.named(t, ledger.Expense, "Transport"), b.named(t, ledger.Income, "Salary")
	for name, c := range map[string]struct {
		rule ledger.RuleInput
		row  payment // with the counterparty last
		want bool
	}{
		"part of the name":        {ledger.RuleInput{Counterparty: "migros"}, payment{"2026-01-01", "-5", "x", "MIGROS M Zürich"}, true},
		"other case and umlauts":  {ledger.RuleInput{Counterparty: "ZÜRICH"}, payment{"2026-01-01", "-5", "x", "Migros zürich"}, true},
		"several spaces":          {ledger.RuleInput{Counterparty: "migros  m"}, payment{"2026-01-01", "-5", "x", "Migros   M"}, true},
		"wildcard":                {ledger.RuleInput{Counterparty: "mig*zürich"}, payment{"2026-01-01", "-5", "x", "Migros M Zürich"}, true},
		"wrong order":             {ledger.RuleInput{Counterparty: "zürich*mig"}, payment{"2026-01-01", "-5", "x", "Migros M Zürich"}, false},
		"pieces do not overlap":   {ledger.RuleInput{Counterparty: "aba*ba"}, payment{"2026-01-01", "-5", "x", "aba"}, false},
		"no regular expression":   {ledger.RuleInput{Counterparty: "m.gros"}, payment{"2026-01-01", "-5", "x", "Migros"}, false},
		"brackets are text":       {ledger.RuleInput{Counterparty: "(a"}, payment{"2026-01-01", "-5", "x", "Shop (A)"}, true},
		"text":                    {ledger.RuleInput{Text: "ticket"}, payment{"2026-01-01", "-5", "A Ticket to B", "SBB"}, true},
		"text in the name":        {ledger.RuleInput{Text: "sbb"}, payment{"2026-01-01", "-5", "Ticket", "SBB"}, true},
		"name is not in the text": {ledger.RuleInput{Counterparty: "ticket"}, payment{"2026-01-01", "-5", "Ticket", "SBB"}, false},
		"both needed":             {ledger.RuleInput{Counterparty: "sbb", Text: "refund"}, payment{"2026-01-01", "-5", "Ticket", "SBB"}, false},
		"lower limit":             {ledger.RuleInput{Min: "5", Currency: "CHF"}, payment{"2026-01-01", "-5", "x", ""}, true},
		"too small":               {ledger.RuleInput{Min: "5.01", Currency: "CHF"}, payment{"2026-01-01", "-5", "x", ""}, false},
		"upper limit":             {ledger.RuleInput{Max: "5", Currency: "CHF"}, payment{"2026-01-01", "-5", "x", ""}, true},
		"too large":               {ledger.RuleInput{Max: "4.99", Currency: "CHF"}, payment{"2026-01-01", "-5", "x", ""}, false},
		"other currency":          {ledger.RuleInput{Max: "9", Currency: "EUR"}, payment{"2026-01-01", "-5", "x", ""}, false},
		"account":                 {ledger.RuleInput{AccountID: bank}, payment{"2026-01-01", "-5", "x", ""}, true},
		"other account":           {ledger.RuleInput{AccountID: card}, payment{"2026-01-01", "-5", "x", ""}, false},
		"income":                  {ledger.RuleInput{Text: "x"}, payment{"2026-01-01", "5", "x", ""}, false},
	} {
		c.rule.CategoryID = food
		id := b.rule(t, c.rule)
		r := b.prepare(t, bank, file(c.row), named())
		row := r.Rows[0]
		if got := row.Suggestion != nil; got != c.want || got && (row.Suggestion.RuleID != id || !row.Suggestion.ByRule || row.Category() != food) {
			t.Errorf("%s: %+v", name, row.Suggestion)
		}
		if err := b.DeleteRule(t.Context(), b.scope, id, 1); err != nil {
			t.Fatal(err)
		}
	}

	// The first rule that fits counts, and the others are named.
	general := b.rule(t, ledger.RuleInput{Counterparty: "migros", CategoryID: food, SetCounterparty: "Migros", Tags: []string{"shop"}})
	special := b.rule(t, ledger.RuleInput{Counterparty: "migros", Text: "reisen", CategoryID: travel})
	pay := b.rule(t, ledger.RuleInput{Counterparty: "migros", CategoryID: salary})
	content := file(payment{"2026-02-01", "-20", "Einkauf", "MIGROS 123"}, payment{"2026-02-02", "-300", "Reisen Juni", "MIGROS 9"}, payment{"2026-02-03", "4000", "Lohn", "MIGROS AG"})
	r := b.prepare(t, bank, content, named())
	for i, want := range []struct {
		rule, category string
		others         []string
	}{{general, food, nil}, {special, travel, []string{general}}, {pay, salary, nil}} {
		got := r.Rows[i].Suggestion
		if got == nil || got.RuleID != want.rule || got.CategoryID != want.category || !slices.Equal(got.Others, want.others) {
			t.Errorf("row %d: %+v", i+1, got)
		}
	}
	if err := b.OrderRules(t.Context(), b.scope, []string{general, special, pay}); err != nil {
		t.Fatal(err)
	}
	old := r
	if r, _ = b.Import(t.Context(), b.scope, r.ID); r.Rows[1].Suggestion.RuleID != general || !slices.Equal(r.Rows[1].Suggestion.Others, []string{special}) {
		t.Errorf("%+v", r.Rows[1].Suggestion)
	}
	// What a person saw before is not booked differently.
	if _, err := b.BookImport(t.Context(), b.scope, uuid.New().String(), old.ID, old.Token, "en"); !errors.Is(err, ledger.ErrConflict) {
		t.Error("rules changed:", err)
	}
	for name, ids := range map[string][]string{"missing": {general, special}, "twice": {general, special, special}, "unknown": {general, special, "x"}} {
		if err := b.OrderRules(t.Context(), b.scope, ids); !errors.Is(err, ledger.ErrConflict) {
			t.Errorf("%s: %v", name, err)
		}
	}
	off := ledger.RuleInput{Counterparty: "migros", CategoryID: food, SetCounterparty: "Migros", Tags: []string{"shop"}}
	if err := b.ChangeRule(t.Context(), b.scope, general, 1, off); err != nil {
		t.Fatal(err)
	}
	if err := b.ChangeRule(t.Context(), b.scope, general, 1, off); !errors.Is(err, ledger.ErrConflict) {
		t.Error("old version:", err)
	}
	if r, _ = b.Import(t.Context(), b.scope, r.ID); r.Rows[0].Suggestion != nil || r.Rows[1].Suggestion.RuleID != special || len(r.Rows[1].Suggestion.Others) != 0 {
		t.Errorf("switched off: %+v", r.Rows[0].Suggestion)
	}
	off.Enabled = true
	if err := b.ChangeRule(t.Context(), b.scope, general, 2, off); err != nil {
		t.Fatal(err)
	}

	// A person decides against a rule, also for no category at all.
	r, _ = b.Import(t.Context(), b.scope, r.ID)
	r = b.choose(t, r, ledger.Choice{Number: 1, CategoryChosen: true}, ledger.Choice{Number: 2, CategoryID: travel})
	if r.Rows[0].Category() != "" || r.Rows[1].Category() != travel {
		t.Error(r.Rows[0].Category(), r.Rows[1].Category())
	}
	booked := b.commit(t, r)
	name := b.categories(t)
	var got []string
	for _, row := range booked.Rows {
		h, err := b.Transaction(t.Context(), b.scope, row.TransactionID)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, name(h.Parts[0].CategoryID)+"/"+h.Labels.Counterparty+"/"+strings.Join(h.Labels.Tags, ","))
	}
	if want := []string{"Not categorized/Migros/shop", "Transport/Migros/shop", "Salary/MIGROS AG/"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	// Later changes of rules leave the ledger alone.
	if err := b.DeleteRule(t.Context(), b.scope, pay, 1); err != nil {
		t.Fatal(err)
	}
	if h, err := b.Transaction(t.Context(), b.scope, booked.Rows[2].TransactionID); err != nil || len(h.Versions) != 1 || h.Parts[0].CategoryID != salary {
		t.Errorf("%+v %v", h, err)
	}
}

func TestRefusedRules(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	b, stranger := newBook(t, s, "anna"), newBook(t, s, "bea")
	food, bank := b.named(t, ledger.Expense, "Groceries"), b.account(t, ledger.Asset, "CHF")
	ok := ledger.RuleInput{Counterparty: "x", CategoryID: food}
	with := func(f func(*ledger.RuleInput)) ledger.RuleInput { in := ok; f(&in); return in }
	for name, in := range map[string]ledger.RuleInput{
		"no condition":           with(func(r *ledger.RuleInput) { r.Counterparty = " " }),
		"no result":              with(func(r *ledger.RuleInput) { r.CategoryID = "" }),
		"only wildcards":         with(func(r *ledger.RuleInput) { r.Text = "* *" }),
		"long pattern":           with(func(r *ledger.RuleInput) { r.Text = strings.Repeat("x", 101) }),
		"limits mixed up":        with(func(r *ledger.RuleInput) { r.Min, r.Max, r.Currency = "5", "4", "CHF" }),
		"negative limit":         with(func(r *ledger.RuleInput) { r.Min, r.Currency = "-5", "CHF" }),
		"limit, no currency":     with(func(r *ledger.RuleInput) { r.Min = "5" }),
		"category as account":    with(func(r *ledger.RuleInput) { r.AccountID = food }),
		"account as category":    with(func(r *ledger.RuleInput) { r.CategoryID = bank }),
		"category of a stranger": with(func(r *ledger.RuleInput) { r.CategoryID = stranger.named(t, ledger.Expense, "Groceries") }),
		"account of a stranger":  with(func(r *ledger.RuleInput) { r.AccountID = stranger.account(t, ledger.Asset, "CHF") }),
		"comma in a tag":         with(func(r *ledger.RuleInput) { r.Tags = []string{"a,b"} }),
	} {
		if _, err := b.AddRule(t.Context(), b.scope, uuid.New().String(), in); err == nil {
			t.Error(name)
		}
	}
	foreign := stranger.rule(t, ledger.RuleInput{Text: "x", SetCounterparty: "Y"})
	if err := b.ChangeRule(t.Context(), b.scope, foreign, 1, ok); !errors.Is(err, ledger.ErrNoRule) {
		t.Error(err)
	}
	if err := b.DeleteRule(t.Context(), b.scope, foreign, 1); !errors.Is(err, ledger.ErrNoRule) {
		t.Error(err)
	}
	op := uuid.New().String()
	first, err1 := b.AddRule(t.Context(), b.scope, op, ok)
	again, err2 := b.AddRule(t.Context(), b.scope, op, ok)
	if err := errors.Join(err1, err2); err != nil || first != again {
		t.Error(first, again, err)
	}
	for range 199 {
		b.rule(t, ok)
	}
	if _, err := b.AddRule(t.Context(), b.scope, uuid.New().String(), ok); !errors.Is(err, ledger.ErrRulesFull) {
		t.Error(err)
	}
	if got, err := stranger.Rules(t.Context(), stranger.scope); err != nil || len(got) != 1 {
		t.Error(got, err)
	}
}

func TestFrequentCategory(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	b, stranger := newBook(t, s, "anna"), newBook(t, s, "bea")
	bank, food, travel := b.account(t, ledger.Asset, "CHF"), b.named(t, ledger.Expense, "Groceries"), b.named(t, ledger.Expense, "Transport")
	spent := func(b book, account, category, counterparty string) ledger.History {
		in := spend(account, "2026-01-01", category, "1")
		in.Labels = &ledger.LabelInput{Counterparty: counterparty}
		return b.record(t, in)
	}
	other := stranger.account(t, ledger.Asset, "CHF")
	for range 5 {
		spent(stranger, other, stranger.named(t, ledger.Expense, "Transport"), "Coop")
	}
	look := func() *ledger.Suggestion {
		t.Helper()
		return b.prepare(t, bank, file(payment{"2026-03-01", "-9", "x", "COOP"}), named()).Rows[0].Suggestion
	}
	if got := look(); got != nil {
		t.Errorf("from another space: %+v", got)
	}
	spent(b, bank, food, "Coop")
	one := spent(b, bank, travel, "coop")
	if got := look(); got != nil {
		t.Errorf("equally often: %+v", got)
	}
	spent(b, bank, food, "Coop")
	if got := look(); got == nil || got.CategoryID != food || got.ByRule || got.RuleID != "" || got.Count != 2 || got.Total != 3 {
		t.Errorf("%+v", got)
	}
	// Only the current version and the last labels count.
	if _, err := b.Correct(t.Context(), b.scope, uuid.New().String(), one.ID, one.Transaction.Version, spend(bank, "2026-01-01", food, "1")); err != nil {
		t.Fatal(err)
	}
	if got := look(); got.Count != 3 || got.Total != 3 {
		t.Errorf("%+v", got)
	}
	if _, err := b.SetLabels(t.Context(), b.scope, uuid.New().String(), one.ID, 1, ledger.LabelInput{Counterparty: "Other"}); err != nil {
		t.Fatal(err)
	}
	if got := look(); got.Count != 2 || got.Total != 2 {
		t.Errorf("%+v", got)
	}

	// Nothing is booked because of it until a person accepts.
	r := b.prepare(t, bank, file(payment{"2026-03-01", "-9", "x", "COOP"}, payment{"2026-03-02", "-8", "x", "COOP"}, payment{"2026-03-03", "9", "x", "COOP"}), named())
	if r.Rows[0].Category() != "" || r.Rows[2].Suggestion != nil {
		t.Errorf("%+v", r.Rows[0])
	}
	r = b.choose(t, r, ledger.Choice{Number: 2, CategoryID: travel})
	if _, err := b.AcceptSuggestions(t.Context(), b.scope, r.ID, "old"); !errors.Is(err, ledger.ErrConflict) {
		t.Error(err)
	}
	r, err := b.AcceptSuggestions(t.Context(), b.scope, r.ID, r.Token)
	if err != nil || r.Rows[0].Category() != food || r.Rows[1].Category() != travel || r.Rows[2].Category() != "" {
		t.Errorf("%+v %v", r.Rows, err)
	}

	// A rule without a category corrects the name, under which it looks then.
	b.rule(t, ledger.RuleInput{Counterparty: "cp 12", SetCounterparty: "Coop"})
	got := b.prepare(t, bank, file(payment{"2026-04-01", "-9", "x", "CP 123"}), named()).Rows[0].Suggestion
	if got == nil || got.CategoryID != food || got.ByRule || got.RuleID == "" || got.Counterparty != "Coop" {
		t.Errorf("%+v", got)
	}
}

func TestInbox(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	b, stranger := newBook(t, s, "anna"), newBook(t, s, "bea")
	bank, food, travel, salary := b.account(t, ledger.Asset, "CHF"), b.named(t, ledger.Expense, "Groceries"), b.named(t, ledger.Expense, "Transport"), b.named(t, ledger.Income, "Salary")
	inbox := func() []ledger.InboxItem {
		t.Helper()
		items, next, err := b.Inbox(t.Context(), b.scope, nil)
		if err != nil || next != nil {
			t.Fatal(next, err)
		}
		return items
	}
	if got := inbox(); len(got) != 0 {
		t.Error(got)
	}
	b.commit(t, b.prepare(t, bank, file(payment{"2026-01-01", "-10", "Bread", "Shop"}, payment{"2026-01-02", "-20", "Train", "SBB"}, payment{"2026-01-03", "30", "Pay", "Boss"}), named()))
	rule := b.rule(t, ledger.RuleInput{Text: "train", CategoryID: travel})
	got := inbox()
	if len(got) != 3 || got[0].Suggestion != nil || got[1].Suggestion == nil || got[1].Suggestion.RuleID != rule || got[1].Suggestion.CategoryID != travel {
		t.Fatalf("%+v", got)
	}
	choice := func(i int, category string) ledger.Categorized {
		return ledger.Categorized{TransactionID: got[i].ID, Version: got[i].Version, CategoryID: category}
	}
	do := func(c ...ledger.Categorized) error {
		return b.Categorize(t.Context(), b.scope, uuid.New().String(), c)
	}
	var unsorted string
	if id := got[2].Parts[0].CategoryID; id != "" {
		unsorted = id
	}
	for name, c := range map[string]struct {
		choices []ledger.Categorized
		want    error
	}{
		"nothing":               {nil, ledger.ErrTransaction},
		"twice":                 {[]ledger.Categorized{choice(1, travel), choice(1, travel)}, ledger.ErrTransaction},
		"income for an expense": {[]ledger.Categorized{choice(1, travel), choice(2, salary)}, ledger.ErrTransaction},
		"no category":           {[]ledger.Categorized{choice(1, unsorted)}, ledger.ErrTransaction},
		"an account":            {[]ledger.Categorized{choice(1, bank)}, ledger.ErrAccount},
		"of a stranger":         {[]ledger.Categorized{choice(1, stranger.named(t, ledger.Expense, "Groceries"))}, ledger.ErrAccount},
		"old version":           {[]ledger.Categorized{choice(1, travel), {TransactionID: got[2].ID, Version: "x", CategoryID: food}}, ledger.ErrReversed},
	} {
		if err := do(c.choices...); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := stranger.Categorize(t.Context(), stranger.scope, uuid.New().String(), []ledger.Categorized{{TransactionID: got[1].ID, Version: got[1].Version,
		CategoryID: stranger.named(t, ledger.Expense, "Transport")}}); !errors.Is(err, ledger.ErrReversed) {
		t.Error("transaction of a stranger:", err)
	}
	if len(inbox()) != 3 {
		t.Fatal("half of a command")
	}
	op := uuid.New().String()
	for range 2 {
		if err := b.Categorize(t.Context(), b.scope, op, []ledger.Categorized{choice(1, travel), choice(2, food)}); err != nil {
			t.Fatal(err)
		}
	}
	// What a person chose stays, also if a rule says something else.
	if err := do(choice(2, travel)); !errors.Is(err, ledger.ErrReversed) {
		t.Error(err)
	}
	h, err := b.Transaction(t.Context(), b.scope, got[2].ID)
	if err != nil || len(h.Versions) != 2 || h.Parts[0].CategoryID != food || h.Labels.Counterparty != "Shop" || h.Date != "2026-01-01" {
		t.Errorf("%+v %v", h, err)
	}
	if err := do(ledger.Categorized{TransactionID: h.ID, Version: h.Transaction.Version, CategoryID: travel}); !errors.Is(err, ledger.ErrReversed) {
		t.Error("has a category already:", err)
	}
	if got := inbox(); len(got) != 1 || b.balance(t, bank) != "0.00" {
		t.Error(got, b.balance(t, bank))
	}

	// Splits: only the part without a category changes, and equal ones join.
	split := spend(bank, "2026-02-01", food, "5")
	split.Parts = append(split.Parts, ledger.InputPart{CategoryID: unsorted, Amount: "3"})
	for _, c := range []struct {
		category string
		want     int
	}{{travel, 2}, {food, 1}} {
		h := b.record(t, split)
		if err := do(ledger.Categorized{TransactionID: h.ID, Version: h.Transaction.Version, CategoryID: c.category}); err != nil {
			t.Fatal(err)
		}
		if h, err = b.Transaction(t.Context(), b.scope, h.ID); err != nil || len(h.Parts) != c.want || h.Amount.Decimal() != "8.00" {
			t.Errorf("%+v %v", h, err)
		}
	}
	// An expense with a refund must keep the category of the refund.
	refunded := b.record(t, spend(bank, "2026-03-01", unsorted, "5"))
	refund := spend(bank, "2026-03-02", unsorted, "1")
	refund.Kind, refund.Refunds = ledger.Refund, refunded.ID
	b.record(t, refund)
	if err := do(ledger.Categorized{TransactionID: refunded.ID, Version: refunded.Transaction.Version, CategoryID: food}); !errors.Is(err, ledger.ErrRefund) {
		t.Error(err)
	}
	if got := inbox(); len(got) != 2 {
		t.Error("refunds are listed:", got)
	}
	// Pages
	for i := range 60 {
		b.record(t, spend(bank, "2025-01-01", unsorted, fmt.Sprint(i+1)))
	}
	seen := map[string]bool{}
	var after *ledger.Cursor
	for {
		items, next, err := b.Inbox(t.Context(), b.scope, after)
		if err != nil {
			t.Fatal(err)
		}
		for _, i := range items {
			seen[i.ID] = true
		}
		if after = next; next == nil {
			break
		}
	}
	if len(seen) != 62 {
		t.Error(len(seen))
	}
}

// TestSuggestionQuality measures an invented year: a person imports a month,
// corrects what is wrong and continues. The shares only tell how the program
// behaves with these assumptions, nothing about real statements.
func TestSuggestionQuality(t *testing.T) {
	t.Parallel()
	withoutRace(t)
	s, _, _ := newStore(t)
	b := newBook(t, s, "anna")
	bank := b.account(t, ledger.Asset, "CHF")
	var ids []string
	for _, n := range []string{"Groceries", "Transport", "Leisure", "Household", "Health"} {
		a, err := b.CreateCategory(t.Context(), b.scope, uuid.New().String(), ledger.Expense, "Year "+n, "")
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, a.ID)
	}
	type shop struct {
		name  string
		share []int // of each category, in percent
		often int   // payments per month
		from  int   // first month
		many  bool  // another name with every payment
	}
	shops := []shop{
		{"Supermarket", []int{90, 0, 0, 10}, 8, 0, false}, {"Railway", []int{0, 100}, 5, 0, false}, {"Pharmacy", []int{0, 0, 0, 15, 85}, 2, 0, false},
		{"Online shop", []int{5, 0, 40, 45, 10}, 4, 0, false}, {"Cinema", []int{0, 0, 100}, 1, 0, false}, {"Garage", []int{0, 100}, 1, 3, false},
		{"Bakery", []int{100}, 4, 2, true}, {"Furniture", []int{0, 0, 0, 100}, 1, 5, false}, {"Dentist", []int{0, 0, 0, 0, 100}, 1, 8, false},
	}
	r := rand.New(rand.NewPCG(26, 6))
	measure := func(year int) (right, wrong, none int) {
		for month := range 12 {
			var rows []payment
			var truth []string
			for _, s := range shops {
				if month < s.from {
					continue
				}
				for range s.often {
					pick, category := r.IntN(100), 0
					for pick >= s.share[category] {
						pick -= s.share[category]
						category++
					}
					name := s.name
					if s.many {
						name = fmt.Sprintf("%s %04d Zurich", s.name, r.IntN(10000))
					}
					rows = append(rows, payment{time.Date(year, time.Month(month+1), 1+r.IntN(28), 0, 0, 0, 0, time.UTC).Format(time.DateOnly),
						fmt.Sprintf("-%d.%02d", 5+r.IntN(200), r.IntN(100)), "Card payment", name})
					truth = append(truth, ids[category])
				}
			}
			draft := b.prepare(t, bank, file(rows...), named())
			var choices []ledger.Choice
			for i, row := range draft.Rows {
				switch got := row.Suggestion; {
				case got == nil || got.CategoryID == "":
					none++
				case got.CategoryID == truth[i]:
					right++
				default:
					wrong++
				}
				choices = append(choices, ledger.Choice{Number: row.Number, CategoryID: truth[i]})
				if row.Action == "" {
					choices[i].Action = ledger.BookRow
				}
			}
			b.commit(t, b.choose(t, draft, choices...))
		}
		return right, wrong, none
	}
	report := func(what string, year int) (share float64) {
		right, wrong, none := measure(year)
		total := right + wrong + none
		t.Logf("%s: %d payments, %d%% right, %d%% wrong, %d%% without a suggestion", what, total, right*100/total, wrong*100/total, none*100/total)
		return float64(right) / float64(total)
	}
	without := report("statistics only", 2024)
	b.rule(t, ledger.RuleInput{Counterparty: "bakery * zurich", CategoryID: ids[0], SetCounterparty: "Bakery"})
	with := report("next year, with one rule", 2025)
	// Only a limit against mistakes in the program.
	if without < 0.5 || with < without {
		t.Error(without, with)
	}
}

// The database refuses what the program never does.
func TestRuleTriggers(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	b, stranger := newBook(t, s, "anna"), newBook(t, s, "bea")
	bank, food := b.account(t, ledger.Asset, "CHF"), b.named(t, ledger.Expense, "Groceries")
	id := b.rule(t, ledger.RuleInput{Text: "x", CategoryID: food})
	booked := b.commit(t, b.prepare(t, bank, file(payment{"2026-01-01", "-5", "x", "y"}), named()))
	for name, c := range map[string]struct {
		statement string
		args      []any
	}{
		"account as category":      {"UPDATE rule SET category_id = ? WHERE id = ?", []any{bank, id}},
		"category as account":      {"UPDATE rule SET account_id = ? WHERE id = ?", []any{food, id}},
		"category of a stranger":   {"UPDATE rule SET category_id = ? WHERE id = ?", []any{stranger.named(t, ledger.Expense, "Groceries"), id}},
		"other space":              {"UPDATE rule SET category_id = NULL, set_counterparty = 'x', space_id = ? WHERE id = ?", []any{stranger.scope.SpaceID(), id}},
		"no condition":             {"UPDATE rule SET text = '' WHERE id = ?", []any{id}},
		"no result":                {"UPDATE rule SET category_id = NULL WHERE id = ?", []any{id}},
		"decision after booking":   {"UPDATE statement_row SET category_chosen = 1 WHERE import_id = ?", []any{booked.ID}},
		"new, account as category": {"INSERT INTO rule SELECT 'n', space_id, position, enabled, counterparty, text, min_minor, max_minor, currency, scale, account_id, ?, set_counterparty, tags, version, changed_by, changed_at FROM rule WHERE id = ?", []any{bank, id}},
	} {
		if _, err := s.db.ExecContext(t.Context(), c.statement, c.args...); err == nil {
			t.Error(name)
		}
	}
}
