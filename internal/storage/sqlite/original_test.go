package sqlite

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/pblumer/moolah/internal/activity"
	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/space"
)

// keep changes the setting of the space.
func (b book) keep(t *testing.T, s *Store, keep bool) {
	t.Helper()
	spaces := space.NewService(s)
	current, err := spaces.Get(t.Context(), b.scope)
	if err != nil {
		t.Fatal(err)
	}
	current.KeepOriginals = keep
	if changed, err := spaces.Update(t.Context(), b.scope, current.Version, current.Details); err != nil || changed.KeepOriginals != keep {
		t.Fatal(changed, err)
	}
}

func (b book) original(t *testing.T, r ledger.Review) []byte {
	t.Helper()
	content, format, err := b.Original(t.Context(), b.scope, r.ID)
	if errors.Is(err, ledger.ErrNoOriginal) {
		err = nil
	} else if format != "csv" {
		t.Error(format)
	}
	if err != nil {
		t.Fatal(err)
	}
	now, err := b.Import(t.Context(), b.scope, r.ID)
	if err != nil || now.OriginalSize != len(content) {
		t.Errorf("size %d, want %d, %v", now.OriginalSize, len(content), err)
	}
	return content
}

func TestOriginals(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	b := newBook(t, s, "anna")
	bank, other := b.account(t, ledger.Asset, "CHF"), b.account(t, ledger.Asset, "CHF")
	one, two := file(payment{"2026-01-01", "-1", "X", ""}), file(payment{"2026-01-02", "-2", "Y", ""})
	stored := func() (n int) {
		t.Helper()
		if err := s.db.QueryRow("SELECT count(*) FROM original").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	before := b.prepare(t, bank, one, columns(false))
	if b.original(t, before) != nil || stored() != 0 {
		t.Error("a file was kept without being asked")
	}
	b.keep(t, s, true)
	if stored() != 0 {
		t.Error("the setting invented a file")
	}

	// The same file for two accounts is stored once and goes with the last draft.
	first, second := b.prepare(t, bank, two, columns(false)), b.prepare(t, other, two, columns(false))
	if !bytes.Equal(b.original(t, first), two) || !bytes.Equal(b.original(t, second), two) || stored() != 1 {
		t.Error("not kept once")
	}
	if err := b.DiscardImport(t.Context(), b.scope, first.ID, first.Token); err != nil || stored() != 1 {
		t.Error(err, stored())
	}
	if err := b.DiscardImport(t.Context(), b.scope, second.ID, second.Token); err != nil || stored() != 0 {
		t.Error("the file of a discarded draft is still there", err)
	}

	// Booking, undoing and the setting do not touch it; deleting leaves the rest.
	booked := b.commit(t, b.prepare(t, bank, two, columns(false)))
	b.keep(t, s, false)
	if !bytes.Equal(b.original(t, booked), two) {
		t.Error("switching off removed a file")
	}
	if err := b.DeleteOriginal(t.Context(), b.scope, booked.ID); err != nil {
		t.Fatal(err)
	}
	if b.original(t, booked) != nil || b.balance(t, bank) != "-2.00" {
		t.Error("wrong after deleting the file", b.balance(t, bank))
	}
	if err := b.DeleteOriginal(t.Context(), b.scope, booked.ID); !errors.Is(err, ledger.ErrNoOriginal) {
		t.Error(err)
	}
	if r := b.prepare(t, other, two, columns(false)); b.original(t, r) != nil {
		t.Error("kept although switched off")
	}

	// Another space neither sees nor deletes the file.
	b.keep(t, s, true)
	mine := b.prepare(t, bank, file(payment{"2026-01-03", "-3", "Z", ""}), columns(false))
	bea := newBook(t, s, "bea")
	if _, _, err := bea.Original(t.Context(), bea.scope, mine.ID); !errors.Is(err, ledger.ErrImport) {
		t.Error(err)
	}
	if err := bea.DeleteOriginal(t.Context(), bea.scope, mine.ID); !errors.Is(err, ledger.ErrImport) {
		t.Error(err)
	}
	if err := bea.DeleteOriginals(t.Context(), bea.scope); err != nil || stored() != 1 {
		t.Error(err, stored())
	}
	if err := b.DeleteOriginals(t.Context(), b.scope); err != nil || stored() != 0 {
		t.Error(err, stored())
	}
	var events int
	if err := s.db.QueryRow("SELECT count(*) FROM audit_event WHERE action IN ('import.original_deleted', 'space.originals_deleted')").Scan(&events); err != nil || events != 3 {
		t.Error(events, err)
	}
}

func TestOriginalTriggers(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	b := newBook(t, s, "anna")
	b.keep(t, s, true)
	b.prepare(t, b.account(t, ledger.Asset, "CHF"), file(payment{"2026-01-01", "-1", "X", ""}), columns(false))
	insert := "INSERT INTO original SELECT '%s', randomblob(32), 1, x'00'"
	for want, statement := range map[string]string{
		"cannot change":        "UPDATE original SET content = zeroblob(size)",
		"belongs to an import": fmt.Sprintf(insert, b.scope.SpaceID()),
		"not kept":             fmt.Sprintf(insert, newBook(t, s, "bea").scope.SpaceID()),
	} {
		if _, err := s.db.Exec(statement); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v, want %q", err, want)
		}
	}
}

func TestKeptUntil(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		booked, zone string
		months       int
		want         ledger.Date
	}{
		{"2026-01-15T12:00:00Z", "UTC", 3, "2026-04-15"},
		{"2026-11-30T12:00:00Z", "UTC", 3, "2027-02-28"},
		{"2027-11-30T12:00:00Z", "UTC", 3, "2028-02-29"},
		{"2028-02-29T12:00:00Z", "UTC", 12, "2029-02-28"},
		{"2026-10-01T12:00:00Z", "UTC", 24, "2028-10-01"},
		{"2026-02-28T23:30:00Z", "Europe/Zurich", 3, "2026-06-01"}, // already March there
		{"2026-03-01T00:30:00Z", "America/New_York", 3, "2026-05-28"},
	} {
		booked, err := time.Parse(time.RFC3339, c.booked)
		if err != nil {
			t.Fatal(err)
		}
		until := ledger.KeptUntil(booked, c.zone, c.months)
		if until != c.want {
			t.Errorf("%s %s %d: %s, want %s", c.booked, c.zone, c.months, until, c.want)
		}
		zone, err := time.LoadLocation(c.zone)
		if err != nil {
			t.Fatal(err)
		}
		day, err := time.ParseInLocation(time.DateOnly, string(until), zone)
		if err != nil {
			t.Fatal(err)
		}
		if ledger.KeptTooLong(until, c.zone, day.Add(-time.Second)) || !ledger.KeptTooLong(until, c.zone, day) {
			t.Errorf("%s: not deleted exactly on the day", until)
		}
	}
	if ledger.KeptTooLong("", "UTC", time.Now()) {
		t.Error("a file without a day is deleted")
	}
}

func TestDeleteExpired(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	ctx := t.Context()
	b, other := newBook(t, s, "anna"), newBook(t, s, "bea")
	if _, err := s.db.Exec("UPDATE person SET time_zone = 'Pacific/Auckland' WHERE id = 'anna'"); err != nil {
		t.Fatal(err)
	}
	months := func(b book, n int) {
		t.Helper()
		spaces := space.NewService(s)
		current, err := spaces.Get(ctx, b.scope)
		if err != nil {
			t.Fatal(err)
		}
		current.KeepMonths = n
		if changed, err := spaces.Update(ctx, b.scope, current.Version, current.Details); err != nil || changed.KeepMonths != n {
			t.Fatal(changed, err)
		}
	}
	until := func(b book, id string) ledger.Date {
		t.Helper()
		im, err := b.Import(ctx, b.scope, id)
		if err != nil {
			t.Fatal(err)
		}
		list, err := b.Imports(ctx, b.scope)
		if err != nil {
			t.Fatal(err)
		}
		for _, one := range list {
			if one.ID == id && one.OriginalUntil != im.OriginalUntil {
				t.Errorf("the list says %q, the import %q", one.OriginalUntil, im.OriginalUntil)
			}
		}
		return im.OriginalUntil
	}
	stored := func(b book) (n int) {
		t.Helper()
		if err := s.db.QueryRow("SELECT count(*) FROM original WHERE space_id = ?", b.scope.SpaceID()).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	run := func(at time.Time, want int, step string) {
		t.Helper()
		if err := s.DeleteExpired(ctx, at); err != nil || stored(b) != want {
			t.Errorf("%s: %d files, want %d, %v", step, stored(b), want, err)
		}
	}
	later := time.Now().AddDate(5, 0, 0)

	b.keep(t, s, true)
	other.keep(t, s, true)
	bank, theirs := b.account(t, ledger.Asset, "CHF"), other.account(t, ledger.Asset, "CHF")
	one := file(payment{"2026-01-01", "-1", "X", ""})
	booked := b.commit(t, b.prepare(t, bank, one, columns(false)))
	kept := other.commit(t, other.prepare(t, theirs, one, columns(false)))
	if until(b, booked.ID) != "" {
		t.Error("a day although nobody chose a time")
	}
	run(later, 1, "until deleted")

	// Not before the day where the person lives, and then at once.
	months(b, 3)
	zone, err := time.LoadLocation("Pacific/Auckland")
	if err != nil {
		t.Fatal(err)
	}
	im, err := b.Import(ctx, b.scope, booked.ID)
	if err != nil {
		t.Fatal(err)
	}
	day, err := time.ParseInLocation(time.DateOnly, string(until(b, booked.ID)), zone)
	if err != nil || day.Before(im.BookedAt.AddDate(0, 3, -3)) || day.After(im.BookedAt.AddDate(0, 3, 1)) {
		t.Fatal(day, im.BookedAt, err)
	}
	run(day.Add(-time.Second), 1, "a second before the day")

	// A draft of the same file needs it, whatever the time.
	draft := b.prepare(t, b.account(t, ledger.Asset, "CHF"), one, columns(false))
	if until(b, booked.ID) != "" || until(b, draft.ID) != "" {
		t.Error("a day although there is a draft")
	}
	run(later, 1, "draft")
	if err := b.DiscardImport(ctx, b.scope, draft.ID, draft.Token); err != nil {
		t.Fatal(err)
	}

	// Switching off changes nothing about files that are there already.
	b.keep(t, s, false)
	if _, err := b.UndoImport(ctx, b.scope, uuid.New().String(), booked.ID); err != nil {
		t.Fatal(err)
	}
	run(day.Add(-time.Second), 1, "switched off and undone")
	run(day, 0, "on the day")
	run(day, 0, "again")
	if stored(other) != 1 || until(other, kept.ID) != "" {
		t.Error("a file of another space was deleted")
	}
	if b.original(t, booked) != nil {
		t.Error("the file is still there")
	}
	events, _, err := activity.NewService(s).Space(ctx, b.owner(t), "")
	if err != nil {
		t.Fatal(err)
	}
	last := events[0]
	if last.Action != "import.original_expired" || last.Person != "" || last.ImportID != booked.ID {
		t.Errorf("%+v", last)
	}
	if slices.ContainsFunc(events[1:], func(e activity.Event) bool { return e.Action == last.Action }) {
		t.Error("told twice")
	}

	// Downloads are told, and only those that gave something.
	if b.original(t, booked) != nil || other.original(t, kept) == nil {
		t.Error("wrong file")
	}
	downloads := func(b book) (n int) {
		if err := s.db.QueryRow("SELECT count(*) FROM audit_event WHERE action = 'import.original_downloaded' AND space_id = ? AND actor_id = ?",
			b.scope.SpaceID(), b.scope.PersonID()).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if downloads(b) != 0 || downloads(other) != 1 {
		t.Error("downloads", downloads(b), downloads(other))
	}
	if _, err := space.New(space.Private, space.Details{Name: "X", Currency: "CHF", FiscalYearStartMonth: 1, KeepMonths: 6}); !errors.Is(err, space.ErrInvalid) {
		t.Error(err)
	}
}
