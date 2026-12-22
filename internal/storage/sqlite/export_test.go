package sqlite

import (
	"encoding/csv"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"
	"uuid"

	"github.com/pblumer/moolah/internal/budget"
	"github.com/pblumer/moolah/internal/export"
	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/money"
	"github.com/pblumer/moolah/internal/space"
)

func (p planner) exports() *export.Service { return export.NewService(p.s, p.book.Service, p.Service) }

// table reads a file like a spreadsheet: one map by column title for each row.
func table(t *testing.T, content []byte, err error) (out []map[string]string) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	text, ok := strings.CutPrefix(string(content), "\ufeff")
	if !ok {
		t.Error("Excel needs the byte order mark")
	}
	r := csv.NewReader(strings.NewReader(text))
	r.Comma = ';'
	rows, err := r.ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	for _, cells := range rows[1:] {
		row := map[string]string{}
		for i, title := range rows[0] {
			row[title] = cells[i]
		}
		out = append(out, row)
	}
	return out
}

// sums adds up one column by a key; rows without a key do not count.
func sums(t *testing.T, rows []map[string]string, number, currency string, key func(map[string]string) string) map[string]string {
	t.Helper()
	totals := map[string]money.Amount{}
	for _, row := range rows {
		k := key(row)
		if k == "" || row[number] == "" {
			continue
		}
		a, err := money.Parse(row[number], row[currency])
		if err != nil {
			t.Fatal(row, err)
		}
		if sum, ok := totals[k]; ok {
			if a, err = a.Add(sum); err != nil {
				t.Fatal(err)
			}
		}
		totals[k] = a
	}
	out := map[string]string{}
	for k, a := range totals {
		if a.Sign() != 0 {
			out[k] = a.Decimal()
		}
	}
	return out
}

// exported checks that the file of all transactions adds up to the balances
// and to the reports of the months.
func (p planner) exported(t *testing.T, months ...string) {
	t.Helper()
	// The accounts of the tests have the same name.
	if _, err := p.s.db.Exec("UPDATE account SET name = substr(id, -8) WHERE kind IN ('bank', 'cash', 'card')"); err != nil {
		t.Fatal(err)
	}
	content, err := p.exports().Transactions(t.Context(), p.scope, "", "")
	rows := table(t, content, err)

	accounts, err := p.Accounts(t.Context(), p.scope)
	if err != nil {
		t.Fatal(err)
	}
	balances, err := p.Balances(t.Context(), p.scope, "2099-12-31")
	if err != nil {
		t.Fatal(err)
	}
	want, names := map[string]string{}, map[string]string{}
	for _, a := range accounts {
		names[a.ID] = a.Name
		if a.Kind != ledger.Bank && a.Kind != ledger.Cash && a.Kind != ledger.Card {
			continue
		}
		for _, b := range balances[a.ID] {
			if b.Sign() != 0 {
				want[a.Name] = b.Decimal()
			}
		}
	}
	if got := sums(t, rows, "amount", "currency", func(r map[string]string) string { return r["account"] }); !maps.Equal(got, want) {
		t.Errorf("balances %v, want %v", got, want)
	}

	for _, month := range months {
		report := p.month(t, month)
		want := map[string]string{}
		totals := func(prefix string, all ledger.Totals) {
			for _, part := range all.Categories {
				kind, amount := ledger.Income, part.Amount
				for _, a := range accounts {
					if a.ID == part.CategoryID && a.Type == ledger.Expense {
						kind, amount = ledger.Expense, amount.Neg()
					}
				}
				want[prefix+string(kind)+names[part.CategoryID]] = amount.Decimal()
			}
			if all.Sent.Sign() != 0 {
				want[prefix+"sent"] = all.Sent.Neg().Decimal()
			}
			if all.Received.Sign() != 0 {
				want[prefix+"received"] = all.Received.Decimal()
			}
		}
		totals("", report.Totals)
		for _, missing := range report.Unconverted {
			totals(missing.Currency+" ", missing)
		}
		key := func(r map[string]string) string {
			name := r["category_type"] + r["category"]
			if r["subcategory"] != "" {
				name = r["category_type"] + r["subcategory"]
			}
			if r["kind"] == "sent" || r["kind"] == "received" {
				name = r["kind"]
			}
			if !strings.HasPrefix(r["date"], month) {
				return ""
			}
			return name
		}
		got := sums(t, rows, "converted_amount", "converted_currency", key)
		maps.Copy(got, sums(t, rows, "amount", "currency", func(r map[string]string) string {
			if r["converted_amount"] != "" || key(r) == "" {
				return ""
			}
			return r["currency"] + " " + key(r)
		}))
		if !maps.Equal(got, want) {
			t.Errorf("%s: %v, want %v", month, got, want)
		}
	}
}

// exportedBudget returns planned, actual and difference by month and name.
func (p planner) exportedBudget(t *testing.T, id string) map[string][]string {
	t.Helper()
	content, err := p.exports().Budget(t.Context(), p.scope, id)
	out := map[string][]string{}
	for _, r := range table(t, content, err) {
		name := r["subcategory"]
		if name == "" {
			name = r["category"]
		}
		if name == "" {
			name = r["type"]
		}
		key := strings.Join([]string{r["month"], r["status"], strings.TrimSuffix(name, " of the test"), r["currency"]}, " ")
		if r["status"] != "budgeted" && amount(t, r["actual"], r["currency"]).Sign() == 0 {
			t.Error(key, "without reason")
		}
		if out[key] != nil {
			t.Error(key, "twice")
		}
		out[key] = []string{r["planned"], r["actual"], r["difference"]}
	}
	return out
}

func TestExportedTransactions(t *testing.T) {
	t.Parallel()
	p := newPlanner(t)
	giro, card, euros := p.account(t, ledger.Asset, "CHF"), p.account(t, ledger.Liability, "CHF"), p.account(t, ledger.Asset, "EUR")
	food, home, wage := p.category(t, ledger.Expense, "Eating", ""), p.category(t, ledger.Expense, "Home", ""), p.category(t, ledger.Income, "Work", "")
	rent := p.category(t, ledger.Expense, "Rent", home)
	p.rate(t, "2026-02-01", "EUR", "0.933", "CHF")

	split := spend(giro, "2026-01-31", food, "10.05")
	split.Parts = append(split.Parts, ledger.InputPart{CategoryID: rent, Amount: "1500"})
	split.OriginalAmount, split.OriginalCurrency = "1200", "EUR"
	split.Labels = &ledger.LabelInput{Counterparty: "Müller; Söhne", Note: "two\nlines, \"quoted\"", Tags: []string{"trip", "Ärger"}}
	first := p.record(t, split)
	p.record(t, ledger.Input{Kind: ledger.Refund, Date: "2026-02-03", AccountID: giro, Refunds: first.ID, Parts: []ledger.InputPart{{CategoryID: food, Amount: "3"}}})
	p.record(t, earn(giro, "2026-02-25", wage, "6000"))
	p.record(t, ledger.Input{Kind: ledger.Transfer, Date: "2026-02-26", AccountID: giro, ToAccountID: card, Amount: "200"})
	p.record(t, exchange(giro, euros, "2026-02-26", "95", "100"))
	p.record(t, spend(euros, "2026-01-05", food, "7.77"))  // no rate yet
	p.record(t, spend(euros, "2026-02-05", food, "10.01")) // 9.34
	p.record(t, ledger.Input{Kind: ledger.Sent, Date: "2026-02-07", AccountID: euros, Amount: "3.33"})
	p.record(t, ledger.Input{Kind: ledger.Received, Date: "2026-02-07", AccountID: giro, Amount: "50"})
	wrong := p.record(t, spend(giro, "2026-02-08", food, "99"))
	p.correct(t, wrong.ID, spend(giro, "2026-02-09", food, "9"))
	gone := p.record(t, spend(giro, "2026-02-08", food, "77"))
	if _, err := p.Delete(t.Context(), p.scope, uuid.New().String(), gone.ID, gone.Version); err != nil {
		t.Fatal(err)
	}
	p.exported(t, "2026-01", "2026-02", "2026-03")

	// Neither corrected nor deleted versions are in the file.
	content, err := p.exports().Transactions(t.Context(), p.scope, "2026-02-08", "2026-02-09")
	rows := table(t, content, err)
	if len(rows) != 1 || rows[0]["amount"] != "-9.00" {
		t.Error(rows)
	}

	// The period includes both days.
	content, err = p.exports().Transactions(t.Context(), p.scope, "2026-01-31", "2026-02-03")
	rows = table(t, content, err)
	if len(rows) != 3 {
		t.Fatal(rows)
	}
	if r := rows[0]; r["category"] != "Eating" || r["amount"] != "-10.05" || r["original_amount"] != "-1200.00" || r["original_currency"] != "EUR" ||
		r["counterparty"] != "Müller; Söhne" || r["note"] != "two\nlines, \"quoted\"" || !strings.Contains(r["tags"], "Ärger") || r["transaction_id"] != first.ID {
		t.Error(r)
	}
	if r := rows[1]; r["category"] != "Home" || r["subcategory"] != "Rent" || r["amount"] != "-1500.00" || r["original_amount"] != "" || r["converted_currency"] != "CHF" {
		t.Error(r)
	}
	if r := rows[2]; r["kind"] != "refund" || r["amount"] != "3.00" {
		t.Error(r)
	}
	content, err = p.exports().Transactions(t.Context(), p.scope, "2026-02-26", "2026-02-26")
	if rows = table(t, content, err); len(rows) != 4 {
		t.Fatal(rows)
	}
	for _, r := range rows {
		if r["account"] == "" || r["other_account"] == "" || r["account"] == r["other_account"] || r["category"] != "" {
			t.Error(r)
		}
	}
}

// TestExportBatches needs more entries than are read at once.
func TestExportBatches(t *testing.T) {
	t.Parallel()
	withoutRace(t)
	p := newVolumePlanner(t)
	giro, food := p.account(t, ledger.Asset, "CHF"), p.category(t, ledger.Expense, "Eating", "")
	for i := range 1003 {
		p.record(t, spend(giro, fmt.Sprintf("2026-%02d-%02d", 12-i%12, 1+i%28), food, fmt.Sprintf("1.%02d", i%100)))
	}
	p.exported(t, "2026-01", "2026-12")
	content, err := p.exports().Transactions(t.Context(), p.scope, "", "")
	rows := table(t, content, err)
	if len(rows) != 1003 || !slices.IsSortedFunc(rows, func(a, b map[string]string) int { return strings.Compare(a["date"], b["date"]) }) {
		t.Error(len(rows))
	}
}

// TestExportFormulas looks at the files like programs that split them at
// semicolons, commas or tabs, with and without respect for quotation marks.
func TestExportFormulas(t *testing.T) {
	t.Parallel()
	p := newPlanner(t)
	attacks := []string{`=1+1`, `+41 44`, `-2`, `@SUM(A1)`, ` =1`, `"=1+1"`, `x;=1+1;y`, `x,=1+1,y`, `x, =1`, `＝1+1`, `=HYPERLINK("http://x")`, "\u00a0=1"}
	number := regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?$`)
	danger := regexp.MustCompile(`^[\s\p{Z}"]*[=+\-@＝]`)
	var content []byte
	for i, text := range attacks {
		account, err := p.CreateAccount(t.Context(), p.scope, uuid.New().String(), ledger.NewAccount{Kind: ledger.Bank, Currency: "CHF",
			Details: ledger.Details{Name: strings.ReplaceAll(text, "\u00a0", " ")}, Opening: amount(t, "5", "CHF"), OpeningDate: "2025-12-31"})
		if err != nil {
			t.Fatal(text, err)
		}
		name := strings.ReplaceAll(text, "\u00a0", " ")
		main := p.category(t, ledger.Expense, name, "")
		sub := p.category(t, ledger.Expense, name+" sub", main)
		in := spend(account.ID, fmt.Sprintf("2026-01-%02d", i+1), sub, "1")
		in.Labels = &ledger.LabelInput{Counterparty: text, Note: text + "\n" + text + "\t" + text, Tags: []string{"a", strings.ReplaceAll(text, ",", ";")}}
		p.record(t, in)
		part, err := p.exports().Budget(t.Context(), p.scope, p.adopt(t, p.save(t, p.start(t, fmt.Sprintf("%d-01", 2026+i), ""), each(main, "1"))).ID)
		if err != nil {
			t.Fatal(err)
		}
		content = append(content, part...)
	}
	all, err := p.exports().Transactions(t.Context(), p.scope, "", "")
	if err != nil {
		t.Fatal(err)
	}
	content = append(content, all...)
	if n := strings.Count(string(all), "HYPERLINK"); n < 6 {
		t.Error("only in", n, "places")
	}
	check := func(how, cell string) {
		t.Helper()
		if danger.MatchString(cell) && !number.MatchString(cell) {
			t.Errorf("%s: %q", how, cell)
		}
	}
	for _, separator := range ";,\t" {
		r := csv.NewReader(strings.NewReader(string(content)))
		r.Comma, r.LazyQuotes, r.FieldsPerRecord = separator, true, -1
		rows, err := r.ReadAll()
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range rows {
			for _, cell := range row {
				check(fmt.Sprintf("quoted, %q", separator), cell)
			}
		}
		for line := range strings.Lines(string(content)) {
			for cell := range strings.SplitSeq(line, string(separator)) {
				check(fmt.Sprintf("split, %q", separator), strings.Trim(cell, "\r\n"))
			}
		}
	}
}

func TestExportRefusals(t *testing.T) {
	t.Parallel()
	p := newPlanner(t)
	giro, food := p.account(t, ledger.Asset, "CHF"), p.category(t, ledger.Expense, "Eating", "")
	if _, err := p.exports().Transactions(t.Context(), p.scope, "", ""); !errors.Is(err, export.ErrNothing) {
		t.Error(err)
	}
	draft := p.start(t, "2026-01", "")
	if _, err := p.exports().Budget(t.Context(), p.scope, draft.ID); !errors.Is(err, export.ErrNothing) {
		t.Error(err)
	}
	p.record(t, spend(giro, "2026-01-02", food, "10"))
	draft = p.save(t, draft, each(food, "10"))
	for _, days := range [][2]ledger.Date{{"2026-02-30", ""}, {"", "x"}} {
		if _, err := p.exports().Transactions(t.Context(), p.scope, days[0], days[1]); !errors.Is(err, ledger.ErrDate) {
			t.Error(days, err)
		}
	}
	events := func() int { return p.count(t, "audit_event WHERE action LIKE '%.exported'") }
	if events() != 0 {
		t.Error("recorded without a file")
	}

	// Another space of the same store gets neither the entries nor the budget.
	other := newBook(t, p.s, "bea")
	foreign := export.NewService(p.s, other.Service, p.Service)
	if _, err := foreign.Transactions(t.Context(), other.scope, "", ""); !errors.Is(err, export.ErrNothing) {
		t.Error(err)
	}
	if ids, err := p.s.EntryIDs(t.Context(), other.scope, "1900-01-01", "9999-12-31"); err != nil || len(ids) != 0 {
		t.Error(ids, err)
	}
	if _, err := foreign.Budget(t.Context(), other.scope, draft.ID); !errors.Is(err, budget.ErrNotFound) {
		t.Error(err)
	}
	if _, err := p.s.db.Exec("UPDATE membership SET role = 'reviewer' WHERE space_id = ? AND person_id = 'anna'", p.scope.SpaceID()); err != nil {
		t.Fatal(err)
	}
	reviewer, err := space.NewService(p.s).Authorize(t.Context(), "anna", p.scope.SpaceID(), space.Prepare)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.exports().Transactions(t.Context(), reviewer, "", ""); !errors.Is(err, space.ErrForbidden) {
		t.Error(err)
	}
	if _, err := p.exports().Budget(t.Context(), reviewer, draft.ID); !errors.Is(err, space.ErrForbidden) {
		t.Error(err)
	}

	// Each file leaves a trace: who, when, which space and budget.
	table(t, must(p.exports().Transactions(t.Context(), p.scope, "", "")), nil)
	table(t, must(p.exports().Budget(t.Context(), p.scope, draft.ID)), nil)
	if events() != 2 || p.count(t, "audit_event WHERE action = 'budget.exported' AND actor_id = 'anna' AND subject_id = '"+draft.ID+"' AND space_id = '"+p.scope.SpaceID()+"'") != 1 ||
		p.count(t, "audit_event WHERE action = 'transactions.exported' AND subject_id IS NULL") != 1 {
		t.Error("audit trail")
	}
	// Without a trace there is no file.
	if _, err := p.s.db.Exec("CREATE TRIGGER stop BEFORE INSERT ON audit_event BEGIN SELECT RAISE(ABORT, 'full'); END"); err != nil {
		t.Fatal(err)
	}
	if content, err := p.exports().Transactions(t.Context(), p.scope, "", ""); err == nil || content != nil {
		t.Error("a file without a trace")
	}
}

func must(content []byte, err error) []byte {
	if err != nil {
		panic(err)
	}
	return content
}
