package sqlite

import (
	"errors"
	"testing"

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
		if err := s.CreatePerson(t.Context(), "", identity.Person{ID: id, LoginName: id}, first); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.CreatePerson(t.Context(), "", identity.Person{ID: "other", LoginName: "anna"}, private); !errors.Is(err, identity.ErrNameTaken) {
		t.Error(err)
	}
	if err := s.CreateSpace(t.Context(), "anna", private); err != nil {
		t.Fatal(err)
	}

	service := space.NewService(s)
	scope, err := service.Authorize(t.Context(), "anna", private.ID, space.Manage)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.AddMember(t.Context(), scope, "bea", space.Viewer); !errors.Is(err, space.ErrMember) {
		t.Errorf("a private space accepted a second member: %v", err)
	}
	shared, err := service.Create(t.Context(), "anna", space.Shared, details)
	if err != nil {
		t.Fatal(err)
	}
	if scope, err = service.Authorize(t.Context(), "anna", shared.ID, space.Manage); err != nil {
		t.Fatal(err)
	}
	if err := service.AddMember(t.Context(), scope, "bea", "admin"); !errors.Is(err, space.ErrMember) {
		t.Error(err)
	}
	if err := service.AddMember(t.Context(), scope, "bea", space.Viewer); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"bea", "nobody"} {
		if err := service.AddMember(t.Context(), scope, id, space.Owner); !errors.Is(err, space.ErrMember) {
			t.Errorf("%s: %v", id, err)
		}
	}
	viewer, err := service.Authorize(t.Context(), "bea", shared.ID, space.View)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Update(t.Context(), viewer, 1, details); !errors.Is(err, space.ErrForbidden) {
		t.Error(err)
	}
	if err := service.AddMember(t.Context(), viewer, "bea", space.Owner); !errors.Is(err, space.ErrForbidden) {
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
	} {
		if _, err := s.db.ExecContext(t.Context(), statement); err == nil {
			t.Errorf("accepted: %s", statement)
		}
	}

	var n int
	if err := s.db.QueryRowContext(t.Context(), `SELECT count(*) FROM audit_event
		WHERE action = 'space.member_added' AND actor_id = 'anna' AND space_id = ? AND subject_id = 'bea'`, shared.ID).Scan(&n); err != nil || n != 1 {
		t.Errorf("%d audit events, %v", n, err)
	}
}
