package sqlite

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"uuid"

	"github.com/pblumer/moolah/internal/budget"
	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/recurring"
)

// TestProposals compares the program with values that testdata/proposal.py
// calculated.
func TestProposals(t *testing.T) {
	t.Parallel()
	content, err := os.ReadFile("testdata/proposal.json")
	if err != nil {
		t.Fatal(err)
	}
	type line struct {
		Amounts          []string
		Rest, Average    string
		LeftOut          string `json:"left_out"`
		Season, Seasonal bool
		Trend            []string
	}
	var want struct {
		Today, First, Rate string
		Repeats            []struct {
			Party, Category, Due, Amount string
			Interval                     int
		}
		History []struct {
			Date, Kind, Category, Amount, Account, Party string
			Refunds                                      *int
		}
		Scenarios []struct {
			Name, From, Gap string
			LeftOut         bool `json:"left_out"`
			Season, Months  []string
			Lines           map[string]line
			OneOffs         []struct {
				Transaction int
				Amount      string
				LeftOut     bool `json:"left_out"`
			} `json:"one_offs"`
		}
	}
	if err := json.Unmarshal(content, &want); err != nil {
		t.Fatal(err)
	}
	for _, c := range want.Scenarios {
		t.Run(c.Name, func(t *testing.T) {
			t.Parallel()
			p := newPlanner(t)
			accounts := map[string]string{"giro": p.account(t, ledger.Asset, "CHF"), "euro": p.account(t, ledger.Asset, "EUR"), "savings": p.account(t, ledger.Asset, "CHF")}
			for _, id := range accounts {
				p.record(t, ledger.Input{Kind: ledger.OpeningBalance, Date: ledger.Date(c.From + "-01"), AccountID: id, Amount: "1000"})
			}
			p.rate(t, "2020-01-01", "EUR", want.Rate, "CHF")
			categories, names := map[string]string{}, map[string]string{}
			for _, one := range [][3]string{{"Rent"}, {"Food"}, {"Market", "Food"}, {"Presents"}, {"Holidays"}, {"Phone"}, {"Insurance"}, {"Furniture"},
				{"Wages", "", "income"}, {"Interest", "", "income"}} {
				kind := ledger.Expense
				if one[2] != "" {
					kind = ledger.Income
				}
				categories[one[0]] = p.category(t, kind, one[0]+" P", categories[one[1]])
				names[categories[one[0]]] = one[0]
			}
			ids, numbers := map[int]string{}, map[string]int{}
			for i, one := range want.History {
				if one.Date < c.From || c.Gap != "" && strings.HasPrefix(one.Date, c.Gap) {
					continue
				}
				in := spend(accounts[one.Account], one.Date, categories[one.Category], one.Amount)
				if in.Kind = ledger.EntryKind(one.Kind); one.Refunds != nil {
					if in.Refunds = ids[*one.Refunds]; in.Refunds == "" {
						t.Fatal("the expense is missing")
					}
				} else if one.Party != "" {
					in.Labels = &ledger.LabelInput{Counterparty: one.Party}
				}
				ids[i] = p.record(t, in).ID
				numbers[ids[i]] = i
			}
			payments := recurring.NewService(p.s, p.book.Service)
			for _, r := range want.Repeats {
				if err := payments.Add(t.Context(), p.scope, uuid.New().String(), recurring.Input{State: recurring.Confirmed, Counterparty: r.Party,
					CategoryID: categories[r.Category], Interval: r.Interval, Due: ledger.Date(r.Due), Amount: r.Amount, Currency: "CHF"}, nil); err != nil {
					t.Fatal(err)
				}
			}

			in := budget.Settings{Today: ledger.Date(want.Today), First: want.First}
			if c.LeftOut {
				for _, o := range c.OneOffs {
					if o.LeftOut {
						in.LeftOut = append(in.LeftOut, ids[o.Transaction])
					}
				}
			}
			for _, name := range c.Season {
				in.Season = append(in.Season, categories[name])
			}
			got, err := p.Propose(t.Context(), p.scope, in)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got.Settings.Months, c.Months) {
				t.Errorf("months %v, want %v", got.Settings.Months, c.Months)
			}
			lines := map[string]line{}
			for _, l := range got.Lines {
				one := line{l.Amounts, l.Rest, l.Average, l.LeftOut, l.Season, l.Seasonal, nil}
				if l.Trend != nil {
					one.Trend = []string{l.Trend.Before, l.Trend.Recent}
				}
				lines[names[l.CategoryID]] = one
			}
			for name, l := range c.Lines {
				if !reflect.DeepEqual(lines[name], l) {
					t.Errorf("%s: %+v\nwant %+v", name, lines[name], l)
				}
			}
			if len(lines) != len(c.Lines) {
				t.Errorf("%d lines, want %d", len(lines), len(c.Lines))
			}
			var oneOffs, wanted []string
			for _, o := range got.OneOffs {
				oneOffs = append(oneOffs, fmt.Sprint(numbers[o.TransactionID], o.Amount, o.LeftOut))
			}
			for _, o := range c.OneOffs {
				wanted = append(wanted, fmt.Sprint(o.Transaction, o.Amount, o.LeftOut))
			}
			if !slices.Equal(oneOffs, wanted) {
				t.Errorf("one-off expenses %v, want %v", oneOffs, wanted)
			}

			// The same input gives the same result, and the draft has it.
			first, err := got.Fingerprint()
			if err != nil {
				t.Fatal(err)
			}
			again, err := p.Propose(t.Context(), p.scope, in)
			if err != nil {
				t.Fatal(err)
			}
			if second, err := again.Fingerprint(); err != nil || second != first {
				t.Error("another result:", err)
			}
			draft, err := p.StartProposed(t.Context(), p.scope, uuid.New().String(), in, first, budget.Version{})
			if len(c.Months) == 0 {
				if !errors.Is(err, budget.ErrHistory) {
					t.Error(err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(*draft.Proposal, got) {
				t.Errorf("kept %+v\nwant %+v", *draft.Proposal, got)
			}
			if len(draft.Lines) != len(c.Lines) {
				t.Error(len(draft.Lines), "lines in the draft")
			}
			for _, l := range draft.Lines {
				for i, a := range l.Amounts {
					if a.Decimal() != c.Lines[names[l.CategoryID]].Amounts[i] {
						t.Errorf("%s in month %d: %s", names[l.CategoryID], i+1, a)
					}
				}
			}
		})
	}
}

func (p planner) propose(t *testing.T, in budget.Settings) budget.Proposal {
	t.Helper()
	out, err := p.Propose(t.Context(), p.scope, in)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// months shows which are used (+), complete (c) or have something (r).
func monthsOf(p budget.Proposal) string {
	var out []string
	for _, m := range p.Months {
		if !m.Recorded && len(out) == 0 {
			continue // before everything
		}
		text := m.Month[2:]
		for _, f := range []struct {
			is   bool
			sign string
		}{{m.Recorded, "r"}, {m.Complete, "c"}, {m.Used, "+"}} {
			if f.is {
				text += f.sign
			}
		}
		out = append(out, text+strings.Repeat("!", len(m.Missing)))
	}
	return strings.Join(out, " ")
}

func lines(p budget.Proposal, names map[string]string) string {
	var out []string
	for _, l := range p.Lines {
		out = append(out, names[l.CategoryID]+string(l.Movement)+" "+l.Monthly)
	}
	for _, s := range p.Skipped {
		out = append(out, "-"+names[s.CategoryID]+" "+s.Reason+" "+s.Amount)
	}
	for _, u := range p.Unconverted {
		out = append(out, fmt.Sprint("?", u.Currency, u.Count))
	}
	return strings.Join(out, ", ")
}

// TestProposalMonths checks when a month counts as complete.
func TestProposalMonths(t *testing.T) {
	t.Parallel()
	p := newPlanner(t)
	giro, card := p.account(t, ledger.Asset, "CHF"), p.account(t, ledger.Liability, "CHF")
	food := p.category(t, ledger.Expense, "Eating", "")
	buy := func(account string, dates ...string) {
		t.Helper()
		for _, d := range dates {
			p.record(t, spend(account, d, food, "30"))
		}
	}
	in := budget.Settings{Today: "2026-01-15", First: "2026-02"}
	buy(giro, "2025-06-05", "2025-07-01", "2025-08-31", "2025-10-02", "2025-11-03", "2025-12-04")
	// June has nothing before its first day, September has nothing at all, and
	// nothing shows that December goes on.
	if got, want := monthsOf(p.propose(t, in)), "25-06r! 25-07rc+ 25-08rc+ 25-09! 25-10rc+ 25-11rc+ 25-12r!"; got != want {
		t.Errorf("%s, want %s", got, want)
	}
	buy(giro, "2026-01-02")
	if got, want := monthsOf(p.propose(t, in)), "25-06r! 25-07rc+ 25-08rc+ 25-09! 25-10rc+ 25-11rc+ 25-12rc+"; got != want {
		t.Errorf("%s, want %s", got, want)
	}

	// A person can add a month with records, but not one without.
	in.Months = []string{"2025-06", "2025-07"}
	if got := p.propose(t, in); !slices.Equal(got.Settings.Months, in.Months) || got.Lines[0].Average != "30.00" {
		t.Error(got.Settings.Months, got.Lines)
	}
	for _, months := range [][]string{{"2025-09"}, {"2025-05"}, {"2026-01"}, {"2024-01"}, {"x"}} {
		in.Months = months
		if _, err := p.Propose(t.Context(), p.scope, in); !errors.Is(err, budget.ErrSettings) {
			t.Error(months, err)
		}
	}
	in.Months = nil

	// The card starts in November; until then nobody knows what it had.
	buy(card, "2025-11-01", "2025-12-05", "2026-01-03")
	got := p.propose(t, in)
	if monthsOf(got) != "25-06r!! 25-07r! 25-08r! 25-09!! 25-10r! 25-11rc+ 25-12rc+" || got.Lines[0].Rest != "120.00" {
		t.Error(monthsOf(got), got.Lines)
	}
	in.Accounts = []string{giro}
	if got := p.propose(t, in); len(got.Settings.Months) != 5 || got.Lines[0].Rest != "150.00" || got.Accounts[1].Used {
		t.Error(monthsOf(got), got.Lines)
	}
	in.Accounts = []string{giro, "x"}
	if _, err := p.Propose(t.Context(), p.scope, in); !errors.Is(err, budget.ErrSettings) {
		t.Error(err)
	}

	// What was deleted does not count as a record.
	in.Accounts = []string{giro}
	h := p.record(t, spend(giro, "2025-09-09", food, "1"))
	if got := p.propose(t, in); len(got.Settings.Months) != 6 {
		t.Error(monthsOf(got))
	}
	if _, err := p.Reverse(t.Context(), p.scope, uuid.New().String(), h.ID); err != nil {
		t.Fatal(err)
	}
	if got := p.propose(t, in); len(got.Settings.Months) != 5 {
		t.Error("deleted:", monthsOf(got))
	}

	// After closing an account, its silence is no gap.
	old := p.account(t, ledger.Asset, "CHF")
	buy(old, "2025-06-30", "2025-07-08", "2025-08-08")
	in.Accounts = []string{giro, old}
	if got := monthsOf(p.propose(t, in)); got != "25-06r!! 25-07rc+ 25-08r! 25-09!! 25-10r! 25-11r! 25-12r!" {
		t.Error(got)
	}
	if _, err := p.SetClosed(t.Context(), p.scope, old, 1, true, true); err != nil {
		t.Fatal(err)
	}
	if got := monthsOf(p.propose(t, in)); got != "25-06r!! 25-07rc+ 25-08r! 25-09! 25-10rc+ 25-11rc+ 25-12rc+" {
		t.Error("closed:", got)
	}
}

// TestProposalStatements uses periods that files state, also for months
// without payments.
func TestProposalStatements(t *testing.T) {
	t.Parallel()
	p := newPlanner(t)
	giro, food := p.account(t, ledger.Asset, "CHF"), p.category(t, ledger.Expense, "Eating", "")
	for _, d := range []string{"2025-08-05", "2025-10-05"} {
		p.record(t, spend(giro, d, food, "30"))
	}
	in := budget.Settings{Today: "2025-12-15", First: "2026-01"}
	if got := monthsOf(p.propose(t, in)); got != "25-08r! 25-09! 25-10r! 25-11!" {
		t.Error(got)
	}
	insert := func(id, state, statements string) {
		t.Helper()
		if _, err := p.s.db.Exec(`INSERT INTO statement_import (id, space_id, account_id, format, source, mapping, fingerprint, part, unique_references, account_ending, statements, created_by, created_at)
			VALUES (?, ?, ?, 'csv', 'x', '{}', zeroblob(32), 1, 0, '', ?, 'anna', 'x')`, id, p.scope.SpaceID(), giro, statements); err != nil {
			t.Fatal(err)
		}
		if state == "booked" {
			if _, err := p.s.db.Exec("UPDATE statement_import SET state = 'booked', booked_by = 'anna', booked_at = 'x' WHERE id = ?", id); err != nil {
				t.Fatal(err)
			}
		}
	}
	insert("draft", "draft", `[{"from":"2025-01-01","to":"2025-12-31"}]`)
	if got := p.propose(t, in); len(got.Settings.Months) != 0 || len(got.Lines) != 0 {
		t.Error("a draft is no record:", monthsOf(got))
	}
	// Two statements without a gap, the second with the days of its balances
	insert("a", "booked", `[{"from":"2025-08-01","to":"2025-09-14"},{"opening":{"date":"2025-09-15","amount":"1"},"closing":{"date":"2025-10-31","amount":"1"}},{"from":"2025-11-02","to":"2025-11-30"}]`)
	got := p.propose(t, in)
	// The statements show that September had no payments. November misses a day.
	if monthsOf(got) != "25-08rc+ 25-09rc+ 25-10rc+ 25-11!" || got.Lines[0].Average != "20.00" {
		t.Error(monthsOf(got), got.Lines)
	}
}

// TestProposalCategories checks what can have a line.
func TestProposalCategories(t *testing.T) {
	t.Parallel()
	p := newPlanner(t)
	giro, euro, savings := p.account(t, ledger.Asset, "CHF"), p.account(t, ledger.Asset, "EUR"), p.account(t, ledger.Asset, "CHF")
	home := p.category(t, ledger.Expense, "House", "")
	rent, power := p.category(t, ledger.Expense, "Rent H", home), p.category(t, ledger.Expense, "Power H", home)
	old, odd := p.category(t, ledger.Expense, "Old", ""), p.category(t, ledger.Expense, "Odd", "")
	wages := p.category(t, ledger.Income, "Wages A", "")
	unsorted := repeater{book: p.book}.unsorted(t)
	names := map[string]string{home: "home", rent: "rent", power: "power", old: "old", odd: "odd", wages: "wages", unsorted: "unsorted"}
	in := budget.Settings{Today: "2026-01-15", First: "2026-02"}
	for _, a := range []string{giro, euro} {
		p.record(t, ledger.Input{Kind: ledger.OpeningBalance, Date: "2025-11-01", AccountID: a, Amount: "10"})
	}
	for _, m := range []string{"2025-11", "2025-12", "2026-01"} {
		for category, amount := range map[string]string{rent: "1500", power: "80", old: "40", unsorted: "25"} {
			p.record(t, spend(giro, m+"-10", category, amount))
		}
		p.record(t, spend(euro, m+"-10", power, "20"))
		p.record(t, ledger.Input{Kind: ledger.Earning, Date: ledger.Date(m + "-25"), AccountID: giro, Parts: []ledger.InputPart{{CategoryID: wages, Amount: "5004.95"}}})
		p.record(t, ledger.Input{Kind: ledger.Sent, Date: ledger.Date(m + "-26"), AccountID: giro, Amount: "300"})
		p.record(t, ledger.Input{Kind: ledger.Received, Date: ledger.Date(m + "-27"), AccountID: giro, Amount: "96"})
		p.record(t, ledger.Input{Kind: ledger.Transfer, Date: ledger.Date(m + "-28"), AccountID: giro, ToAccountID: savings, Amount: "700"})
	}
	bought := p.record(t, spend(giro, "2025-10-20", odd, "90"))
	p.record(t, ledger.Input{Kind: ledger.Refund, Date: "2025-12-20", AccountID: giro, Refunds: bought.ID, Parts: []ledger.InputPart{{CategoryID: odd, Amount: "90"}}})
	closed := func(id string) {
		t.Helper()
		if _, err := p.SetClosed(t.Context(), p.scope, id, 1, true, true); err != nil {
			t.Fatal(err)
		}
	}
	check := func(want string) {
		t.Helper()
		got := p.propose(t, in)
		parts := strings.Split(lines(got, names), ", ")
		slices.Sort(parts)
		if text := strings.Join(parts, ", "); text != want {
			t.Errorf("%s\nwant %s", text, want)
		}
		if len(got.Settings.Months) != 2 || slices.Contains(got.Settings.Accounts, savings) {
			t.Error(monthsOf(got), got.Settings.Accounts)
		}
	}
	check("-odd negative -90.00, -unsorted uncategorized 50.00, ?EUR2, old 40.00, power 80.00, received 100.00, rent 1500.00, sent 300.00, wages 5000.00")
	p.rate(t, "2025-01-01", "EUR", "1", "CHF")
	closed(old)
	check("-odd negative -90.00, -old closed 80.00, -unsorted uncategorized 50.00, power 100.00, received 100.00, rent 1500.00, sent 300.00, wages 5000.00")
	// The main category stands in for an archived subcategory, so the other
	// subcategory is in its line, too.
	closed(power)
	check("-odd negative -90.00, -old closed 80.00, -unsorted uncategorized 50.00, home 1600.00, received 100.00, sent 300.00, wages 5000.00")
	fingerprint, err := p.propose(t, in).Fingerprint()
	if err != nil {
		t.Fatal(err)
	}
	draft, err := p.StartProposed(t.Context(), p.scope, uuid.New().String(), in, fingerprint, budget.Version{})
	if err != nil {
		t.Fatal(err)
	}
	p.adopt(t, draft) // nothing in it is archived
}

// TestProposalRepeats uses days far ahead, because a payment only replaces the
// amount of an older decision.
func TestProposalRepeats(t *testing.T) {
	t.Parallel()
	p := newPlanner(t)
	giro, home := p.account(t, ledger.Asset, "CHF"), p.category(t, ledger.Expense, "House", "")
	r := repeater{book: p.book, Service: recurring.NewService(p.s, p.book.Service), s: p.s}
	for _, m := range []string{"2097-09", "2097-10", "2097-11", "2097-12"} {
		r.pay(t, giro, m+"-01", "Landlord", home, "1500")
		r.pay(t, giro, m+"-15", "Shop", home, "41")
	}
	in := budget.Settings{Today: "2098-01-15", First: "2098-02"}
	got := p.propose(t, in)
	if got.Undecided != 2 || len(got.Lines) != 1 || got.Lines[0].Monthly != "1540.00" || len(got.Lines[0].Recurring) != 0 || len(got.OneOffs) != 0 {
		t.Errorf("%+v", got)
	}
	for _, s := range r.overview(t, "2098-01-15").Candidates {
		if s.Last().Counterparty == "Landlord" {
			r.decide(t, recurring.Confirmed, s)
		}
	}
	r.pay(t, giro, "2098-01-01", "Landlord", home, "1550")
	got = p.propose(t, in)
	l := got.Lines[0]
	if got.Undecided != 1 || l.Monthly != "40.00" || l.Rest != "164.00" && l.Rest != "123.00" || len(l.Recurring) != 1 ||
		l.Recurring[0].Amount != "1550.00" || l.Recurring[0].Paid != "2098-01-01" || l.Recurring[0].Times != 12 || l.Amounts[5] != "1590.00" {
		t.Errorf("%+v", got)
	}
	// A yearly bill that was entered by hand is not in the average as well.
	r.pay(t, giro, "2097-11-20", "Insurer", home, "600")
	if got = p.propose(t, in); got.Lines[0].Monthly == "40.00" || len(got.OneOffs) != 1 || got.OneOffs[0].Counterparty != "Insurer" {
		t.Errorf("%+v", got)
	}
	if err := r.Add(t.Context(), p.scope, uuid.New().String(), recurring.Input{State: recurring.Confirmed, Counterparty: "insurer", CategoryID: home,
		Interval: 12, Due: "2098-11-25", Amount: "650", Currency: "CHF"}, nil); err != nil {
		t.Fatal(err)
	}
	got = p.propose(t, in)
	if l := got.Lines[0]; l.Monthly != "40.00" || len(got.OneOffs) != 0 || l.Amounts[9] != "2240.00" || l.Amounts[8] != "1590.00" {
		t.Errorf("%+v", got)
	}
}

// TestStartProposed replaces a draft only if it is the one that was seen.
func TestStartProposed(t *testing.T) {
	t.Parallel()
	p := newPlanner(t)
	giro, food := p.account(t, ledger.Asset, "CHF"), p.category(t, ledger.Expense, "Eating", "")
	for _, d := range []string{"2025-10-30", "2025-11-05", "2025-12-05", "2026-01-05"} {
		p.record(t, spend(giro, d, food, "100"))
	}
	in := budget.Settings{Today: "2026-01-15", First: "2026-02"}
	print := func() string {
		t.Helper()
		text, err := p.propose(t, in).Fingerprint()
		if err != nil {
			t.Fatal(err)
		}
		return text
	}
	start := func(operation, fingerprint string, replaces budget.Version) (budget.Revision, error) {
		return p.StartProposed(t.Context(), p.scope, operation, in, fingerprint, replaces)
	}
	old, operation := print(), uuid.New().String()
	first, err := start(operation, old, budget.Version{})
	if err != nil {
		t.Fatal(err)
	}
	if again, err := start(operation, old, budget.Version{}); err != nil || again.ID != first.ID {
		t.Error("the answer was lost:", err)
	}
	if _, err := start(uuid.New().String(), old, budget.Version{}); !errors.Is(err, budget.ErrDraft) {
		t.Error("replaced without asking:", err)
	}
	changed := p.save(t, first, each(food, "7"))
	if changed.Proposal == nil || changed.Proposal.Lines[0].Amounts[0] != "100.00" {
		t.Errorf("%+v", changed.Proposal)
	}
	if _, err := start(uuid.New().String(), old, budget.Version{ID: first.ID, Version: first.Version}); !errors.Is(err, ledger.ErrConflict) {
		t.Error("replaced changes that nobody saw:", err)
	}
	other := p.start(t, "2030-01", "")
	if _, err := start(uuid.New().String(), old, budget.Version{ID: other.ID, Version: 1}); !errors.Is(err, budget.ErrNotFound) {
		t.Error("replaced another year:", err)
	}
	p.record(t, spend(giro, "2025-12-06", food, "50"))
	if _, err := start(uuid.New().String(), old, budget.Version{ID: first.ID, Version: changed.Version}); !errors.Is(err, budget.ErrChanged) {
		t.Error("another proposal than the person saw:", err)
	}
	second, err := start(uuid.New().String(), print(), budget.Version{ID: first.ID, Version: changed.Version})
	if err != nil || second.Lines[0].Amounts[0].Decimal() != "130.00" {
		t.Fatal(second, err)
	}
	if got := p.states(t); got != "2030-01/1 draft, 2026-02/1 draft" || p.count(t, "budget_proposal") != 1 {
		t.Error(got)
	}
	// A copy is not a proposal. Discarding removes everything.
	if err := p.Discard(t.Context(), p.scope, other.ID, 1); err != nil {
		t.Fatal(err)
	}
	adopted := p.adopt(t, second)
	if copied := p.start(t, "2026-02", adopted.ID); copied.Proposal != nil || adopted.Proposal == nil {
		t.Error("proposal of a copy")
	}
	for _, c := range []struct{ name, want, statement string }{
		{"delete of adopted", "only drafts", "DELETE FROM budget_proposal"},
		{"change", "stays", "UPDATE budget_proposal SET content = '{}'"},
		{"for adopted", "only drafts", "INSERT INTO budget_proposal SELECT * FROM budget_proposal"},
	} {
		if _, err := p.s.db.Exec(c.statement); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	in.First = "2026-13"
	if _, err := p.Propose(t.Context(), p.scope, in); !errors.Is(err, budget.ErrMonth) {
		t.Error(err)
	}
}

// TestProposalYears looks at one and a half years.
func TestProposalYears(t *testing.T) {
	t.Parallel()
	p := newPlanner(t)
	r := repeater{book: p.book, Service: recurring.NewService(p.s, p.book.Service), s: p.s}
	giro, food := p.account(t, ledger.Asset, "CHF"), p.category(t, ledger.Expense, "Eating", "")
	bills, old := p.category(t, ledger.Expense, "Bills", ""), p.category(t, ledger.Expense, "Old", "")
	part := p.category(t, ledger.Expense, "Part", old)
	for i := range 19 { // from July 2024 to January 2026
		p.record(t, spend(giro, fmt.Sprintf("%d-%02d-01", 2024+(i+6)/12, (i+6)%12+1), food, "100"))
	}
	for _, d := range []string{"2024-11-06", "2025-11-06"} {
		r.pay(t, giro, d, "Insurer", bills, "900")
	}
	p.record(t, spend(giro, "2025-05-05", old, "20"))
	p.record(t, spend(giro, "2025-05-05", part, "240"))
	in := budget.Settings{Today: "2026-01-15", First: "2026-02"}
	got := p.propose(t, in)
	// Eighteen months are complete, but then some would count twice.
	if got.Settings.Span != 12 || len(got.Settings.Months) != 12 || got.Settings.Months[0] != "2025-01" {
		t.Error(monthsOf(got))
	}
	in.Span = 24
	if got = p.propose(t, in); len(got.Settings.Months) != 18 {
		t.Error(monthsOf(got))
	}
	in.Span = 13
	if _, err := p.Propose(t.Context(), p.scope, in); !errors.Is(err, budget.ErrSettings) {
		t.Error(err)
	}

	// A bill that seems to come back is no one-off expense, unless a person
	// says that it does not.
	in.Span = 24
	if got = p.propose(t, in); got.Undecided != 1 || len(got.OneOffs) != 1 || got.OneOffs[0].CategoryID == bills {
		t.Errorf("%+v", got.OneOffs)
	}
	r.decide(t, recurring.Rejected, r.overview(t, "2026-01-15").Candidates[0])
	if got = p.propose(t, in); got.Undecided != 0 || len(got.OneOffs) != 3 {
		t.Errorf("%+v", got.OneOffs)
	}

	// An archived main category does not take its open subcategories along.
	if _, err := p.s.db.Exec("UPDATE account SET closed = 1 WHERE id = ?", old); err != nil {
		t.Fatal(err)
	}
	names := map[string]string{food: "food", bills: "bills", old: "old", part: "part"}
	if text := lines(p.propose(t, in), names); !strings.Contains(text, "part 10.00") || !strings.Contains(text, "-old closed 20.00") {
		t.Error(text)
	}
}

// TestProposalCurrency keeps that of an existing budget.
func TestProposalCurrency(t *testing.T) {
	t.Parallel()
	p := newPlanner(t)
	giro, food := p.account(t, ledger.Asset, "CHF"), p.category(t, ledger.Expense, "Eating", "")
	for _, d := range []string{"2025-11-01", "2025-12-05", "2026-01-05"} {
		p.record(t, spend(giro, d, food, "100"))
	}
	p.start(t, "2026-02", "")
	if _, err := p.s.db.Exec("UPDATE space SET currency = 'EUR' WHERE id = ?", p.scope.SpaceID()); err != nil {
		t.Fatal(err)
	}
	p.rate(t, "2020-01-01", "CHF", "0.5", "EUR")
	for first, want := range map[string]string{"2026-02": "CHF 100.00", "2027-02": "EUR 50.00"} {
		if got := p.propose(t, budget.Settings{Today: "2026-01-15", First: first}); got.Currency+" "+got.Lines[0].Average != want {
			t.Error(first, got.Currency, got.Lines[0].Average)
		}
	}
}
