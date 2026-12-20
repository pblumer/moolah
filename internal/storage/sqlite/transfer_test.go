package sqlite

import (
	"errors"
	"fmt"
	"testing"
	"uuid"

	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/money"
	"github.com/pblumer/moolah/internal/recurring"
)

func (b book) transfers() *recurring.Transfers { return recurring.NewTransfers(b.store, b.Service) }

func (b book) transferOverview(t *testing.T, today string) recurring.TransferOverview {
	t.Helper()
	o, err := b.transfers().Overview(t.Context(), b.scope, ledger.Date(today))
	if err != nil {
		t.Fatal(err)
	}
	return o
}

// describeTransfers lists candidates with +, confirmed ones and rejected ones
// with -, each with its due day and the number of transfers.
func describeTransfers(o recurring.TransferOverview, names map[string]string) (out []string) {
	for _, s := range o.Candidates {
		last := s.Last()
		out = append(out, fmt.Sprintf("+%s>%s %s %d", names[last.AccountID], names[last.CategoryID], s.Due, len(s.Payments)))
	}
	for _, k := range o.Confirmed {
		out = append(out, fmt.Sprintf("%s>%s %s %s %d", names[k.FromID], names[k.ToID], k.Due, k.Amount.Decimal(), len(k.Paid)))
	}
	for _, r := range o.Rejected {
		out = append(out, fmt.Sprintf("-%s>%s", names[r.FromID], names[r.ToID]))
	}
	return out
}

func TestTransfers(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	b := newBook(t, s, "anna")
	giro, card, savings := b.account(t, ledger.Asset, "CHF"), b.account(t, ledger.Liability, "CHF"), b.account(t, ledger.Asset, "CHF")
	names := map[string]string{giro: "giro", card: "card", savings: "savings"}
	food := b.account(t, ledger.Expense, "")
	payments := map[string][]string{}
	for i, m := range []string{"2026-01", "2026-02", "2026-03", "2026-04", "2026-05"} {
		payments["savings"] = append(payments["savings"], b.record(t, ledger.Input{Kind: ledger.Transfer, Date: ledger.Date(m + "-26"), AccountID: giro,
			ToAccountID: savings, Amount: "500"}).ID)
		payments["card"] = append(payments["card"], b.record(t, ledger.Input{Kind: ledger.Transfer, Date: ledger.Date(m + "-20"), AccountID: giro,
			ToAccountID: card, Amount: fmt.Sprint(300 + 17*i)}).ID)
		b.record(t, spend(card, m+"-05", food, fmt.Sprint(300+17*i)))
	}
	b.record(t, ledger.Input{Kind: ledger.Transfer, Date: "2026-03-02", AccountID: savings, ToAccountID: giro, Amount: "80"}) // once
	got := describeTransfers(b.transferOverview(t, "2026-05-31"), names)
	if fmt.Sprint(got) != "[+giro>card 2026-05-20 5 +giro>savings 2026-05-26 5]" {
		t.Fatal(got)
	}

	// The card bill is confirmed without an amount, the saving is rejected.
	transfers := b.transfers()
	if err := transfers.Add(t.Context(), b.scope, uuid.New().String(), recurring.TransferInput{State: recurring.Confirmed, FromID: giro, ToID: card,
		Interval: 1, Due: "2026-05-20", Currency: "CHF"}, payments["card"]); err != nil {
		t.Fatal(err)
	}
	reject := recurring.TransferInput{State: recurring.Rejected, FromID: giro, ToID: savings, Interval: 1, Due: "2026-05-26", Amount: "500", Currency: "CHF"}
	if err := transfers.Add(t.Context(), b.scope, uuid.New().String(), reject, payments["savings"]); err != nil {
		t.Fatal(err)
	}
	if err := transfers.Add(t.Context(), b.scope, uuid.New().String(), reject, payments["savings"][:1]); !errors.Is(err, ledger.ErrConflict) {
		t.Error("decided twice:", err)
	}
	b.record(t, ledger.Input{Kind: ledger.Transfer, Date: "2026-06-19", AccountID: giro, ToAccountID: card, Amount: "999"})
	o := b.transferOverview(t, "2026-06-30")
	if got := describeTransfers(o, names); fmt.Sprint(got) != "[giro>card 2026-05-20 0.00 6 -giro>savings]" {
		t.Error(got)
	}
	if !o.Confirmed[0].Bill() || o.Confirmed[0].Last == nil || o.Confirmed[0].Last.Date != "2026-06-19" {
		t.Errorf("%+v", o.Confirmed[0])
	}

	// Changing keeps the transfers it was based on; deleting proposes it again.
	k := o.Confirmed[0]
	if err := transfers.Change(t.Context(), b.scope, k.ID, k.Version, recurring.TransferInput{State: recurring.Confirmed, FromID: giro, ToID: card,
		Interval: 1, Due: "2026-06-21", Amount: "400", Currency: "CHF"}); err != nil {
		t.Fatal(err)
	}
	if err := transfers.Change(t.Context(), b.scope, k.ID, k.Version, recurring.TransferInput{State: recurring.Confirmed, FromID: giro, ToID: card,
		Interval: 1, Due: "2026-06-21", Amount: "400", Currency: "CHF"}); !errors.Is(err, ledger.ErrConflict) {
		t.Error("old version:", err)
	}
	o = b.transferOverview(t, "2026-06-30")
	if got := describeTransfers(o, names); fmt.Sprint(got) != "[giro>card 2026-06-21 400.00 6 -giro>savings]" {
		t.Error(got)
	}
	if err := transfers.Delete(t.Context(), b.scope, o.Rejected[0].ID, o.Rejected[0].Version); err != nil {
		t.Fatal(err)
	}
	if err := transfers.Delete(t.Context(), b.scope, o.Rejected[0].ID, o.Rejected[0].Version); !errors.Is(err, recurring.ErrTransferNotFound) {
		t.Error("deleted twice:", err)
	}
	if got := describeTransfers(b.transferOverview(t, "2026-06-30"), names); fmt.Sprint(got) != "[+giro>savings 2026-05-26 5 giro>card 2026-06-21 400.00 6]" {
		t.Error(got)
	}

	// A second decision about the same transfers gets none of them, but a card
	// bill is settled by any amount.
	if err := transfers.Add(t.Context(), b.scope, uuid.New().String(), recurring.TransferInput{State: recurring.Confirmed, FromID: giro, ToID: card,
		Interval: 1, Due: "2026-06-20", Currency: "CHF"}, nil); err != nil {
		t.Fatal(err)
	}
	o = b.transferOverview(t, "2026-06-30")
	if len(o.Confirmed) != 2 || o.Confirmed[0].Bill() == o.Confirmed[1].Bill() {
		t.Fatalf("%+v", o.Confirmed)
	}
	for _, one := range o.Confirmed {
		if one.Bill() != (one.Last == nil) || len(one.Paid) != 6 {
			t.Errorf("%+v", one)
		}
	}

	// A closed account has no proposals, and cannot get a new transfer.
	if _, err := b.SetClosed(t.Context(), b.scope, savings, 1, true, true); err != nil {
		t.Fatal(err)
	}
	o = b.transferOverview(t, "2026-06-30")
	if len(o.Candidates) != 0 {
		t.Errorf("%+v", o.Candidates)
	}
	if err := transfers.Add(t.Context(), b.scope, uuid.New().String(), recurring.TransferInput{State: recurring.Confirmed, FromID: giro, ToID: savings,
		Interval: 1, Due: "2026-06-26", Amount: "500", Currency: "CHF"}, nil); !errors.Is(err, recurring.ErrTransferInvalid) {
		t.Error("to a closed account:", err)
	}

	// Nobody else sees them, and nobody else can change them.
	other := newBook(t, s, "ben")
	if o := other.transferOverview(t, "2026-06-30"); len(o.Confirmed)+len(o.Candidates)+len(o.Rejected) > 0 {
		t.Errorf("another space sees %+v", o)
	}
	if err := other.transfers().Delete(t.Context(), other.scope, k.ID, k.Version+1); !errors.Is(err, recurring.ErrTransferNotFound) {
		t.Error("deleted by another space:", err)
	}
}

func TestRefusedTransfers(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	b := newBook(t, s, "anna")
	giro, savings, card := b.account(t, ledger.Asset, "CHF"), b.account(t, ledger.Asset, "CHF"), b.account(t, ledger.Liability, "CHF")
	euro, food := b.account(t, ledger.Asset, "EUR"), b.account(t, ledger.Expense, "")
	paid := b.record(t, spend(giro, "2026-01-01", food, "5")).ID
	moved := b.record(t, ledger.Input{Kind: ledger.Transfer, Date: "2026-01-01", AccountID: giro, ToAccountID: savings, Amount: "5"}).ID
	stranger := newBook(t, s, "ben")
	theirs := stranger.account(t, ledger.Asset, "CHF")
	good := recurring.TransferInput{State: recurring.Confirmed, FromID: giro, ToID: savings, Interval: 1, Due: "2026-01-26", Amount: "500", Currency: "CHF"}
	for name, c := range map[string]struct {
		change   func(*recurring.TransferInput)
		payments []string
		want     error
	}{
		"no state":             {func(in *recurring.TransferInput) { in.State = "" }, nil, recurring.ErrTransferInvalid},
		"rejected by hand":     {func(in *recurring.TransferInput) { in.State = recurring.Rejected }, nil, recurring.ErrTransferInvalid},
		"to itself":            {func(in *recurring.TransferInput) { in.ToID = giro }, nil, recurring.ErrTransferInvalid},
		"every four months":    {func(in *recurring.TransferInput) { in.Interval = 4 }, nil, recurring.ErrTransferInvalid},
		"no such day":          {func(in *recurring.TransferInput) { in.Due = "2026-02-30" }, nil, ledger.ErrDate},
		"nothing":              {func(in *recurring.TransferInput) { in.Amount = "0" }, nil, recurring.ErrTransferInvalid},
		"negative":             {func(in *recurring.TransferInput) { in.Amount = "-5" }, nil, recurring.ErrTransferInvalid},
		"no amount, no card":   {func(in *recurring.TransferInput) { in.Amount = "" }, nil, money.ErrFormat},
		"another currency":     {func(in *recurring.TransferInput) { in.ToID = euro }, nil, recurring.ErrTransferInvalid},
		"wrong currency":       {func(in *recurring.TransferInput) { in.Currency = "EUR" }, nil, recurring.ErrTransferInvalid},
		"to a category":        {func(in *recurring.TransferInput) { in.ToID = food }, nil, ledger.ErrAccount},
		"account of another":   {func(in *recurring.TransferInput) { in.ToID = theirs }, nil, ledger.ErrAccount},
		"an expense":           {func(*recurring.TransferInput) {}, []string{paid}, ledger.ErrNotFound},
		"transfer and expense": {func(*recurring.TransferInput) {}, []string{moved, paid}, ledger.ErrNotFound},
	} {
		in := good
		c.change(&in)
		if err := b.transfers().Add(t.Context(), b.scope, uuid.New().String(), in, c.payments); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if o := b.transferOverview(t, "2026-01-31"); len(o.Confirmed)+len(o.Rejected) > 0 {
		t.Errorf("something was stored: %+v", o)
	}
	if err := b.transfers().Add(t.Context(), b.scope, uuid.New().String(), recurring.TransferInput{State: recurring.Confirmed, FromID: giro, ToID: card,
		Interval: 1, Due: "2026-01-20", Currency: "CHF"}, []string{moved}); err != nil {
		t.Fatal(err)
	}
	const columns = "INSERT INTO regular_transfer (id, space_id, state, from_id, to_id, months, due, minor, currency, scale, changed_by, changed_at) SELECT 'x', space_id, "
	for _, statement := range []string{
		columns + "state, from_id, '" + food + "', months, due, minor, currency, scale, changed_by, changed_at FROM regular_transfer",
		columns + "state, from_id, '" + euro + "', months, due, minor, currency, scale, changed_by, changed_at FROM regular_transfer",
		columns + "state, from_id, '" + savings + "', months, due, NULL, currency, scale, changed_by, changed_at FROM regular_transfer",
		columns + "state, from_id, from_id, months, due, minor, currency, scale, changed_by, changed_at FROM regular_transfer",
		columns + "state, from_id, to_id, 4, due, minor, currency, scale, changed_by, changed_at FROM regular_transfer",
		"UPDATE regular_transfer SET to_id = '" + savings + "'",
		"UPDATE regular_transfer SET id = 'x'",
		"UPDATE regular_transfer_payment SET transaction_id = 'x'",
		"INSERT INTO regular_transfer_payment SELECT space_id, '" + paid + "', transfer_id FROM regular_transfer_payment",
		"INSERT INTO balance_limit SELECT space_id, '" + food + "', 0, 'CHF', 2, 1, changed_by, changed_at FROM regular_transfer",
		"INSERT INTO balance_limit SELECT space_id, '" + giro + "', 0, 'EUR', 2, 1, changed_by, changed_at FROM regular_transfer",
		"DELETE FROM regular_transfer",
	} {
		if _, err := b.store.db.ExecContext(t.Context(), statement); err == nil {
			t.Error("accepted:", statement)
		}
	}
}
