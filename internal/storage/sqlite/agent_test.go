package sqlite

import (
	"errors"
	"testing"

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
