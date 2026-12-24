package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/pblumer/moolah/internal/activity"
	"github.com/pblumer/moolah/internal/agent"
	"github.com/pblumer/moolah/internal/identity"
	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/space"
)

// owner is the scope that the page asks for.
func (b book) owner(t *testing.T) space.Scope {
	t.Helper()
	scope, err := space.NewService(b.store).Authorize(t.Context(), b.scope.PersonID(), b.scope.SpaceID(), space.Manage)
	if err != nil {
		t.Fatal(err)
	}
	return scope
}

func (b book) audit(t *testing.T, e event) {
	t.Helper()
	if err := b.store.record(t.Context(), e, func(*sql.Tx) error { return nil }); err != nil {
		t.Fatal(err)
	}
}

// told describes events briefly, the oldest first.
func told(events []activity.Event) (out []string) {
	for _, e := range events {
		out = append(out, strings.Join(strings.Fields(strings.Join([]string{e.Person, e.Agent, e.Action, e.Name, e.Date, e.Month}, " ")), " "))
	}
	slices.Reverse(out)
	return out
}

func TestSpaceActivity(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	ctx := t.Context()
	anna, bea := newBook(t, s, "anna"), newBook(t, s, "bea")
	service, spaces := activity.NewService(s), space.NewService(s)
	bank, food := anna.account(t, ledger.Asset, "CHF"), anna.named(t, ledger.Expense, "Groceries")
	first, _, err := service.Space(ctx, anna.owner(t), "")
	if err != nil {
		t.Fatal(err)
	}

	// A correction is one line, a deletion another.
	h := anna.record(t, spend(bank, "2026-01-02", food, "5"))
	id := h.ID
	anna.correct(t, id, spend(bank, "2026-01-03", food, "6"))
	if _, err := anna.Delete(ctx, anna.scope, uuid.New().String(), id, anna.get(t, id).Version); err != nil {
		t.Fatal(err)
	}
	current, err := s.Account(ctx, anna.scope, bank)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateAccount(ctx, anna.scope, bank, current.Version, ledger.Details{Name: "Salary"}); err != nil {
		t.Fatal(err)
	}
	// An agent: the refusal and the booking are told once each.
	agents := agent.NewService(s, spaces, anna.Service)
	bot, _, err := agents.Create(ctx, "anna", agent.Input{Name: "Helper", Grants: []agent.GrantInput{{SpaceID: anna.scope.SpaceID(), Level: agent.Read}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := agents.Scope(ctx, bot, anna.scope.SpaceID(), space.Post); !errors.Is(err, space.ErrForbidden) {
		t.Fatal(err)
	}
	for _, call := range [][2]string{{"record_transaction", "denied"}, {"record_transaction", "success"}, {"get_month", "success"}} {
		if err := agents.Called(ctx, bot, anna.scope.SpaceID(), call[0], call[1]); err != nil {
			t.Fatal(err)
		}
	}
	// The ID of something elsewhere stays without a name.
	anna.audit(t, event{person: "anna", action: "account.changed", space: anna.scope.SpaceID(), subject: bea.named(t, ledger.Expense, "Groceries")})
	anna.audit(t, event{person: "anna", action: "space.changed", space: anna.scope.SpaceID(), subject: "bea"})
	anna.audit(t, event{person: "anna", action: "space.member_removed", space: anna.scope.SpaceID(), subject: "bea"})
	anna.audit(t, event{person: "anna", action: "unusual.fine", space: anna.scope.SpaceID(), subject: "duplicate:" + id})

	events, next, err := service.Space(ctx, anna.owner(t), "")
	if err != nil || next != "" {
		t.Fatal(next, err)
	}
	want := []string{"anna entry.posted 2026-01-02", "anna entry.corrected 2026-01-03", "anna entry.reversed 2026-01-03", "anna account.changed Salary",
		"anna Helper agent.call.record_transaction", "anna Helper agent.call.get_month", "anna account.changed", "anna space.changed",
		"anna space.member_removed bea", "anna unusual.fine 2026-01-02"}
	if got := told(events[:len(events)-len(first)]); !slices.Equal(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	for _, e := range events {
		if strings.HasPrefix(e.Action, "entry.") && e.TransactionID != id {
			t.Errorf("%s names the transaction %q", e.Action, e.TransactionID)
		}
	}

	// Only owners, no agents, and nobody else.
	if _, _, err := service.Space(ctx, anna.scope, ""); err != nil {
		t.Error("an owner whose scope was for something else:", err)
	}
	shared, err := spaces.Create(ctx, "anna", space.Shared, space.Details{Name: "Shared", Currency: "CHF", FiscalYearStartMonth: 1})
	if err != nil {
		t.Fatal(err)
	}
	owner, err := spaces.Authorize(ctx, "anna", shared.ID, space.Manage)
	if err != nil {
		t.Fatal(err)
	}
	letIn(t, spaces, owner, "bea", space.Editor)
	editor, err := spaces.Authorize(ctx, "bea", shared.ID, space.Post)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.Space(ctx, editor, ""); !errors.Is(err, space.ErrForbidden) {
		t.Error("an editor sees the page:", err)
	}
	if _, _, err := service.Space(ctx, owner, events[0].ID); !errors.Is(err, activity.ErrCursor) {
		t.Error("an event of another space is a place in this list:", err)
	}
}

// TestActivityPages reads everything page by page, also when many events have
// the same time, while new ones arrive.
func TestActivityPages(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	b := newBook(t, s, "anna")
	service := activity.NewService(s)
	for i := range 130 {
		if _, err := s.db.Exec("INSERT INTO audit_event (id, occurred_at, actor_kind, actor_id, action, outcome, space_id) VALUES (?, ?, 'person', 'anna', 'space.changed', 'success', ?)",
			fmt.Sprintf("many-%d", i), fmt.Sprintf("2030-01-01T00:00:0%d.000000Z", i/60), b.scope.SpaceID()); err != nil {
			t.Fatal(err)
		}
	}
	seen, pages := map[string]bool{}, 0
	var last activity.Event
	for after := ""; ; pages++ {
		events, next, err := service.Space(t.Context(), b.owner(t), after)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range events {
			if seen[e.ID] || last.ID != "" && e.At.After(last.At) {
				t.Errorf("%s twice or out of order", e.ID)
			}
			seen[e.ID], last = true, e
		}
		if after = next; after == "" {
			break
		}
		if len(events) != 50 {
			t.Errorf("a page with %d events", len(events))
		}
		b.audit(t, event{person: "anna", action: "space.changed", space: b.scope.SpaceID()})
	}
	var all int
	if err := s.db.QueryRow("SELECT count(*) FROM audit_event WHERE id LIKE 'many-%'").Scan(&all); err != nil {
		t.Fatal(err)
	}
	for i := range all {
		if !seen[fmt.Sprintf("many-%d", i)] {
			t.Errorf("many-%d is missing", i)
		}
	}
	if pages != 2 {
		t.Errorf("%d further pages", pages)
	}
}

func TestPersonActivity(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	ctx := t.Context()
	anna, bea := newBook(t, s, "anna"), newBook(t, s, "bea")
	service := activity.NewService(s)
	own := func(person string) []string {
		t.Helper()
		events, _, err := service.Own(ctx, person, "")
		if err != nil {
			t.Fatal(err)
		}
		return told(events)
	}
	before := len(own("anna"))
	quiet := own("bea")

	if err := s.AuditRefusedSignIn(ctx, "anna"); err != nil {
		t.Fatal(err)
	}
	if err := s.AuditRefusedSignIn(ctx, ""); err != nil { // of nobody
		t.Fatal(err)
	}
	if err := s.SetPassword(ctx, "anna", "x"); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateSession(ctx, identity.Session{ID: "one", PersonID: "anna", Device: "Firefox, Linux", Door: identity.Local}, "x", identity.TokenHash{}, time.Time{}); err != nil {
		t.Fatal(err)
	}
	agents := agent.NewService(s, space.NewService(s), anna.Service)
	bot, _, err := agents.Create(ctx, "anna", agent.Input{Name: "Helper", Grants: []agent.GrantInput{{SpaceID: anna.scope.SpaceID(), Level: agent.Read}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := agents.Scope(ctx, bot, bea.scope.SpaceID(), space.View); !errors.Is(err, space.ErrNotFound) {
		t.Fatal(err)
	}
	want := []string{"session.created", "person.password_reset", "anna session.created Firefox, Linux", "anna agent.created Helper", "anna Helper agent.scope"}
	if got := own("anna")[before:]; !slices.Equal(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	if got := own("bea"); !slices.Equal(got, quiet) {
		t.Errorf("bea learns %q", got)
	}
	events, _, err := service.Own(ctx, "anna", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.Own(ctx, "bea", events[0].ID); !errors.Is(err, activity.ErrCursor) {
		t.Error("an event of anna is a place in the list of bea:", err)
	}
}

// Every page starts at the index instead of sorting the whole trail, and
// nothing in it reads a whole table.
func TestActivityUsesIndex(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	rows, err := s.db.QueryContext(context.Background(), "EXPLAIN QUERY PLAN "+spaceActivity+
		" WHERE e.space_id = ?1 AND NOT "+saidAlready+" AND (e.occurred_at, e.id) < (?3, ?4) ORDER BY e.occurred_at DESC, e.id DESC LIMIT ?2", "x", 51, "x", "x")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var plan []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
	}
	text := strings.Join(plan, "\n")
	if err := rows.Err(); err != nil || !strings.Contains(text, "SEARCH e USING INDEX audit_event_space (space_id=? AND (occurred_at,id)<(?,?))") ||
		!strings.Contains(text, "SEARCH n USING INDEX entry_transaction") ||
		strings.Contains(text, "SCAN") || strings.Contains(text, "TEMP B-TREE FOR") {
		t.Errorf("%v\n%s", err, text)
	}
}
