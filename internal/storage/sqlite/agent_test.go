package sqlite

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	"uuid"

	"github.com/pblumer/moolah/internal/agent"
	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/space"
)

// TestAgentRecords checks the rules of the tables and that every refusal is
// audited, without the token.
func TestAgentRecords(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	ctx := t.Context()
	anna, bea := newBook(t, s, "anna"), newBook(t, s, "bea")
	spaces := space.NewService(s)
	agents := agent.NewService(s, spaces, ledger.NewService(s, spaces))
	count := func(query string, args ...any) (n int) {
		t.Helper()
		if err := s.db.QueryRowContext(ctx, query, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	if _, _, err := agents.Create(ctx, "anna", agent.Input{Name: "x", Grants: []agent.GrantInput{{SpaceID: bea.scope.SpaceID(), Level: agent.Read}}}); !errors.Is(err, space.ErrNotFound) {
		t.Error("a grant for the space of somebody else:", err)
	}
	a, token, err := agents.Create(ctx, "anna", agent.Input{Name: "Assistant", Days: 1, Grants: []agent.GrantInput{{SpaceID: anna.scope.SpaceID(), Level: agent.Read}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := agents.Change(ctx, "bea", a.ID, 1, agent.Input{Name: "Mine", Grants: []agent.GrantInput{{SpaceID: bea.scope.SpaceID(), Level: agent.Read}}}); !errors.Is(err, agent.ErrNotFound) {
		t.Error(err)
	}

	// The tables refuse what the service would never write.
	for name, statement := range map[string]string{
		"grant for another space": "INSERT INTO agent_grant (agent_id, space_id, level) VALUES ('" + a.ID + "', '" + bea.scope.SpaceID() + "', 'read')",
		"limits without booking":  "UPDATE agent_grant SET per_day = 1",
		"another person":          "UPDATE agent SET person_id = 'bea'",
		"deletion":                "DELETE FROM agent",
	} {
		if _, err := s.db.ExecContext(ctx, statement); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if count("SELECT count(*) FROM agent WHERE token_hash = ?", []byte(token)) != 0 {
		t.Error("the token itself was stored")
	}

	// Refusals: an unknown token, an expired one and a space without grant.
	if _, err := agents.Authenticate(ctx, agent.HashToken("invented")); !errors.Is(err, agent.ErrRefused) {
		t.Error(err)
	}
	bot, err := agents.Authenticate(ctx, agent.HashToken(token))
	if err != nil || bot.LastUsed.IsZero() {
		t.Fatal(bot, err)
	}
	if _, _, err := agents.Scope(ctx, bot, bea.scope.SpaceID(), space.View); !errors.Is(err, space.ErrNotFound) {
		t.Error(err)
	}
	if _, err := s.db.ExecContext(ctx, "UPDATE agent SET expires_at = '2026-01-01T00:00:00.000000Z'"); err != nil {
		t.Fatal(err)
	}
	if _, err := agents.Authenticate(ctx, agent.HashToken(token)); !errors.Is(err, agent.ErrRefused) {
		t.Error("an expired token works:", err)
	}
	if err := agents.Called(ctx, bot, anna.scope.SpaceID(), "get_version", "success"); err != nil {
		t.Fatal(err)
	}
	if n := count("SELECT count(*) FROM audit_event WHERE action = 'agent.refused' AND outcome = 'denied'"); n != 2 {
		t.Errorf("%d refused tokens audited", n)
	}
	if n := count("SELECT count(*) FROM audit_event WHERE actor_kind = 'agent' AND actor_id = ? AND outcome = 'denied'", a.ID); n != 2 {
		t.Errorf("%d refusals of the agent audited", n)
	}
	if n := count("SELECT count(*) FROM audit_event WHERE actor_kind = 'agent' AND action = 'agent.call.get_version' AND space_id = ?", anna.scope.SpaceID()); n != 1 {
		t.Errorf("%d calls audited", n)
	}

	if _, err := agents.Revoke(ctx, "anna", a.ID, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, "UPDATE agent SET revoked_at = NULL"); err == nil {
		t.Error("a revoked agent came back")
	}
	if n := count("SELECT count(*) FROM audit_event WHERE actor_kind = 'person' AND actor_id = 'anna' AND action IN ('agent.created', 'agent.revoked') AND subject_id = ?", a.ID); n != 2 {
		t.Errorf("%d changes audited", n)
	}
}

// TestCountReads checks that a page over the daily limit is refused whole and
// that a new day starts at zero.
func TestCountReads(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	ctx := t.Context()
	anna := newBook(t, s, "anna")
	spaces := space.NewService(s)
	a, _, err := agent.NewService(s, spaces, ledger.NewService(s, spaces)).Create(ctx, "anna",
		agent.Input{Name: "Reader", Grants: []agent.GrantInput{{SpaceID: anna.scope.SpaceID(), Level: agent.Read}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		day       string
		rows      int
		refused   bool
		afterward int
	}{
		{"2026-12-21", 60, false, 60}, {"2026-12-21", 41, true, 60}, {"2026-12-21", 40, false, 100},
		{"2026-12-21", 1, true, 100}, {"2026-12-22", 100, false, 100}, {"2026-12-22", 101, true, 100},
	} {
		err := s.CountReads(ctx, a.ID, anna.scope.SpaceID(), c.day, c.rows, 100)
		if errors.Is(err, agent.ErrReadLimit) != c.refused || (err != nil && !c.refused) {
			t.Errorf("%+v: %v", c, err)
		}
		var rows, days int
		if err := s.db.QueryRowContext(ctx, "SELECT sum(rows), count(*) FROM agent_read").Scan(&rows, &days); err != nil || rows != c.afterward || days != 1 {
			t.Errorf("%+v: %d rows on %d days, %v", c, rows, days, err)
		}
	}
}

// tables lists every row of the tables an agent can change by booking; the
// audit, the agent itself (last use) and the reads are left out.
func tables(t *testing.T, s *Store) []string {
	t.Helper()
	ctx := t.Context()
	names, err := s.db.QueryContext(ctx, `SELECT name FROM sqlite_schema WHERE type = 'table'
		AND name NOT IN ('audit_event', 'agent', 'agent_read') AND name NOT LIKE 'sqlite_%' ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	var all []string
	for names.Next() {
		var name string
		if err := names.Scan(&name); err != nil {
			t.Fatal(err)
		}
		all = append(all, name)
	}
	if err := names.Close(); err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, name := range all {
		rows, err := s.db.QueryContext(ctx, `SELECT * FROM "`+name+`"`)
		if err != nil {
			t.Fatal(err)
		}
		columns, _ := rows.Columns()
		for rows.Next() {
			values := make([]any, len(columns))
			pointers := make([]any, len(columns))
			for i := range values {
				pointers[i] = &values[i]
			}
			if err := rows.Scan(pointers...); err != nil {
				t.Fatal(err)
			}
			out = append(out, fmt.Sprint(name, values))
		}
		if err := rows.Close(); err != nil {
			t.Fatal(err)
		}
	}
	slices.Sort(out)
	return out
}

// TestAgentLimits books as an agent at and one step beyond each limit of its
// grant. A refused booking changes no table.
func TestAgentLimits(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	ctx := t.Context()
	b := newBook(t, s, "anna")
	spaces := space.NewService(s)
	books := ledger.NewService(s, spaces)
	agents := agent.NewService(s, spaces, books)
	books.SetLimiter(agents)
	bank, euro, other := b.account(t, ledger.Asset, "CHF"), b.account(t, ledger.Asset, "EUR"), b.account(t, ledger.Asset, "CHF")
	food, fees := b.account(t, ledger.Expense, ""), b.account(t, ledger.Expense, "")
	// An import adds "Not categorized".
	none := uuid.NewV7().String()
	if _, err := s.CreateAccount(ctx, b.scope, ledger.Operation{ID: none}, ledger.Account{ID: none, Kind: ledger.Category, Type: ledger.Expense,
		Details: ledger.Details{Name: "Not categorized"}, Version: 1, Uncategorized: true}, nil); err != nil {
		t.Fatal(err)
	}
	const perDay = 6
	bot, _, err := agents.Create(ctx, "anna", agent.Input{Name: "Bookkeeper", Grants: []agent.GrantInput{{SpaceID: b.scope.SpaceID(), Level: agent.Book,
		Accounts: []string{bank, euro}, Categories: []string{food}, Max: "100", PerDay: perDay}}})
	if err != nil {
		t.Fatal(err)
	}
	scope, _, err := agents.Scope(ctx, bot, b.scope.SpaceID(), space.Post)
	if err != nil {
		t.Fatal(err)
	}
	bookings := 0
	record := func(name, reason string, in ledger.Input) ledger.History {
		t.Helper()
		before := tables(t, s)
		h, err := books.Record(ctx, scope, uuid.New().String(), in)
		var refusal ledger.Refusal
		switch {
		case reason == "" && err != nil:
			t.Fatalf("%s: %v", name, err)
		case reason == "":
			bookings++
		case !errors.As(err, &refusal) || refusal.Reason != reason:
			t.Errorf("%s: %v, want %s", name, err, reason)
		case !slices.Equal(before, tables(t, s)):
			t.Errorf("%s: a refused booking changed the tables", name)
		}
		return h
	}

	// The largest amount, also as the sum of a split, and on a transfer.
	record("at the limit", "", ledger.Input{Kind: ledger.Spending, Date: "2026-03-02", AccountID: bank,
		Parts: []ledger.InputPart{{CategoryID: food, Amount: "60"}, {CategoryID: none, Amount: "40"}}})
	record("one cent more", "amount", spend(bank, "2026-03-02", food, "100.01"))
	record("a transfer to an account without grant", "account", ledger.Input{Kind: ledger.Transfer, Date: "2026-03-02", AccountID: bank, ToAccountID: other, Amount: "1"})
	record("an account without grant", "account", spend(other, "2026-03-02", food, "1"))
	record("a category without grant", "category", spend(bank, "2026-03-02", fees, "1"))
	record("not categorized", "", spend(bank, "2026-03-02", none, "1"))
	record("an opening balance", "kind", ledger.Input{Kind: ledger.OpeningBalance, Date: "2026-03-02", AccountID: bank, Amount: "1"})

	// Another currency needs the rate of the day.
	record("without a rate", "rate", spend(euro, "2026-03-02", food, "1"))
	if _, err := b.AddRate(ctx, b.scope, uuid.New().String(), "2026-03-01", "EUR", "CHF", "2", "Bank"); err != nil {
		t.Fatal(err)
	}
	record("converted at the limit", "", spend(euro, "2026-03-02", food, "50"))
	record("converted one cent more", "amount", spend(euro, "2026-03-02", food, "50.01"))
	record("before the rate", "rate", spend(euro, "2026-02-28", food, "1"))

	// Categorizing and reversing are bookings, too.
	open, err := b.Record(ctx, b.scope, uuid.New().String(), spend(bank, "2026-03-03", none, "100.01"))
	if err != nil {
		t.Fatal(err)
	}
	categorize := func(id, version, category string) error {
		return books.Categorize(ctx, scope, uuid.New().String(), []ledger.Categorized{{TransactionID: id, Version: version, CategoryID: category}})
	}
	if err := categorize(open.ID, open.Version, food); !errors.Is(err, ledger.ErrBeyondGrant) {
		t.Error("categorized beyond the largest amount:", err)
	}
	small, err := b.Record(ctx, b.scope, uuid.New().String(), spend(bank, "2026-03-03", none, "5"))
	if err != nil {
		t.Fatal(err)
	}
	if err := categorize(small.ID, small.Version, fees); !errors.Is(err, ledger.ErrBeyondGrant) {
		t.Error("categorized into a category without grant:", err)
	}
	if err := categorize(small.ID, small.Version, food); err != nil {
		t.Fatal(err)
	}
	bookings++
	if err := categorize(small.ID, small.Version, food); !errors.Is(err, ledger.ErrReversed) {
		t.Error("categorized an old version:", err)
	}
	theirs, err := b.Record(ctx, b.scope, uuid.New().String(), spend(other, "2026-03-03", food, "5"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := books.Delete(ctx, scope, uuid.New().String(), theirs.ID, theirs.Version); !errors.Is(err, ledger.ErrBeyondGrant) {
		t.Error("reversed on an account without grant:", err)
	}
	if _, err := books.Correct(ctx, scope, uuid.New().String(), theirs.ID, theirs.Version, spend(bank, "2026-03-03", food, "5")); !errors.Is(err, space.ErrForbidden) {
		t.Error("an agent corrected:", err)
	}

	// The number a day: the step at it books, the next is refused.
	for bookings < perDay {
		record("within the day", "", spend(bank, "2026-03-04", food, "1"))
	}
	record("one more", "per_day", spend(bank, "2026-03-04", food, "1"))
	if _, err := b.Record(ctx, b.scope, uuid.New().String(), spend(bank, "2026-03-04", food, "1")); err != nil {
		t.Error("the person is not limited:", err)
	}

	// A narrower grant counts from the next booking on.
	if _, err := agents.Change(ctx, "anna", bot.ID, bot.Version, agent.Input{Name: "Bookkeeper", Grants: []agent.GrantInput{{SpaceID: b.scope.SpaceID(), Level: agent.Read}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := books.Record(ctx, scope, uuid.New().String(), spend(bank, "2026-03-04", food, "1")); !errors.Is(err, ledger.ErrBeyondGrant) {
		t.Error("booked after the grant was narrowed:", err)
	}

	var agentEvents, authors int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM audit_event WHERE actor_kind = 'agent' AND actor_id = ? AND action NOT LIKE 'agent.%'`, bot.ID).Scan(&agentEvents); err != nil {
		t.Fatal(err)
	}
	if agentEvents != perDay+1 { // the categorization and its correction
		t.Errorf("%d audit events of the agent", agentEvents)
	}
	if err := s.db.QueryRowContext(ctx, `SELECT count(DISTINCT created_by) FROM entry`).Scan(&authors); err != nil || authors != 1 {
		t.Error("the entries are not by the person:", authors, err)
	}
}

// TestAgentOperations repeats bookings of an agent, also at the same time.
func TestAgentOperations(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	ctx := t.Context()
	b := newBook(t, s, "anna")
	spaces := space.NewService(s)
	books := ledger.NewService(s, spaces)
	agents := agent.NewService(s, spaces, books)
	books.SetLimiter(agents)
	bank, food := b.account(t, ledger.Asset, "CHF"), b.account(t, ledger.Expense, "")
	bot, _, err := agents.Create(ctx, "anna", agent.Input{Name: "Bookkeeper", Grants: []agent.GrantInput{{SpaceID: b.scope.SpaceID(), Level: agent.Book,
		Accounts: []string{bank}, Categories: []string{food}, Max: "100", PerDay: 10}}})
	if err != nil {
		t.Fatal(err)
	}
	scope, _, err := agents.Scope(ctx, bot, b.scope.SpaceID(), space.Post)
	if err != nil {
		t.Fatal(err)
	}
	op := uuid.New().String()
	in := spend(bank, "2026-03-02", food, "12.50")
	results := make([]string, 8)
	errs := make([]error, 8)
	var wg sync.WaitGroup
	for i := range results {
		wg.Go(func() {
			h, err := books.Record(ctx, scope, op, in)
			results[i], errs[i] = h.ID, err
		})
	}
	wg.Wait()
	for i := range results {
		if errs[i] != nil || results[i] != results[0] {
			t.Fatal(results, errs)
		}
	}
	replay, receipt := ledger.WithReceipt(ctx)
	if h, err := books.Record(replay, scope, op, in); err != nil || h.ID != results[0] || !receipt.Replayed {
		t.Error("repeated:", h.ID, err, receipt)
	}
	if _, err := books.Record(ctx, scope, op, spend(bank, "2026-03-02", food, "12.51")); !errors.Is(err, ledger.ErrOperation) {
		t.Error("the same operation with another input:", err)
	}
	// The person may not reuse the operation of the agent either.
	if _, err := b.Record(ctx, b.scope, op, in); !errors.Is(err, ledger.ErrOperation) {
		t.Error("the person reused the operation of the agent:", err)
	}
	var entries, counted int
	if err := s.db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM entry WHERE kind = 'expense'), (SELECT bookings FROM agent_booking)`).Scan(&entries, &counted); err != nil || entries != 1 || counted != 1 {
		t.Error(entries, counted, err)
	}
}
