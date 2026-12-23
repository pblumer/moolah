package sqlite

import (
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/pblumer/moolah/internal/identity"
	"github.com/pblumer/moolah/internal/space"
	"github.com/pblumer/moolah/internal/vault"
)

func TestSpaceRules(t *testing.T) {
	t.Parallel()
	s, err := Create(t.Context(), t.TempDir()+"/data.db", vault.DatabaseKey{1})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	details := space.Details{Name: "Home", Currency: "CHF", FiscalYearStartMonth: 1}
	private, err := space.New(space.Private, details)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"anna", "bea"} {
		first, err := space.New(space.Private, details)
		if err != nil {
			t.Fatal(err)
		}
		addPerson(t, s, id, first)
	}
	if err := s.CreateSpace(t.Context(), "anna", private); err != nil {
		t.Fatal(err)
	}

	service := space.NewService(s)
	scope, err := service.Authorize(t.Context(), "anna", private.ID, space.Manage)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Invite(t.Context(), scope, space.Viewer); !errors.Is(err, space.ErrMember) {
		t.Errorf("a private space accepted an invitation: %v", err)
	}
	shared, err := service.Create(t.Context(), "anna", space.Shared, details)
	if err != nil {
		t.Fatal(err)
	}
	if scope, err = service.Authorize(t.Context(), "anna", shared.ID, space.Manage); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Invite(t.Context(), scope, "admin"); !errors.Is(err, space.ErrMember) {
		t.Error(err)
	}
	letIn(t, service, scope, "bea", space.Viewer)
	viewer, err := service.Authorize(t.Context(), "bea", shared.ID, space.View)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Update(t.Context(), viewer, 1, details); !errors.Is(err, space.ErrForbidden) {
		t.Error(err)
	}
	if _, err := service.Invite(t.Context(), viewer, space.Owner); !errors.Is(err, space.ErrForbidden) {
		t.Error(err)
	}
	if _, err := service.Get(t.Context(), space.Scope{}); !errors.Is(err, space.ErrNotFound) {
		t.Error("the zero scope found a space", err)
	}

	// The database refuses these even if the application has a defect.
	for _, statement := range []string{
		"INSERT INTO membership VALUES ('" + private.ID + "', 'bea', 'viewer', '')",
		"UPDATE space SET kind = 'shared' WHERE id = '" + private.ID + "'",
		"UPDATE membership SET space_id = '" + private.ID + "' WHERE person_id = 'bea'",
		"UPDATE membership SET role = 'viewer' WHERE person_id = 'anna' AND space_id = '" + shared.ID + "'",
		"DELETE FROM membership WHERE person_id = 'anna' AND space_id = '" + shared.ID + "'",
		"UPDATE invitation SET ended_at = NULL, joined_by = NULL",
		"DELETE FROM invitation",
		"INSERT INTO invitation VALUES ('x', '" + shared.ID + "', 'owner', zeroblob(32), 'bea', '1', '2', NULL, NULL)",
		"INSERT INTO invitation VALUES ('x', '" + private.ID + "', 'owner', zeroblob(32), 'anna', '1', '2', NULL, NULL)",
	} {
		if _, err := s.db.ExecContext(t.Context(), statement); err == nil {
			t.Errorf("accepted: %s", statement)
		}
	}

	var n int
	if err := s.db.QueryRowContext(t.Context(), `SELECT count(*) FROM audit_event
		WHERE action = 'space.joined' AND actor_id = 'bea' AND space_id = ? AND subject_id IN (SELECT id FROM invitation WHERE joined_by = 'bea')`, shared.ID).Scan(&n); err != nil || n != 1 {
		t.Errorf("%d audit events, %v", n, err)
	}
}

// addPerson adds somebody without an invitation, also under an older schema.
func addPerson(t *testing.T, s *Store, id string, first space.Space) {
	t.Helper()
	if err := s.record(t.Context(), event{person: id, action: "person.created"}, func(tx *sql.Tx) error {
		if err := insertPerson(t.Context(), tx, identity.Person{ID: id, LoginName: id}, time.Now()); err != nil {
			return err
		}
		return insertSpace(t.Context(), tx, id, first)
	}); err != nil {
		t.Fatal(err)
	}
}

// letIn invites somebody who has an account, and they join.
func letIn(t *testing.T, spaces *space.Service, by space.Scope, person string, role space.Role) {
	t.Helper()
	token, err := spaces.Invite(t.Context(), by, role)
	if err != nil {
		t.Fatal(err)
	}
	if id, err := spaces.Join(t.Context(), person, token); err != nil || id != by.SpaceID() {
		t.Fatal(id, err)
	}
}

// setRole changes a role in one space, or in all, also of a last owner, whom
// the program does not demote.
func setRole(t *testing.T, s *Store, person string, role space.Role, spaceID string) {
	t.Helper()
	if _, err := s.db.ExecContext(t.Context(), "DROP TRIGGER IF EXISTS membership_last_owner"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(t.Context(), "UPDATE membership SET role = ? WHERE person_id = ? AND (space_id = ? OR ? = '')", role, person, spaceID, spaceID); err != nil {
		t.Fatal(err)
	}
}
