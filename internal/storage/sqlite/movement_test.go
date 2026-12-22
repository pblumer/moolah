package sqlite

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"uuid"

	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/space"
)

// household has a private space of Anna and a shared one, in which Ben is an
// editor. Both people see the shared space through their own scope.
type household struct {
	store             *Store
	private, shared   book // as Anna
	ben               book // the shared space as Ben
	bank, joint, euro string
}

func newHousehold(t *testing.T) household {
	t.Helper()
	s, _, _ := newStore(t)
	private := newBook(t, s, "anna")
	newBook(t, s, "ben")
	spaces := space.NewService(s)
	created, err := spaces.Create(t.Context(), "anna", space.Shared, space.Details{Name: "Home", Currency: "CHF", FiscalYearStartMonth: 1})
	if err != nil {
		t.Fatal(err)
	}
	admin, err := spaces.Authorize(t.Context(), "anna", created.ID, space.Manage)
	if err != nil {
		t.Fatal(err)
	}
	if err := spaces.AddMember(t.Context(), admin, "ben", space.Editor); err != nil {
		t.Fatal(err)
	}
	h := household{store: s, private: private, shared: openBook(t, s, "anna", created.ID), ben: openBook(t, s, "ben", created.ID)}
	h.bank, h.joint = h.private.account(t, ledger.Asset, "CHF"), h.shared.account(t, ledger.Asset, "CHF")
	h.euro = h.shared.account(t, ledger.Asset, "EUR")
	return h
}

func movement(kind ledger.EntryKind, account, date, amount string) ledger.Input {
	return ledger.Input{Kind: kind, AccountID: account, Date: ledger.Date(date), Amount: amount}
}

func (h household) both(amount string) ledger.Input {
	in := movement(ledger.Sent, h.bank, "2026-01-05", amount)
	in.OtherSpaceID, in.OtherAccountID = h.shared.scope.SpaceID(), h.joint
	return in
}

func (b book) get(t *testing.T, id string) ledger.History {
	t.Helper()
	got, err := b.Transaction(t.Context(), b.scope, id)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func (b book) correct(t *testing.T, id string, in ledger.Input) ledger.History {
	t.Helper()
	got, err := b.Correct(t.Context(), b.scope, uuid.New().String(), id, b.get(t, id).Transaction.Version, in)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// expect checks balance, number of transactions and the state of the newest.
func (b book) expect(t *testing.T, step, account, balance string, count int, state ledger.LinkState) {
	t.Helper()
	list := b.list(t, account, false)
	if len(list) != count || count > 0 && (list[0].Balance.Decimal() != balance || list[0].Link != state) {
		t.Errorf("%s: %+v, want %d with %s %s", step, list, count, balance, state)
	}
}

func TestMovementOnBothSides(t *testing.T) {
	t.Parallel()
	h := newHousehold(t)
	op := uuid.New().String()
	sent, err := h.private.Record(t.Context(), h.private.scope, op, h.both("1500"))
	if err != nil || sent.Link != ledger.Linked || sent.Other == nil || sent.Other.SpaceID != h.shared.scope.SpaceID() || !sent.Other.CanChange {
		t.Fatalf("%+v %v", sent, err)
	}
	if again, err := h.private.Record(t.Context(), h.private.scope, op, h.both("1500")); err != nil || again.ID != sent.ID {
		t.Error("repeated command:", again, err)
	}
	received := sent.Other.TransactionID
	h.private.expect(t, "recorded", h.bank, "-1500.00", 1, ledger.Linked)
	h.shared.expect(t, "recorded", h.joint, "1500.00", 1, ledger.Linked)
	for b, want := range map[book][2]string{h.private: {"1500.00", "0.00"}, h.shared: {"0.00", "1500.00"}} {
		totals, err := b.Month(t.Context(), b.scope, "2026-01")
		if err != nil || len(totals.Unconverted) != 0 || totals.Sent.Decimal() != want[0] || totals.Received.Decimal() != want[1] ||
			totals.Income.Sign() != 0 || totals.Expenses.Sign() != 0 || len(totals.Categories) != 0 {
			t.Errorf("%+v %v", totals, err)
		}
	}

	// Equal fields stay equal; the account belongs to one side only.
	h.private.correct(t, sent.ID, movement(ledger.Sent, h.bank, "2026-01-06", "1600"))
	if got := h.shared.get(t, received); got.Amount.Decimal() != "1600.00" || got.Date != "2026-01-06" || got.AccountID != h.joint || got.Link != ledger.Linked || len(got.Versions) != 2 {
		t.Errorf("%+v", got)
	}
	cash := h.shared.account(t, ledger.Asset, "CHF")
	h.shared.correct(t, received, movement(ledger.Received, cash, "2026-01-06", "1600"))
	if got := h.private.get(t, sent.ID); len(got.Versions) != 2 || got.Link != ledger.Linked {
		t.Errorf("the other account is none of its business: %+v", got)
	}
	h.shared.correct(t, received, movement(ledger.Received, h.joint, "2026-01-07", "1700"))
	h.private.expect(t, "corrected from the other side", h.bank, "-1700.00", 1, ledger.Linked)

	// An account of another currency cannot take the same amount.
	if _, err := h.shared.Correct(t.Context(), h.shared.scope, uuid.New().String(), received, h.shared.get(t, received).Transaction.Version,
		movement(ledger.Received, h.euro, "2026-01-07", "1700")); !errors.Is(err, ledger.ErrTransaction) {
		t.Error(err)
	}

	gone, err := h.shared.Delete(t.Context(), h.shared.scope, uuid.New().String(), received, h.shared.get(t, received).Transaction.Version)
	if err != nil || !gone.Deleted || gone.Other != nil || gone.Link != "" {
		t.Errorf("%+v %v", gone, err)
	}
	h.private.expect(t, "deleted", h.bank, "", 0, "")
	h.shared.expect(t, "deleted", h.joint, "", 0, "")
}

// Ben has no access to the private space of Anna.
func TestMovementWithOneSide(t *testing.T) {
	t.Parallel()
	h := newHousehold(t)
	sent := h.private.record(t, h.both("100"))
	received := sent.Other.TransactionID
	if got := h.ben.get(t, received); got.Link != ledger.Linked || got.Other != nil {
		t.Fatalf("%+v", got)
	}
	if _, err := h.ben.Disconnect(t.Context(), h.ben.scope, uuid.New().String(), received, received); !errors.Is(err, space.ErrForbidden) {
		t.Error(err)
	}
	if list, err := h.ben.Candidates(t.Context(), h.ben.scope, received); err != nil || len(list) != 0 {
		t.Error(list, err)
	}

	// He changes only his side, and Anna sees that.
	h.ben.correct(t, received, movement(ledger.Received, h.joint, "2026-01-05", "90"))
	h.private.expect(t, "other side corrected", h.bank, "-100.00", 1, ledger.LinkReversed)
	h.shared.expect(t, "own side corrected", h.joint, "90.00", 1, ledger.LinkOpen)

	// Anna links again. The difference needs a confirmation.
	list, err := h.private.Candidates(t.Context(), h.private.scope, sent.ID)
	if err != nil || len(list) != 1 || list[0].ID != received || list[0].SpaceID != h.shared.scope.SpaceID() || list[0].AccountName != "test" {
		t.Fatal(list, err)
	}
	connect := func(confirmed bool) error {
		_, err := h.private.Connect(t.Context(), h.private.scope, uuid.New().String(), sent.ID, h.private.get(t, sent.ID).Transaction.Version,
			list[0].SpaceID, list[0].ID, list[0].Version, confirmed)
		return err
	}
	if err := connect(false); !errors.Is(err, ledger.ErrDiffers) {
		t.Error(err)
	}
	if err := connect(true); err != nil {
		t.Error(err)
	}
	if err := connect(true); !errors.Is(err, ledger.ErrReversed) {
		t.Error("linked twice:", err)
	}
	h.private.expect(t, "linked again", h.bank, "-100.00", 1, ledger.Linked)

	// Amounts that differ stay apart, equal dates move together.
	h.private.correct(t, sent.ID, movement(ledger.Sent, h.bank, "2026-01-08", "95"))
	if got := h.shared.get(t, received); got.Amount.Decimal() != "90.00" || got.Date != "2026-01-08" || got.Link != ledger.Linked {
		t.Errorf("%+v", got)
	}

	current := h.ben.get(t, received).Transaction.Version
	if _, err := h.ben.Delete(t.Context(), h.ben.scope, uuid.New().String(), received, current); err != nil {
		t.Fatal(err)
	}
	h.private.expect(t, "other side deleted", h.bank, "-95.00", 1, ledger.LinkReversed)
	h.shared.expect(t, "own side deleted", h.joint, "", 0, "")
	if _, err := h.private.Delete(t.Context(), h.private.scope, uuid.New().String(), sent.ID, h.private.get(t, sent.ID).Transaction.Version); err != nil {
		t.Error("the remaining side cannot be deleted:", err)
	}
}

func TestConnectMovements(t *testing.T) {
	t.Parallel()
	h := newHousehold(t)
	sent := h.private.record(t, movement(ledger.Sent, h.bank, "2026-01-05", "50"))
	h.private.expect(t, "alone", h.bank, "-50.00", 1, ledger.LinkOpen)
	far := h.ben.record(t, movement(ledger.Received, h.joint, "2026-03-05", "50"))
	near := h.ben.record(t, movement(ledger.Received, h.joint, "2026-01-06", "51"))
	exact := h.ben.record(t, movement(ledger.Received, h.joint, "2026-01-05", "50"))
	h.ben.record(t, movement(ledger.Sent, h.joint, "2026-01-05", "50"))
	list, err := h.private.Candidates(t.Context(), h.private.scope, sent.ID)
	var ids []string
	for _, c := range list {
		ids = append(ids, c.ID)
	}
	if err != nil || !slices.Equal(ids, []string{exact.ID, far.ID, near.ID}) {
		t.Fatal(list, err)
	}
	op := uuid.New().String()
	for range 2 {
		got, err := h.private.Connect(t.Context(), h.private.scope, op, sent.ID, sent.ID, h.shared.scope.SpaceID(), exact.ID, exact.ID, false)
		if err != nil || got.Link != ledger.Linked || got.Other.TransactionID != exact.ID {
			t.Fatal(got, err)
		}
	}
	second := h.private.record(t, movement(ledger.Sent, h.bank, "2026-01-05", "50"))
	if list, err := h.private.Candidates(t.Context(), h.private.scope, second.ID); err != nil || len(list) != 2 {
		t.Error("linked movements are no candidates:", list, err)
	}
	link := func(own, other, otherSpace string) error {
		_, err := h.private.Connect(t.Context(), h.private.scope, uuid.New().String(), own, own, otherSpace, other, other, true)
		return err
	}
	shared, mine := h.shared.scope.SpaceID(), h.private.scope.SpaceID()
	expense := h.private.record(t, spend(h.bank, "2026-01-05", h.private.named(t, ledger.Expense, "Fees"), "50"))
	back := h.private.record(t, movement(ledger.Received, h.bank, "2026-01-05", "50"))
	for name, c := range map[string]struct {
		err, want error
	}{
		"taken":          {link(second.ID, exact.ID, shared), ledger.ErrReversed},
		"own space":      {link(second.ID, back.ID, mine), ledger.ErrTransaction},
		"same direction": {link(back.ID, exact.ID, shared), ledger.ErrTransaction},
		"expense":        {link(expense.ID, far.ID, shared), ledger.ErrTransaction},
		"wrong space":    {link(second.ID, far.ID, mine), ledger.ErrNotFound},
		"unknown space":  {link(second.ID, far.ID, uuid.New().String()), space.ErrNotFound},
	} {
		if !errors.Is(c.err, c.want) {
			t.Errorf("%s: %v", name, c.err)
		}
	}
	for range 2 {
		got, err := h.private.Disconnect(t.Context(), h.private.scope, uuid.New().String(), sent.ID, sent.ID)
		if err != nil || got.Link != ledger.LinkOpen || got.Other != nil {
			t.Fatal(got, err)
		}
	}
	if err := link(sent.ID, far.ID, shared); err != nil {
		t.Error("link after a wrong one:", err)
	}
	// Somebody who may only view the other space gets no candidates.
	if _, err := h.store.db.Exec("UPDATE membership SET role = 'viewer' WHERE person_id = 'anna' AND space_id = ?", shared); err != nil {
		t.Fatal(err)
	}
	if list, err := h.private.Candidates(t.Context(), h.private.scope, second.ID); err != nil || len(list) != 0 {
		t.Error("candidates for a viewer:", list, err)
	}
}

func TestRefusedMovements(t *testing.T) {
	t.Parallel()
	h := newHousehold(t)
	with := func(change func(*ledger.Input)) ledger.Input {
		in := h.both("10")
		change(&in)
		return in
	}
	stranger := newBook(t, h.store, "eve")
	foreign := stranger.account(t, ledger.Asset, "CHF")
	for name, c := range map[string]struct {
		in   ledger.Input
		want error
	}{
		"own space":         {with(func(i *ledger.Input) { i.OtherSpaceID, i.OtherAccountID = h.private.scope.SpaceID(), h.bank }), ledger.ErrTransaction},
		"foreign space":     {with(func(i *ledger.Input) { i.OtherSpaceID, i.OtherAccountID = stranger.scope.SpaceID(), foreign }), space.ErrNotFound},
		"account elsewhere": {with(func(i *ledger.Input) { i.OtherAccountID = foreign }), ledger.ErrAccount},
		"other currency":    {with(func(i *ledger.Input) { i.OtherAccountID = h.euro }), ledger.ErrTransaction},
		"half":              {with(func(i *ledger.Input) { i.OtherAccountID = "" }), ledger.ErrTransaction},
		"transfer":          {with(func(i *ledger.Input) { i.Kind, i.ToAccountID = ledger.Transfer, h.bank }), ledger.ErrTransaction},
		"negative":          {with(func(i *ledger.Input) { i.Amount = "-1" }), ledger.ErrPostings},
	} {
		if _, err := h.private.Record(t.Context(), h.private.scope, uuid.New().String(), c.in); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A viewer of the other space may not post there.
	if _, err := h.store.db.Exec("UPDATE membership SET role = 'viewer' WHERE person_id = 'anna' AND space_id = ?", h.shared.scope.SpaceID()); err != nil {
		t.Fatal(err)
	}
	if _, err := h.private.Record(t.Context(), h.private.scope, uuid.New().String(), h.both("10")); !errors.Is(err, space.ErrForbidden) {
		t.Error(err)
	}
	h.private.expect(t, "refused", h.bank, "", 0, "")
	h.shared.expect(t, "refused", h.joint, "", 0, "")
}

// TestMovementFailures lets every single write fail once. Neither side may
// then have changed.
func TestMovementFailures(t *testing.T) {
	t.Parallel()
	h := newHousehold(t)
	sent := h.private.record(t, h.both("10"))
	tables := []string{"operation", "entry", "posting", "movement_link", "audit_event"}
	counts := func() (out [5]int) {
		for i, table := range tables {
			if err := h.store.db.QueryRow("SELECT count(*) FROM " + table).Scan(&out[i]); err != nil {
				t.Fatal(err)
			}
		}
		return out
	}
	for name, run := range map[string]func() error{
		"record": func() error {
			_, err := h.private.Record(t.Context(), h.private.scope, uuid.New().String(), h.both("10"))
			return err
		},
		"correct": func() error {
			_, err := h.private.Correct(t.Context(), h.private.scope, uuid.New().String(), sent.ID, h.private.get(t, sent.ID).Transaction.Version,
				movement(ledger.Sent, h.bank, "2026-01-05", fmt.Sprint(20+counts()[1])))
			return err
		},
	} {
		failures := 0
		for i, table := range tables {
			for row := 0; ; row++ {
				before := counts()
				trigger := fmt.Sprintf(`CREATE TRIGGER fail AFTER INSERT ON %s WHEN (SELECT count(*) FROM %s) > %d
					BEGIN SELECT RAISE(ABORT, 'simulated'); END`, table, table, before[i]+row)
				if _, err := h.store.db.Exec(trigger); err != nil {
					t.Fatal(err)
				}
				err := run()
				if _, drop := h.store.db.Exec("DROP TRIGGER fail"); drop != nil {
					t.Fatal(drop)
				}
				if err == nil {
					break // this command writes fewer rows
				}
				failures++
				if after := counts(); after != before {
					t.Fatalf("%s: row %d of %s failed and left %v, before %v", name, row, table, after, before)
				}
			}
		}
		if failures < 10 {
			t.Errorf("%s: only %d failures", name, failures)
		}
	}
}

func TestLinkTriggers(t *testing.T) {
	t.Parallel()
	h := newHousehold(t)
	sent := h.private.record(t, h.both("10"))
	received := sent.Other.TransactionID
	free := h.private.record(t, movement(ledger.Sent, h.bank, "2026-01-05", "10"))
	back := h.private.record(t, movement(ledger.Received, h.bank, "2026-01-05", "10"))
	link := func(a, b string) string {
		return fmt.Sprintf("INSERT INTO movement_link (id, sent_id, received_id, created_by, created_at) VALUES ('x', '%s', '%s', 'anna', '')", a, b)
	}
	for _, statement := range []string{
		link(free.ID, received), link(free.ID, back.ID), link(back.ID, sent.ID), link(free.ID, "?"),
		"DELETE FROM movement_link",
		"UPDATE movement_link SET received_id = '" + back.ID + "'",
		"UPDATE movement_link SET ended_at = ''",
	} {
		if _, err := h.store.db.Exec(statement); err == nil {
			t.Errorf("accepted: %s", statement)
		}
	}
}
