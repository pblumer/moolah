package sqlite

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/pblumer/moolah/internal/budget"
	"github.com/pblumer/moolah/internal/export"
	"github.com/pblumer/moolah/internal/forecast"
	"github.com/pblumer/moolah/internal/goal"
	"github.com/pblumer/moolah/internal/importer"
	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/recurring"
	"github.com/pblumer/moolah/internal/space"
	"github.com/pblumer/moolah/internal/unusual"
)

// TestMeasure fills one space with 100,000 entries and measures what the pages
// ask for. It runs with "make measure", because the race detector and other
// tests beside it would change the result.
func TestMeasure(t *testing.T) {
	t.Parallel()
	if os.Getenv("MEASURE") == "" {
		t.Skip("run make measure")
	}
	const limit = 300 * time.Millisecond
	entries, err := strconv.Atoi(os.Getenv("MEASURE"))
	if err != nil {
		t.Fatal(err)
	}
	s, _, _ := newStore(t)
	b := newBook(t, s, "anna")
	if err := b.AddStarterCategories(t.Context(), b.scope, "en"); err != nil {
		t.Fatal(err)
	}
	// Half of all transactions are on the first account.
	banks := []string{b.account(t, ledger.Asset, "CHF"), b.account(t, ledger.Asset, "CHF"), b.account(t, ledger.Liability, "CHF"), b.account(t, ledger.Asset, "EUR")}
	unused := b.account(t, ledger.Asset, "CHF")
	var spent []string
	accounts, err := b.Accounts(t.Context(), b.scope)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range accounts {
		if a.Type == ledger.Expense {
			spent = append(spent, a.ID)
		}
	}
	b.rate(t, "2016-01-01", "EUR", "1.05", "CHF")

	// Ten years until the end of 2025. The order of recording is that of the
	// days, as with real use. Every tenth transaction was corrected, which adds
	// two entries.
	start := time.Now()
	random := rand.New(rand.NewPCG(1, 2))
	first := time.Date(2016, 1, 1, 0, 0, 0, 0, time.UTC)
	type line struct {
		ID, Version, Reversal, Day, Account, Category, Currency, Note, Counterparty, Tag string
		Minor                                                                            int64
	}
	names := func(tx *sql.Tx, kind string, count int) (ids []string) {
		for i := range count {
			id, err := labelName(t.Context(), tx, b.scope, kind, fmt.Sprintf("%s %d", kind, i))
			if err != nil {
				t.Fatal(err)
			}
			ids = append(ids, id)
		}
		return ids
	}
	n := 0
	err = s.change(t.Context(), "", "measure", "success", func(tx *sql.Tx) error {
		// Building these indexes once at the end is faster.
		indexes := map[string]string{"posting_account": "", "posting_amount": ""}
		for name := range indexes {
			var statement string
			if err := tx.QueryRowContext(t.Context(), "SELECT sql FROM sqlite_schema WHERE name = ?", name).Scan(&statement); err != nil {
				return err
			}
			indexes[name] = statement
			if _, err := tx.ExecContext(t.Context(), "DROP INDEX "+name); err != nil {
				return err
			}
		}
		shops, tags := names(tx, "counterparty", 400), names(tx, "tag", 30)
		for i := 0; n < entries; {
			var lines []line
			for range 1000 {
				l := line{ID: uuid.NewV7().String(), Day: first.AddDate(0, 0, min(n, entries-1)*3652/entries).Format(time.DateOnly),
					Account: banks[max(0, random.IntN(6)-2)], Category: spent[i%len(spent)], Currency: "CHF", Minor: int64(1 + random.IntN(50000))}
				if l.Account == banks[3] {
					l.Currency = "EUR"
				}
				if i%2 == 0 {
					l.Note, l.Counterparty, l.Tag = fmt.Sprintf("something bought on trip %d", i), shops[i%400], tags[i%30]
				}
				n++
				if i%10 == 0 {
					l.Reversal, l.Version = uuid.NewV7().String(), uuid.NewV7().String()
					n += 2
				}
				lines = append(lines, l)
				i++
			}
			content, err := json.Marshal(lines)
			if err != nil {
				return err
			}
			// All triggers check this, too.
			const from = " FROM (SELECT value AS l FROM json_each(?1) WHERE ?2 <> ?3) "
			const entry = "INSERT INTO entry (id, space_id, date, reverses_id, created_by, created_at, kind, transaction_id) SELECT "
			const posting = "INSERT INTO posting (entry_id, position, space_id, account_id, minor, currency, scale, date) SELECT "
			statements := []string{}
			for _, v := range []struct{ id, reverses, sign, where string }{{"ID", "NULL", "1", ""}, {"Reversal", "l->>'ID'", "-1", "WHERE l->>'Reversal' <> ''"},
				{"Version", "NULL", "1", "WHERE l->>'Version' <> ''"}} {
				statements = append(statements,
					entry+"l->>'"+v.id+"', ?2, l->>'Day', "+v.reverses+", 'anna', ?3, 'expense', l->>'ID'"+from+v.where,
					posting+"l->>'"+v.id+"', 0, ?2, l->>'Account', -1 * "+v.sign+" * (l->>'Minor'), l->>'Currency', 2, l->>'Day'"+from+v.where,
					posting+"l->>'"+v.id+"', 1, ?2, l->>'Category', "+v.sign+" * (l->>'Minor'), l->>'Currency', 2, l->>'Day'"+from+v.where,
					"UPDATE entry SET sealed = 1 WHERE id IN (SELECT l->>'"+v.id+"'"+from+")")
			}
			statements = append(statements, "INSERT INTO label_tag SELECT l->>'ID', 1, l->>'Tag', ?2"+from+"WHERE l->>'Tag' <> ''",
				"INSERT INTO label SELECT l->>'ID', 1, ?2, l->>'Note', l->>'Counterparty', l->>'Note', 'anna', ?3"+from+"WHERE l->>'Note' <> ''")
			for _, statement := range statements {
				if _, err := tx.ExecContext(t.Context(), statement, string(content), b.scope.SpaceID(), now()); err != nil {
					return fmt.Errorf("%s: %w", statement, err)
				}
			}
		}
		for _, statement := range indexes {
			if _, err := tx.ExecContext(t.Context(), statement); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d entries in %v", n, time.Since(start).Round(time.Second))

	// A budget for the last year, with a line for every category that was used.
	budgets := budget.NewService(s, b.Service, space.NewService(s), recurring.NewService(s, b.Service))
	planned, err := budgets.Start(t.Context(), b.scope, uuid.New().String(), "2025-01", "")
	if err != nil {
		t.Fatal(err)
	}
	var lines []budget.LineInput
	for _, id := range spent {
		lines = append(lines, each(id, "1000"))
	}
	if planned, err = budgets.Save(t.Context(), b.scope, planned.ID, planned.Version, lines); err != nil {
		t.Fatal(err)
	}

	search := func(q ledger.Query) func() error {
		return func() error {
			_, _, err := b.Search(t.Context(), b.scope, q, nil)
			return err
		}
	}
	list := func(after *ledger.Cursor, deleted bool) func() error {
		return func() error {
			_, _, err := b.Transactions(t.Context(), b.scope, banks[0], after, deleted)
			return err
		}
	}
	var scenario string // added once, compared each time
	var kept string     // the same
	for _, c := range []struct {
		name string
		do   func() error
	}{
		{"accounts", func() error { _, err := b.Accounts(t.Context(), b.scope); return err }},
		{"list", list(nil, false)},
		{"list, old page", list(&ledger.Cursor{Date: "2017-01-01"}, false)},
		{"list of deleted", list(nil, true)},
		{"search without filter", search(ledger.Query{})},
		{"search, common text", search(ledger.Query{Text: "bought"})},
		{"search, one match", search(ledger.Query{Text: "trip 1234"})},
		{"search, no match", search(ledger.Query{Text: "nothing like this"})},
		{"search, unused account", search(ledger.Query{AccountID: unused})},
		{"search, no such amount", search(ledger.Query{Min: "499.991", Max: "499.999"})},
		{"search, amount", search(ledger.Query{Min: "499.99", Max: "499.99"})},
		{"search, some amounts", search(ledger.Query{Min: "490", Text: "nothing like this"})},
		{"search, many amounts", search(ledger.Query{Min: "480"})},
		{"search, all filters but text", search(ledger.Query{From: "2016-01-01", To: "2025-12-31", Min: "1", Max: "1000", AccountID: unused, CategoryID: spent[0]})},
		{"search, name of a category", search(ledger.Query{Text: "groceries"})},
		{"search, most amounts", search(ledger.Query{Min: "1"})},
		{"search, tag and category", search(ledger.Query{Tag: "tag 4", CategoryID: spent[4]})},
		{"search, everything", search(ledger.Query{Text: "nothing", From: "2016-01-01", To: "2025-12-31", Min: "1", Max: "1000", AccountID: banks[0], CategoryID: spent[0], Tag: "tag 2"})},
		{"label names", func() error { _, err := b.LabelNames(t.Context(), b.scope); return err }},
		{"month summary", func() error { _, err := b.Month(t.Context(), b.scope, "2025-11"); return err }},
		{"month comparison", func() error {
			for i := range 6 {
				if _, err := b.Month(t.Context(), b.scope, fmt.Sprintf("2025-%02d", i+6)); err != nil {
					return err
				}
			}
			return nil
		}},
		{"worth", func() error { _, err := b.Worth(t.Context(), b.scope, "2025-12-31"); return err }},
		{"recurring payments", func() error {
			_, err := recurring.NewService(s, b.Service).Overview(t.Context(), b.scope, "2025-12-31")
			return err
		}},
		{"unusual transactions", func() error {
			_, err := unusual.NewService(s, recurring.NewService(s, b.Service)).List(t.Context(), b.scope, "2025-12-31")
			return err
		}},
		{"reserves", func() error {
			_, err := recurring.NewService(s, b.Service).Reserves(t.Context(), b.scope, "2025-12-31")
			return err
		}},
		{"budget proposal", func() error {
			proposal, err := budgets.Propose(t.Context(), b.scope,
				budget.Settings{Today: "2025-12-31", First: "2026-01"})
			if err == nil && (len(proposal.Settings.Months) != 24 || len(proposal.Lines) == 0) {
				err = fmt.Errorf("%d months, %d lines", len(proposal.Settings.Months), len(proposal.Lines))
			}
			return err
		}},
		{"budget comparison of a year", func() error {
			c, err := budgets.Compare(t.Context(), b.scope, planned.ID, "2025-12")
			if err == nil && (len(c.Rows) != len(spent) || len(c.Missing) != 0 || slices.ContainsFunc(c.Rows, func(r budget.Row) bool { return r.ToDate.Actual.Sign() <= 0 })) {
				err = fmt.Errorf("%d rows, %d currencies missing", len(c.Rows), len(c.Missing))
			}
			return err
		}},
		{"forecast", func() error {
			f, err := forecast.NewService(b.Service, budgets, space.NewService(s), s, recurring.NewTransfers(s, b.Service), s, s).Year(t.Context(), b.scope, forecast.Settings{Today: "2025-12-31", First: "2025-02"})
			if err == nil && (len(f.Rows) != len(spent) || f.Totals.Expenses.Usual == nil) {
				err = fmt.Errorf("%d rows", len(f.Rows))
			}
			return err
		}},
		{"balances of all accounts", func() error {
			f, err := forecast.NewService(b.Service, budgets, space.NewService(s), s, recurring.NewTransfers(s, b.Service), s, s).Balances(t.Context(), b.scope, forecast.Settings{Today: "2025-12-31", First: "2025-02"})
			if err == nil && (len(f.Accounts) == 0 || f.Total.Usual == nil || len(f.Unplaced) > 0) {
				err = fmt.Errorf("%d accounts, unplaced %v", len(f.Accounts), f.Unplaced)
			}
			return err
		}},
		{"scenario comparison", func() error {
			service := forecast.NewService(b.Service, budgets, space.NewService(s), s, recurring.NewTransfers(s, b.Service), s, s)
			if scenario == "" {
				var err error
				if scenario, err = service.Add(t.Context(), b.scope, uuid.New().String(), forecast.ScenarioInput{Name: "Measured",
					Changes: []forecast.ScenarioChange{{Kind: forecast.Regular, CategoryID: spent[0], From: "2025-06", To: "2026-01", Amount: "100"}}}); err != nil {
					return err
				}
			}
			c, err := service.Compare(t.Context(), b.scope, scenario, forecast.Settings{Today: "2025-12-31", First: "2025-02"})
			if err == nil && (c.With.Totals.Left.Usual == nil || c.After.Total.Usual == nil || len(c.Usual) != 1) {
				err = fmt.Errorf("%d lines changed", len(c.Usual))
			}
			return err
		}},
		{"saving goals", func() error {
			forecasts := forecast.NewService(b.Service, budgets, space.NewService(s), s, recurring.NewTransfers(s, b.Service), s, s)
			o, err := goal.NewService(s, b.Service, forecasts, recurring.NewService(s, b.Service), space.NewService(s)).List(t.Context(), b.scope, "2025-12-31")
			if err == nil && o.Money.Sign() == 0 {
				err = errors.New("no money")
			}
			return err
		}},
		{"trend of all", func() error {
			trend, err := forecast.NewService(b.Service, budgets, space.NewService(s), s, recurring.NewTransfers(s, b.Service), s, s).Trend(t.Context(), b.scope, "", "2025-12-31")
			if err == nil && (len(trend.Lines) != 3 || trend.Lines[1].Year.Sign() <= 0) {
				err = errors.New("no expenses")
			}
			return err
		}},
		{"kept forecast compared", func() error {
			service := forecast.NewService(b.Service, budgets, space.NewService(s), s, recurring.NewTransfers(s, b.Service), s, s)
			if kept == "" {
				var err error
				if kept, err = service.Keep(t.Context(), b.scope, uuid.New().String(), "", forecast.Settings{Today: "2025-06-15", First: "2025-02"}); err != nil {
					return err
				}
			}
			c, err := service.CheckKept(t.Context(), b.scope, kept, "2026-02-01", nil)
			if err == nil && (len(c.Rows) < len(spent) || c.Totals.Expenses.Sums.Happened.Sign() <= 0) {
				err = fmt.Errorf("%d rows", len(c.Rows))
			}
			return err
		}},
		{"export of a budget", func() error {
			_, err := export.NewService(s, b.Service, budgets).Budget(t.Context(), b.scope, planned.ID)
			return err
		}},
		{"export of everything", func() error {
			content, err := export.NewService(s, b.Service, budgets).Transactions(t.Context(), b.scope, "", "")
			if err == nil && bytes.Count(content, []byte("\r\n")) < n*8/10 { // the others are corrected
				err = errors.New("too few rows")
			}
			return err
		}},
		{"worth history", func() error { _, err := b.WorthHistory(t.Context(), b.scope, "2025-12-31", 6); return err }},
	} {
		var times []time.Duration
		for range 5 {
			start := time.Now()
			if err := c.do(); err != nil {
				t.Fatal(c.name, err)
			}
			times = append(times, time.Since(start))
		}
		slices.Sort(times)
		t.Logf("%-28s %4d ms (slowest %d ms)", c.name, times[2].Milliseconds(), times[4].Milliseconds())
		limit := limit
		switch c.name {
		case "budget proposal": // the target of the M3 plan
			limit = 5 * time.Second
		case "budget comparison of a year", "export of a budget", "unusual transactions": // so is this
			limit = time.Second
		case "forecast", "balances of all accounts", "scenario comparison", "saving goals", "trend of all", "kept forecast compared": // the target of the M4 plan
			limit = 2 * time.Second
		case "export of everything": // well within the time for an answer
			limit = 10 * time.Second
		}
		if times[2] > limit {
			t.Errorf("%s takes %v, more than %v", c.name, times[2], limit)
		}
	}
	measureImport(t, b, banks[0])
}

// measureImport checks the targets of the M2 plan for 5,000 rows. The largest
// possible file has to fit into the time that the server has for an answer.
func measureImport(t *testing.T, b book, account string) {
	food := b.named(t, ledger.Expense, "Groceries")
	for i := range 200 { // the most possible, and nearly all fit nearly
		b.rule(t, ledger.RuleInput{Text: fmt.Sprintf("shop*card*of*the night %d", i), CategoryID: food})
	}
	b.keep(t, b.store, true)
	mapping := columns(true)
	mapping.Counterparty = importer.Column{Title: "Text"}
	for _, c := range []struct {
		rows, pad          int // pad makes the texts longer
		previews, bookings time.Duration
	}{{5000, 0, 5 * time.Second, 10 * time.Second}, {importer.MaxRows - 1, 0, 60 * time.Second, 60 * time.Second},
		{2000, 9800, 10 * time.Second, 10 * time.Second}} {
		var payments []payment
		for i := range c.rows { // many of them resemble transactions of the last two years
			payments = append(payments, payment{time.Date(2024, 1, 1+i*730/c.rows, 0, 0, 0, 0, time.UTC).Format(time.DateOnly),
				fmt.Sprintf("-%d.%02d", i*7%500, 1+i%99), fmt.Sprintf("Shop %d, card payment of the day", i%400) + strings.Repeat(" x", c.pad/2), fmt.Sprintf("%d-%d", c.rows, i)})
		}
		start := time.Now()
		r := b.prepare(t, account, file(payments...), mapping)
		preview := time.Since(start)
		var choices []ledger.Choice
		for _, row := range r.Rows {
			if row.Action == "" {
				choices = append(choices, ledger.Choice{Number: row.Number, Action: ledger.BookRow})
			}
		}
		start = time.Now()
		r = b.choose(t, r, choices...)
		chosen := time.Since(start)
		start = time.Now()
		b.commit(t, r)
		booking := time.Since(start)
		start = time.Now()
		inbox, _, err := b.Inbox(t.Context(), b.scope, nil)
		if err != nil || len(inbox) != 100 {
			t.Fatal(len(inbox), err)
		}
		t.Logf("%d rows: a page of those without a category %v", c.rows, time.Since(start).Round(time.Millisecond))
		if time.Since(start) > time.Second {
			t.Errorf("a page of those without a category takes too long")
		}
		start = time.Now()
		if got := b.reconcile(t, r.ID); len(got) != 0 {
			t.Error(got)
		}
		if _, err := b.store.Flow(t.Context(), b.scope, account, "2024-01-01", "2025-12-30"); err != nil {
			t.Fatal(err)
		}
		t.Logf("%d rows: comparing balances %v", c.rows, time.Since(start).Round(time.Millisecond))
		if time.Since(start) > 5*time.Second {
			t.Errorf("comparing %d rows takes too long", c.rows)
		}
		start = time.Now()
		if _, err := b.UndoImport(t.Context(), b.scope, uuid.New().String(), r.ID); err != nil {
			t.Fatal(err)
		}
		t.Logf("%d rows: preview %v, %d decisions %v, booking %v, undo %v", c.rows, preview.Round(time.Millisecond), len(choices),
			chosen.Round(time.Millisecond), booking.Round(time.Millisecond), time.Since(start).Round(time.Millisecond))
		if preview > c.previews || booking > c.bookings {
			t.Errorf("%d rows take too long", c.rows)
		}
	}
}
