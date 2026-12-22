package sqlite

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"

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
