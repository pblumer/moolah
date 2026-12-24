package sqlite

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/pblumer/moolah/internal/backup"
	"github.com/pblumer/moolah/internal/identity"
)

// TestBackupRecord checks what is stored; when backups are made is tested in
// internal/backup.
func TestBackupRecord(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	newBook(t, s, "anna")
	newBook(t, s, "bea")
	s.must(t, "INSERT INTO administrator VALUES (1, 'anna')")
	at := func(hour int) time.Time { return time.Date(2026, 1, 1, hour, 0, 0, 0, time.UTC) }
	record := func() *backup.Record {
		t.Helper()
		r, err := s.BackupsFor(t.Context(), "anna")
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	ok := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	if r := record(); r != nil {
		t.Fatal(r)
	}
	plan := backup.Plan{Folder: "/a", Days: 1, Keep: 3}
	if _, err := s.BackupsFor(t.Context(), "bea"); !errors.Is(err, identity.ErrNotAdministrator) {
		t.Error(err)
	}
	if err := s.SaveBackupPlan(t.Context(), "bea", plan); !errors.Is(err, identity.ErrNotAdministrator) {
		t.Error(err)
	}
	ok(s.SaveBackupPlan(t.Context(), "anna", plan))
	f := backup.File{Folder: "/a", Name: "x", Started: at(1)}
	ok(s.StartBackup(t.Context(), f))
	if r := record(); !reflect.DeepEqual(r, &backup.Record{Plan: plan, Files: []backup.File{f}}) {
		t.Errorf("%+v", r)
	}

	// The same failure is told once, unless a person asked.
	ok(s.FailBackup(t.Context(), "", at(2), backup.Full))
	ok(s.FailBackup(t.Context(), "", at(3), backup.Full))
	ok(s.FailBackup(t.Context(), "anna", at(4), backup.Full))
	if r := record(); r.Failure != backup.Full || !r.Failed.Equal(at(2)) {
		t.Errorf("%+v", r)
	}
	f.Made, f.Size = at(5), 7
	ok(s.FinishBackup(t.Context(), "anna", f))
	if r := record(); !reflect.DeepEqual(r, &backup.Record{Plan: plan, Succeeded: at(5), Files: []backup.File{f}}) {
		t.Errorf("%+v", r)
	}
	if err := s.FinishBackup(t.Context(), "", backup.File{Folder: "/a", Name: "y"}); err == nil {
		t.Error("a backup that never started")
	}

	plan.Days = 7
	ok(s.SaveBackupPlan(t.Context(), "anna", plan))
	if r := record(); !r.Succeeded.Equal(at(5)) || r.Days != 7 {
		t.Errorf("%+v", r)
	}
	plan.Folder = "/b"
	ok(s.SaveBackupPlan(t.Context(), "anna", plan))
	if r := record(); !r.Succeeded.IsZero() || len(r.Files) != 1 {
		t.Errorf("%+v", r)
	}
	ok(s.ForgetBackup(t.Context(), f))
	if r := record(); len(r.Files) != 0 {
		t.Errorf("%+v", r)
	}

	rows, err := s.db.Query("SELECT coalesce(actor_id, '') || ' ' || action || ' ' || outcome FROM audit_event WHERE action LIKE 'backup.%' ORDER BY id")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var got []string
	for rows.Next() {
		var one string
		ok(rows.Scan(&one))
		got = append(got, one)
	}
	want := []string{"anna backup.plan_changed success", " backup.made failure", "anna backup.made failure", "anna backup.made success",
		"anna backup.plan_changed success", "anna backup.plan_changed success"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%q", got)
	}
}
