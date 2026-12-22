package sqlite

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"uuid"

	"github.com/pblumer/moolah/internal/importer"
	"github.com/pblumer/moolah/internal/ledger"
)

// withBalance is a mapping with a column for the balance after each row.
func withBalance() *importer.Profile {
	p := columns(false)
	p.Balance = importer.Column{Title: "Reference"}
	return p
}

// months has the statements of a bank account and a card. The card payment
// appears on both, a few days apart and once in two different months.
func months() (bank, card [3][]payment) {
	bank = [3][]payment{
		{{"2026-01-05", "-50", "Shop", "4950"}, {"2026-01-25", "6000", "Salary", "10950"}, {"2026-01-30", "-120.50", "Card bill", "10829.50"}},
		{{"2026-02-10", "-1500", "Rent", "9329.50"}, {"2026-02-27", "-80", "Card bill", "9249.50"}},
		{{"2026-03-03", "-20", "Shop", "9229.50"}, {"2026-03-28", "-200", "Card bill", "9029.50"}},
	}
	card = [3][]payment{
		{{"2026-01-03", "-100", "Train", "-120.50"}, {"2026-01-31", "120.50", "Payment received", "0"}},
		{{"2026-02-04", "-80", "Cinema", "-80"}},
		{{"2026-03-01", "80", "Payment received", "0"}, {"2026-03-15", "-200", "Shoes", "-200"}, {"2026-03-30", "200", "Payment received", "0"}},
	}
	return bank, card
}

func (b book) reconcile(t *testing.T, id string) []ledger.Reconciled {
	t.Helper()
	r, err := b.Reconcile(t.Context(), b.scope, id)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func (b book) sums(t *testing.T) map[string]string {
	t.Helper()
	got, err := b.store.CategorySums(t.Context(), b.scope, "2026-01-01", "2026-12-31")
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for id, amounts := range got {
		if len(amounts) > 0 && amounts[0].Sign() != 0 {
			a := find(t, b, func(a ledger.Account) bool { return a.ID == id })
			out[string(a.Type)] = amounts[0].Decimal()
		}
	}
	return out
}

// TestMonthsInAnyOrder is the acceptance test of transfers: whichever statement
// comes first, balances and expenses are the same, and paying the card is no
// expense. A person either recognizes the payment at once or only when the
// second statement arrives.
func TestMonthsInAnyOrder(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	bankFiles, cardFiles := months()
	orders := map[string][]string{
		"bank first":  {"b0", "b1", "b2", "c0", "c1", "c2"},
		"card first":  {"c0", "c1", "c2", "b0", "b1", "b2"},
		"by month":    {"b0", "c0", "b1", "c1", "b2", "c2"},
		"card before": {"c0", "b0", "c1", "b1", "c2", "b2"},
		"backwards":   {"c2", "b2", "b1", "c1", "c0", "b0"},
	}
	for name, order := range orders {
		for _, early := range []bool{true, false} {
			if raceDetector && !early {
				continue
			}
			t.Run(fmt.Sprintf("%s, recognized early %v", name, early), func(t *testing.T) {
				b := newBook(t, s, uuid.New().String())
				accounts := map[byte]string{'b': b.account(t, ledger.Asset, "CHF"), 'c': b.account(t, ledger.Liability, "CHF")}
				other := map[byte]byte{'b': 'c', 'c': 'b'}
				var imports []string
				for _, o := range order {
					files := bankFiles
					if o[0] == 'c' {
						files = cardFiles
					}
					draft := b.prepare(t, accounts[o[0]], file(files[o[1]-'0']...), withBalance())
					var choices []ledger.Choice
					for _, row := range draft.Rows {
						if !strings.HasPrefix(row.Text, "Card bill") && !strings.HasPrefix(row.Text, "Payment") {
							if row.Reason != "" {
								t.Fatalf("%s: %+v", o, row)
							}
							continue
						}
						switch {
						case len(row.Candidates) == 1:
							choices = append(choices, ledger.Choice{Number: row.Number, Action: ledger.ConnectRow, TransactionID: row.Candidates[0]})
						case len(row.Counterparts) == 1 && row.Reason == ledger.OtherAccount:
							choices = append(choices, ledger.Choice{Number: row.Number, Action: ledger.ConnectRow, TransactionID: row.Counterparts[0].TransactionID})
						case early:
							choices = append(choices, ledger.Choice{Number: row.Number, Action: ledger.BookRow, TransferAccountID: accounts[other[o[0]]]})
						}
					}
					if len(choices) > 0 {
						draft = b.choose(t, draft, choices...)
					}
					planned := b.reconcile(t, draft.ID)
					for _, r := range planned {
						if o := r.SuggestOpening; o != nil {
							in := ledger.Input{Kind: ledger.OpeningBalance, Date: o.Date, AccountID: draft.AccountID, Amount: o.Amount.Decimal()}
							if o.Replaces == "" {
								b.record(t, in)
								continue
							}
							old, err := b.Transaction(t.Context(), b.scope, o.Replaces)
							if err != nil {
								t.Fatal(err)
							}
							if o.Amount.Sign() == 0 {
								if _, err := b.Delete(t.Context(), b.scope, uuid.New().String(), old.ID, old.Transaction.Version); err != nil {
									t.Fatal(err)
								}
								continue
							}
							if _, err := b.Correct(t.Context(), b.scope, uuid.New().String(), old.ID, old.Transaction.Version, in); err != nil {
								t.Fatal(err)
							}
						}
					}
					planned = b.reconcile(t, draft.ID)
					for _, r := range planned {
						// Backwards, the transfer from the card can be older than the
						// statement of the bank. Then the account is not empty, and
						// the difference stays until the older statement arrives.
						if early && name == "backwards" {
							continue
						}
						if r.Opening.Difference.Sign() != 0 || r.SuggestOpening != nil || r.LaterOpening != "" {
							t.Errorf("%s: %+v %+v", o, r, *r.Opening)
						}
					}
					booked := b.commit(t, draft)
					imports = append(imports, booked.ID)
					now := b.reconcile(t, booked.ID)
					if len(planned) != 1 || len(now) != 1 || *planned[0].Opening != *now[0].Opening || *planned[0].Closing != *now[0].Closing {
						t.Errorf("%s: a draft does not tell the result: %+v, then %+v", o, planned, now)
					}
				}
				if got := b.balance(t, accounts['b']); got != "9029.50" {
					t.Error("bank:", got)
				}
				if got := b.balance(t, accounts['c']); got != "0.00" {
					t.Error("card:", got)
				}
				if got := b.sums(t); got["expense"] != "1950.00" || strings.TrimPrefix(got["income"], "-") != "6000.00" {
					t.Error(got)
				}
				for i, id := range imports {
					for _, r := range b.reconcile(t, id) {
						if r.Opening.Difference.Sign() != 0 || r.Closing.Difference.Sign() != 0 || r.SuggestOpening != nil ||
							len(r.Changed) != 0 || len(r.LeftOut) != 0 {
							t.Errorf("%s: %+v %+v %+v", order[i], r, *r.Opening, *r.Closing)
						}
					}
				}
			})
		}
	}
}

// TestMerge turns an expense into a transfer and back.
func TestMerge(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	b := newBook(t, s, "anna")
	bank, card, food := b.account(t, ledger.Asset, "CHF"), b.account(t, ledger.Liability, "CHF"), b.named(t, ledger.Expense, "Groceries")
	prepareBank := b.prepare(t, bank, file(payment{"2026-01-30", "-300", "Card bill", ""}), columns(false))
	prepareBank = b.choose(t, prepareBank, ledger.Choice{Number: 1, CategoryID: food})

	// A draft of the other account is only a hint. A transfer that was chosen
	// because of it must not be booked after the other side became an expense.
	paid := file(payment{"2026-02-02", "300", "Payment received", ""})
	draft := b.prepare(t, card, paid, columns(false))
	wantStates(t, draft, "uncertain other_draft ?")
	if c := draft.Rows[0].Counterparts; len(c) != 1 || c[0].AccountID != bank || c[0].TransactionID != "" || c[0].Change.Decimal() != "-300.00" {
		t.Fatalf("%+v", c)
	}
	draft = b.choose(t, draft, ledger.Choice{Number: 1, Action: ledger.BookRow, TransferAccountID: bank})
	wantStates(t, draft, "uncertain other_draft book")
	prepareBank, err := b.Import(t.Context(), b.scope, prepareBank.ID)
	if err != nil {
		t.Fatal(err)
	}
	wantStates(t, prepareBank, "uncertain other_draft ?")
	bankImport := b.commit(t, b.choose(t, prepareBank, ledger.Choice{Number: 1, Action: ledger.BookRow, CategoryID: food}))
	expense := bankImport.Rows[0].TransactionID
	if _, err := b.BookImport(t.Context(), b.scope, uuid.New().String(), draft.ID, draft.Token, "en"); !errors.Is(err, ledger.ErrConflict) {
		t.Error("old review:", err)
	}
	if draft, err = b.Import(t.Context(), b.scope, draft.ID); err != nil {
		t.Fatal(err)
	}
	wantStates(t, draft, "uncertain other_account ?")

	connect := ledger.Choice{Number: 1, Action: ledger.ConnectRow, TransactionID: expense}
	cardImport := b.commit(t, b.choose(t, draft, connect))
	if row := cardImport.Rows[0]; row.TransactionID != expense || row.Created {
		t.Errorf("%+v", row)
	}
	h, err := b.Transaction(t.Context(), b.scope, expense)
	if err != nil || h.Kind != ledger.Transfer || h.AccountID != bank || h.ToAccountID != card || h.Date != "2026-01-30" ||
		len(h.Versions) != 2 || h.Labels.Note != "Card bill" {
		t.Fatalf("%+v %v", h, err)
	}
	if got := b.sums(t); len(got) != 0 {
		t.Error("a card payment is an expense:", got)
	}
	if x, y := b.balance(t, bank), b.balance(t, card); x != "-300.00" || y != "300.00" {
		t.Error(x, y)
	}

	// The second statement has to be undone first.
	var changed ledger.UndoError
	if _, err := b.UndoImport(t.Context(), b.scope, uuid.New().String(), bankImport.ID); !errors.As(err, &changed) {
		t.Fatal(err)
	}
	for range 2 { // and it can be booked again
		if _, err := b.UndoImport(t.Context(), b.scope, uuid.New().String(), cardImport.ID); err != nil {
			t.Fatal(err)
		}
		h, err = b.Transaction(t.Context(), b.scope, expense)
		if err != nil || h.Kind != ledger.Spending || h.Parts[0].CategoryID != food || h.Deleted || b.sums(t)["expense"] != "300.00" ||
			b.balance(t, card) != "0.00" || b.balance(t, bank) != "-300.00" {
			t.Fatalf("%+v %v", h, err)
		}
		cardImport = b.commit(t, b.choose(t, b.prepare(t, card, paid, columns(false)), connect))
	}

	// A person corrected the transfer, so it does not go back silently.
	h, err = b.Transaction(t.Context(), b.scope, expense)
	if err != nil {
		t.Fatal(err)
	}
	in := ledger.Input{Kind: ledger.Transfer, Date: "2026-01-31", AccountID: bank, ToAccountID: card, Amount: "300"}
	if h, err = b.Correct(t.Context(), b.scope, uuid.New().String(), expense, h.Transaction.Version, in); err != nil {
		t.Fatal(err)
	}
	if _, err := b.UndoImport(t.Context(), b.scope, uuid.New().String(), cardImport.ID); !errors.As(err, &changed) ||
		!slices.Equal(changed.TransactionIDs, []string{expense}) {
		t.Fatal(err)
	}
	// After it was deleted, undoing does not bring it back.
	if _, err := b.Delete(t.Context(), b.scope, uuid.New().String(), expense, h.Transaction.Version); err != nil {
		t.Fatal(err)
	}
	if got := b.reconcile(t, cardImport.ID); len(got) != 0 {
		t.Error("a file without balances has nothing to compare:", got)
	}

	// Everything in one go: undo both in order.
	first := b.commit(t, b.prepare(t, bank, file(payment{"2026-06-01", "-70", "Bill", ""}), columns(false)))
	second := b.prepare(t, card, file(payment{"2026-06-02", "70", "Thanks", ""}), columns(false))
	second = b.commit(t, b.choose(t, second, ledger.Choice{Number: 1, Action: ledger.ConnectRow, TransactionID: first.Rows[0].TransactionID}))
	for _, id := range []string{second.ID, first.ID} {
		if _, err := b.UndoImport(t.Context(), b.scope, uuid.New().String(), id); err != nil {
			t.Fatal(err)
		}
	}
	if x, y := b.balance(t, bank), b.balance(t, card); x != "0.00" || y != "0.00" || len(b.sums(t)) != 0 {
		t.Error(x, y, b.sums(t))
	}
}

func TestCounterparts(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	b, stranger := newBook(t, s, "anna"), newBook(t, s, "bea")
	bank, card, euro, closed := b.account(t, ledger.Asset, "CHF"), b.account(t, ledger.Liability, "CHF"), b.account(t, ledger.Asset, "EUR"), b.account(t, ledger.Asset, "CHF")
	food := b.named(t, ledger.Expense, "Groceries")
	b.record(t, spend(closed, "2026-01-10", food, "40"))
	b.record(t, spend(euro, "2026-01-10", food, "40"))
	stranger.record(t, spend(stranger.account(t, ledger.Asset, "CHF"), "2026-01-10", stranger.named(t, ledger.Expense, "Groceries"), "40"))
	b.record(t, spend(bank, "2026-01-04", food, "40")) // six days before
	abroad := spend(bank, "2026-01-10", food, "40")
	abroad.OriginalAmount, abroad.OriginalCurrency = "42", "EUR"
	b.record(t, abroad)
	refunded := b.record(t, spend(bank, "2026-01-10", food, "40"))
	refund := spend(bank, "2026-01-11", food, "1")
	refund.Kind, refund.Refunds = ledger.Refund, refunded.ID
	b.record(t, refund)
	b.record(t, ledger.Input{Kind: ledger.Transfer, Date: "2026-01-10", AccountID: closed, ToAccountID: bank, Amount: "40"})
	b.record(t, ledger.Input{Kind: ledger.Transfer, Date: "2026-01-10", AccountID: bank, ToAccountID: closed, Amount: "40"})
	b.record(t, ledger.Input{Kind: ledger.Transfer, Date: "2026-02-10", AccountID: bank, ToAccountID: closed, Amount: "40"})
	if _, err := b.SetClosed(t.Context(), b.scope, closed, 1, true, true); err != nil {
		t.Fatal(err)
	}
	paid := file(payment{"2026-01-10", "40", "Payment", ""})
	r := b.prepare(t, card, paid, columns(false))
	wantStates(t, r, "new book")

	near := b.record(t, spend(bank, "2026-01-12", food, "40"))
	nearest := b.record(t, spend(bank, "2026-01-09", food, "40"))
	r, err := b.Import(t.Context(), b.scope, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	wantStates(t, r, "uncertain other_account ?")
	if c := r.Rows[0].Counterparts; len(c) != 2 || c[0].TransactionID != nearest.ID || c[1].TransactionID != near.ID {
		t.Fatalf("%+v", c)
	}
	for name, c := range map[string]struct {
		choice ledger.Choice
		want   error
	}{
		"to itself":         {ledger.Choice{Action: ledger.BookRow, TransferAccountID: card}, ledger.ErrChoice},
		"other currency":    {ledger.Choice{Action: ledger.BookRow, TransferAccountID: euro}, ledger.ErrChoice},
		"closed":            {ledger.Choice{Action: ledger.BookRow, TransferAccountID: closed}, ledger.ErrChoice},
		"category":          {ledger.Choice{Action: ledger.BookRow, TransferAccountID: food}, ledger.ErrChoice},
		"unknown":           {ledger.Choice{Action: ledger.BookRow, TransferAccountID: "x"}, ledger.ErrChoice},
		"with a category":   {ledger.Choice{Action: ledger.BookRow, TransferAccountID: bank, CategoryID: b.named(t, ledger.Income, "Salary")}, ledger.ErrChoice},
		"without an action": {ledger.Choice{TransferAccountID: bank}, ledger.ErrChoice},
		"refunded expense":  {ledger.Choice{Action: ledger.ConnectRow, TransactionID: refunded.ID}, ledger.ErrChoice},
	} {
		c.choice.Number = 1
		if _, err := b.ChooseRows(t.Context(), b.scope, r.ID, r.Token, []ledger.Choice{c.choice}); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Equal amounts alone prove nothing: a person can say that it is income.
	booked := b.commit(t, b.choose(t, r, ledger.Choice{Number: 1, Action: ledger.BookRow}))
	if !booked.Rows[0].Created || b.sums(t)["income"] == "" {
		t.Errorf("%+v", booked.Rows[0])
	}

	// An equal payment reference counts more than a close day.
	withReference := columns(false)
	withReference.BankReference, withReference.PaymentReference = importer.Column{}, importer.Column{Title: "Reference"}
	first := b.commit(t, b.prepare(t, bank, file(payment{"2026-05-01", "-9", "A", "RF18"}, payment{"2026-05-03", "-9", "B", "RF99"}), withReference))
	r = b.prepare(t, card, file(payment{"2026-05-03", "9", "C", "RF18"}), withReference)
	if c := r.Rows[0].Counterparts; len(c) != 2 || c[0].TransactionID != first.Rows[0].TransactionID {
		t.Errorf("%+v", c)
	}
}

func TestReconcile(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	b := newBook(t, s, "anna")
	bank, food := b.account(t, ledger.Asset, "CHF"), b.named(t, ledger.Expense, "Groceries")
	content := file(payment{"2026-01-05", "-50", "Shop", "950"}, payment{"2026-01-06", "-30", "Shop", "920"}, payment{"2026-01-20", "10", "Gift", "930"})
	draft := b.prepare(t, bank, content, withBalance())
	got := b.reconcile(t, draft.ID)
	if len(got) != 1 || got[0].From != "2026-01-05" || got[0].To != "2026-01-20" || got[0].SuggestOpening == nil ||
		got[0].SuggestOpening.Date != "2026-01-04" || got[0].SuggestOpening.Amount.Decimal() != "1000.00" || got[0].SuggestOpening.Replaces != "" {
		t.Fatalf("%+v", got)
	}
	// Nothing is recorded by looking at it.
	if len(b.list(t, bank, false)) != 0 {
		t.Error("recorded something")
	}
	b.record(t, ledger.Input{Kind: ledger.OpeningBalance, Date: "2026-01-04", AccountID: bank, Amount: "1000"})
	extra := b.record(t, spend(bank, "2026-01-10", food, "7"))
	fits := b.record(t, spend(bank, "2026-01-11", food, "37"))
	draft = b.choose(t, draft, ledger.Choice{Number: 2, Action: ledger.SkipRow})
	check := func(id, ledgerBalance, difference string) ledger.Reconciled {
		t.Helper()
		got := b.reconcile(t, id)
		if len(got) != 1 || got[0].Opening.Difference.Sign() != 0 || got[0].SuggestOpening != nil || got[0].Closing.Bank.Decimal() != "930.00" ||
			got[0].Closing.Ledger.Decimal() != ledgerBalance || got[0].Closing.Difference.Decimal() != difference {
			t.Fatalf("%+v %+v", got, got[0].Closing)
		}
		return got[0]
	}
	r := check(draft.ID, "916.00", "14.00")
	if !slices.Equal(r.LeftOut, []int{2}) || len(r.Unconfirmed) != 2 || r.Unconfirmed[0].TransactionID != extra.ID {
		t.Errorf("%+v", r)
	}
	booked := b.commit(t, draft)
	r = check(booked.ID, "916.00", "14.00")
	if !slices.Equal(r.LeftOut, []int{2}) || len(r.Unconfirmed) != 2 || len(r.Changed) != 0 {
		t.Errorf("%+v", r)
	}
	if _, err := b.Delete(t.Context(), b.scope, uuid.New().String(), extra.ID, extra.Transaction.Version); err != nil {
		t.Fatal(err)
	}
	// Now the ledger has 923, and one transaction is corrected to 43 less.
	first, err := b.Transaction(t.Context(), b.scope, booked.Rows[0].TransactionID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Correct(t.Context(), b.scope, uuid.New().String(), first.ID, first.Transaction.Version, spend(bank, "2026-02-05", food, "80")); err != nil {
		t.Fatal(err)
	}
	r = check(booked.ID, "893.00", "37.00")
	if len(r.Unconfirmed) != 1 || r.Unconfirmed[0].TransactionID != fits.ID || len(r.Changed) != 1 || r.Changed[0].TransactionID != first.ID ||
		r.Changed[0].Change.Decimal() != "-30.00" || r.Changed[0].Date != "2026-01-05" {
		t.Errorf("%+v", r)
	}
	// A deleted transaction leaves the whole amount.
	third := booked.Rows[2].TransactionID
	if _, err := b.Delete(t.Context(), b.scope, uuid.New().String(), third, third); err != nil {
		t.Fatal(err)
	}
	if r = check(booked.ID, "883.00", "47.00"); len(r.Changed) != 2 || r.Changed[1].Change.Decimal() != "-10.00" {
		t.Errorf("%+v", r)
	}

	// An opening balance that was recorded on a later day. It only moves if the
	// result on that day stays the same.
	gap := b.account(t, ledger.Asset, "CHF")
	later := b.record(t, ledger.Input{Kind: ledger.OpeningBalance, Date: "2026-03-01", AccountID: gap, Amount: "500"})
	waiting := b.prepare(t, gap, content, withBalance())
	if got := b.reconcile(t, waiting.ID); got[0].SuggestOpening != nil || got[0].LaterOpening != later.ID {
		t.Errorf("%+v", got)
	}
	missing := b.record(t, spend(gap, "2026-02-01", food, "430"))
	if got := b.reconcile(t, waiting.ID); got[0].SuggestOpening == nil || got[0].SuggestOpening.Replaces != later.ID || got[0].LaterOpening != "" {
		t.Errorf("%+v", got)
	}
	if _, err := b.Delete(t.Context(), b.scope, uuid.New().String(), missing.ID, missing.Transaction.Version); err != nil {
		t.Fatal(err)
	}

	// Statements that continue each other are one period.
	other := b.account(t, ledger.Asset, "CHF")
	two := b.prepare(t, other, statement(t, "camt-08.xml"), nil)
	if got := b.reconcile(t, two.ID); len(got) != 1 || got[0].SuggestOpening == nil {
		t.Errorf("%+v", got)
	}
	if _, err := newBook(t, s, "bea").Reconcile(t.Context(), b.scope, "x"); !errors.Is(err, ledger.ErrImport) {
		t.Error(err)
	}
}

// TestBecomesTransfer corrects the kind by hand.
func TestBecomesTransfer(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	b := newBook(t, s, "anna")
	bank, card, food := b.account(t, ledger.Asset, "CHF"), b.account(t, ledger.Liability, "CHF"), b.named(t, ledger.Expense, "Groceries")
	h := b.record(t, spend(bank, "2026-01-01", food, "10"))
	in := ledger.Input{Kind: ledger.Transfer, Date: "2026-01-01", AccountID: bank, ToAccountID: card, Amount: "10"}
	refund := spend(bank, "2026-01-02", food, "1")
	refund.Kind, refund.Refunds = ledger.Refund, h.ID
	back := b.record(t, refund)
	if _, err := b.Correct(t.Context(), b.scope, uuid.New().String(), h.ID, h.Transaction.Version, in); !errors.Is(err, ledger.ErrRefund) {
		t.Error("with a refund:", err)
	}
	if _, err := b.Delete(t.Context(), b.scope, uuid.New().String(), back.ID, back.Transaction.Version); err != nil {
		t.Fatal(err)
	}
	changed, err := b.Correct(t.Context(), b.scope, uuid.New().String(), h.ID, h.Transaction.Version, in)
	if err != nil || changed.Kind != ledger.Transfer || len(b.sums(t)) != 0 || b.balance(t, card) != "10.00" {
		t.Fatalf("%+v %v", changed, err)
	}
	if _, err := b.Correct(t.Context(), b.scope, uuid.New().String(), h.ID, changed.Transaction.Version, spend(bank, "2026-01-01", food, "10")); !errors.Is(err, ledger.ErrTransaction) {
		t.Error("back to an expense by hand:", err)
	}
	if _, err := b.Record(t.Context(), b.scope, uuid.New().String(), refund); !errors.Is(err, ledger.ErrRefund) && !errors.Is(err, ledger.ErrTransaction) && !errors.Is(err, ledger.ErrNotFound) {
		t.Error("refund of a transfer:", err)
	}
}

func TestTransferTriggers(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	b, stranger := newBook(t, s, "anna"), newBook(t, s, "bea")
	bank, card, euro := b.account(t, ledger.Asset, "CHF"), b.account(t, ledger.Liability, "CHF"), b.account(t, ledger.Asset, "EUR")
	foreign, food := stranger.account(t, ledger.Asset, "CHF"), b.named(t, ledger.Expense, "Groceries")
	one := file(payment{"2026-01-01", "-1", "X", ""})
	booked := b.commit(t, b.prepare(t, bank, one, columns(false)))
	draft := b.prepare(t, bank, one, columns(false))
	set := func(id, change string) string {
		return fmt.Sprintf("UPDATE statement_row SET %s WHERE import_id = '%s'", change, id)
	}
	const book = "action = 'book', action_for = 'x', transfer_id = '"
	for _, c := range []struct{ name, want, statement string }{
		{"itself", "another own account", set(draft.ID, book+bank+"'")},
		{"currency", "another own account", set(draft.ID, book+euro+"'")},
		{"other space", "another own account", set(draft.ID, book+foreign+"'")},
		{"category", "another own account", set(draft.ID, book+food+"'")},
		{"without booking", "another own account", set(draft.ID, "action = 'skip', action_for = 'x', transfer_id = '"+card+"'")},
		{"after booking", "only drafts", set(booked.ID, "transfer_id = '"+card+"'")},
		{"merge of an expense", "only", set(draft.ID, "merged_id = '"+booked.Rows[0].TransactionID+"'")},
		{"restored without a merge", "only a released line", set(booked.ID, "restored_id = '"+booked.Rows[0].TransactionID+"'")},
	} {
		tx, err := s.db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(c.statement); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
		_ = tx.Rollback()
	}
}
