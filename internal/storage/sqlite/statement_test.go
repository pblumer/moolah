package sqlite

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/pblumer/moolah/internal/importer"
	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/space"
	"github.com/pblumer/moolah/internal/vault"
)

// payment is a row of a synthetic text file: day, amount, text and reference.
type payment [4]string

func file(payments ...payment) []byte {
	var b strings.Builder
	b.WriteString("Date;Amount;Text;Reference\n")
	for _, p := range payments {
		b.WriteString(strings.Join(p[:], ";") + "\n")
	}
	return []byte(b.String())
}

func columns(unique bool) *importer.Profile {
	return &importer.Profile{Separator: ";", Currency: "CHF", Dates: importer.YearFirst, Decimal: ".",
		Booked: importer.Column{Title: "Date"}, Amount: importer.Column{Title: "Amount"}, Texts: []importer.Column{{Title: "Text"}},
		BankReference: importer.Column{Title: "Reference"}, UniqueReferences: unique}
}

func (b book) prepare(t *testing.T, account string, content []byte, mapping *importer.Profile) ledger.Review {
	t.Helper()
	r, err := b.PrepareImport(t.Context(), b.scope, uuid.New().String(), ledger.ImportInput{AccountID: account, File: content, Mapping: mapping})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func (b book) commit(t *testing.T, r ledger.Review) ledger.Review {
	t.Helper()
	booked, err := b.BookImport(t.Context(), b.scope, uuid.New().String(), r.ID, r.Token, "en")
	if err != nil {
		t.Fatal(err)
	}
	return booked
}

func (b book) choose(t *testing.T, r ledger.Review, choices ...ledger.Choice) ledger.Review {
	t.Helper()
	r, err := b.ChooseRows(t.Context(), b.scope, r.ID, r.Token, choices)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func (b book) balance(t *testing.T, account string) string {
	t.Helper()
	got, err := b.Balances(t.Context(), b.scope, "2099-12-31")
	if err != nil {
		t.Fatal(err)
	}
	if len(got[account]) == 0 {
		return "0.00"
	}
	return got[account][0].Decimal()
}

// states describes the rows in short, for example "new book".
func states(r ledger.Review) (out []string) {
	for _, row := range r.Rows {
		text := string(row.State)
		if row.Reason != "" {
			text += " " + string(row.Reason)
		}
		action := string(row.Action)
		if action == "" {
			action = "?"
		}
		out = append(out, text+" "+action)
	}
	return out
}

func wantStates(t *testing.T, r ledger.Review, want ...string) {
	t.Helper()
	if got := states(r); !slices.Equal(got, want) {
		t.Fatalf("got  %v\nwant %v", got, want)
	}
}

func statement(t testing.TB, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("../../../testdata/statements/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// TestImportFixture books a bank statement and compares with its balances.
func TestImportFixture(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	b := newBook(t, s, "anna")
	bank := b.account(t, ledger.Asset, "CHF")
	b.record(t, ledger.Input{Kind: ledger.OpeningBalance, Date: "2026-01-01", AccountID: bank, Amount: "5000"})
	draft := b.prepare(t, bank, statement(t, "camt-08.xml"), nil)
	if draft.State != ledger.ImportDraft || draft.Format != "camt.053" || len(draft.Rows) != 6 || draft.CreatedBy != "anna" ||
		!slices.Equal(slices.Compact(states(draft)), []string{"new book"}) {
		t.Fatalf("%+v", draft)
	}
	if got := b.balance(t, bank); got != "5000.00" || len(b.list(t, bank, false)) != 1 {
		t.Error("a draft counts:", got)
	}
	booked := b.commit(t, draft)
	if booked.State != ledger.ImportBooked || booked.BookedBy != "anna" || booked.BookedAt.IsZero() || booked.LineCount != 6 {
		t.Errorf("%+v", booked.Import)
	}
	if got, want := b.balance(t, bank), draft.Statements[0].Closing.Amount; got != want {
		t.Errorf("balance %s, the bank says %s", got, want)
	}
	// The text can be found, and the amount paid abroad is kept.
	found, _, err := b.Search(t.Context(), b.scope, ledger.Query{Text: "livres"}, nil)
	if err != nil || len(found) != 1 || found[0].Labels.Counterparty != "Buchladen Exemple" || found[0].Original.String() != "EUR 50.00" {
		t.Fatalf("%+v %v", found, err)
	}
	var names []string
	accounts, err := b.Accounts(t.Context(), b.scope)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range accounts {
		if a.Uncategorized {
			names = append(names, string(a.Type)+" "+a.Name)
		}
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"expense Not categorized", "income Not categorized"}) {
		t.Error(names)
	}

	// The same file again, also in another version of the format.
	for _, name := range []string{"camt-08.xml", "camt-04.xml", "camt-02.xml"} {
		again := b.prepare(t, bank, statement(t, name), nil)
		if got := slices.Compact(states(again)); !slices.Equal(got, []string{"present same_reference skip"}) {
			t.Errorf("%s: %v", name, got)
		}
		if (again.BookedAs == booked.ID) != (name == "camt-08.xml") {
			t.Errorf("%s: booked as %q", name, again.BookedAs)
		}
		b.commit(t, again)
	}
	if got := b.balance(t, bank); got != draft.Statements[0].Closing.Amount {
		t.Error("counted twice:", got)
	}
	// Another account knows nothing of this.
	other := b.prepare(t, b.account(t, ledger.Asset, "CHF"), statement(t, "camt-08.xml"), nil)
	if other.BookedAs != "" || !slices.Equal(slices.Compact(states(other)), []string{"new book"}) {
		t.Error(other.BookedAs, states(other))
	}
	list, err := b.Imports(t.Context(), b.scope)
	if err != nil || len(list) != 5 || list[0].ID != other.ID || list[4].ID != booked.ID || list[4].RowCount != 6 || list[4].LineCount != 6 {
		t.Errorf("%+v %v", list, err)
	}
}

func TestDuplicates(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	b := newBook(t, s, "anna")
	coffee, lunch := payment{"2026-03-02", "-4.50", "Coffee", "R1"}, payment{"2026-03-02", "-18.00", "Lunch", "R2"}
	with := func(p payment, field int, value string) payment { p[field] = value; return p }
	for _, c := range []struct {
		name          string
		unique        bool
		first, second []payment
		want          []string
	}{
		{"equal payments in one file", false, nil, []payment{coffee, coffee}, []string{"new book", "new book"}},
		{"one more of the same", false, []payment{coffee}, []payment{coffee, coffee, lunch}, []string{"present same_text skip", "new book", "new book"}},
		{"as many", false, []payment{coffee, coffee}, []payment{coffee, coffee}, []string{"present same_text skip", "present same_text skip"}},
		{"other text", false, []payment{coffee}, []payment{with(coffee, 2, "Tea")}, []string{"new book"}},
		{"other day", false, []payment{coffee}, []payment{with(coffee, 0, "2026-03-03")}, []string{"new book"}},
		{"not unique", false, []payment{coffee}, []payment{with(coffee, 2, "Tea"), with(coffee, 1, "-5")}, []string{"new book", "new book"}},
		{"same reference, other text and day", true, []payment{coffee}, []payment{{"2026-03-30", "-4.50", "Card", "R1"}}, []string{"present same_reference skip"}},
		{"same reference, other amount", true, []payment{coffee}, []payment{with(coffee, 1, "-4.60")}, []string{"uncertain reference_amount_differs ?"}},
		{"reference more often than before", true, []payment{coffee}, []payment{coffee, coffee}, []string{"present same_reference skip", "uncertain reference_repeated ?"}},
		{"reference twice in a new file", true, nil, []payment{coffee, coffee}, []string{"new book", "uncertain reference_repeated ?"}},
		{"equal except for the reference", true, []payment{coffee}, []payment{with(coffee, 3, "R9")}, []string{"uncertain other_reference ?"}},
		{"two payments, one known", true, []payment{coffee}, []payment{with(coffee, 3, "R9"), coffee}, []string{"new book", "present same_reference skip"}},
		{"no reference now", true, []payment{coffee}, []payment{with(coffee, 3, "")}, []string{"present same_text skip"}},
		{"faulty", true, nil, []payment{with(coffee, 1, "x"), with(coffee, 0, "2026-02-30"), with(coffee, 1, "0"), lunch},
			[]string{"faulty skip", "faulty skip", "faulty skip", "new book"}},
	} {
		account := b.account(t, ledger.Asset, "CHF")
		if c.first != nil {
			b.commit(t, b.prepare(t, account, file(c.first...), columns(c.unique)))
		}
		if got := states(b.prepare(t, account, file(c.second...), columns(c.unique))); !slices.Equal(got, c.want) {
			t.Errorf("%s:\ngot  %v\nwant %v", c.name, got, c.want)
		}
	}

	// Files with other texts for the same payments cannot be compared by text.
	account := b.account(t, ledger.Asset, "CHF")
	b.commit(t, b.prepare(t, account, file(coffee, lunch), columns(false)))
	other := columns(false)
	other.Texts = append(other.Texts, importer.Column{Title: "Reference"})
	r := b.prepare(t, account, file(coffee, with(coffee, 2, "Tea"), with(lunch, 1, "-19")), other)
	wantStates(t, r, "uncertain other_source ?", "uncertain other_source ?", "new book")
	if _, err := b.BookImport(t.Context(), b.scope, uuid.New().String(), r.ID, r.Token, "en"); !errors.Is(err, ledger.ErrUndecided) {
		t.Error("booked without a decision:", err)
	}
	r = b.choose(t, r, ledger.Choice{Number: 1, Action: ledger.SkipRow}, ledger.Choice{Number: 2, Action: ledger.BookRow})
	b.commit(t, r)
	if got := b.balance(t, account); got != "-46.00" { // 4.50 + 18 + 4.50 + 19
		t.Error(got)
	}
}

// TestUnconfirmed connects rows with transactions that were entered by hand.
func TestUnconfirmed(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	b := newBook(t, s, "anna")
	bank, card, food := b.account(t, ledger.Asset, "CHF"), b.account(t, ledger.Liability, "CHF"), b.named(t, ledger.Expense, "Groceries")
	b.record(t, ledger.Input{Kind: ledger.OpeningBalance, Date: "2026-03-01", AccountID: bank, Amount: "-20"})
	far := b.record(t, spend(bank, "2026-03-15", food, "20"))
	near := b.record(t, spend(bank, "2026-03-12", food, "20"))
	nearest := b.record(t, spend(bank, "2026-03-09", food, "20"))
	gone := b.record(t, spend(bank, "2026-03-10", food, "20"))
	if _, err := b.Delete(t.Context(), b.scope, uuid.New().String(), gone.ID, gone.Transaction.Version); err != nil {
		t.Fatal(err)
	}
	payment1 := b.record(t, ledger.Input{Kind: ledger.Transfer, Date: "2026-03-20", AccountID: bank, ToAccountID: card, Amount: "300"})

	// 20.00 on the 9th: one, three and six days before the others.
	content := file(payment{"2026-03-09", "-20", "Shop", ""}, payment{"2026-03-09", "-20", "Shop", ""}, payment{"2026-03-21", "-300", "Card bill", ""},
		payment{"2026-03-01", "20", "Income", ""})
	r := b.prepare(t, bank, content, columns(false))
	wantStates(t, r, "uncertain maybe_recorded ?", "uncertain maybe_recorded ?", "uncertain maybe_recorded ?", "new book")
	if got, want := r.Rows[0].Candidates, []string{nearest.ID, near.ID}; !slices.Equal(got, want) {
		t.Fatalf("candidates %v, want %v, not %s", got, want, far.ID)
	}
	same := b.choose(t, r, ledger.Choice{Number: 1, Action: ledger.ConnectRow, TransactionID: nearest.ID},
		ledger.Choice{Number: 2, Action: ledger.ConnectRow, TransactionID: nearest.ID}, ledger.Choice{Number: 3, Action: ledger.ConnectRow, TransactionID: payment1.ID})
	wantStates(t, same, "uncertain maybe_recorded connect", "uncertain maybe_recorded ?", "uncertain maybe_recorded connect", "new book")
	r = b.choose(t, same, ledger.Choice{Number: 2, Action: ledger.BookRow, CategoryID: food})
	booked := b.commit(t, r)
	if booked.LineCount != 4 || booked.Rows[0].TransactionID != nearest.ID || booked.Rows[0].Created || !booked.Rows[1].Created {
		t.Errorf("%+v", booked.Rows)
	}
	if got := b.balance(t, bank); got != "-380.00" { // -20 -60 -300, then -20 and +20
		t.Error(got)
	}
	// The card has its own line for the same transfer.
	r = b.prepare(t, card, file(payment{"2026-03-22", "300", "Payment received", ""}), columns(false))
	wantStates(t, r, "uncertain maybe_recorded ?")
	b.commit(t, b.choose(t, r, ledger.Choice{Number: 1, Action: ledger.ConnectRow, TransactionID: payment1.ID}))
	if got := b.balance(t, card); got != "300.00" {
		t.Error(got)
	}

	// The line keeps what the bank wrote when the transaction changes.
	change := spend(bank, "2026-03-08", food, "21")
	if _, err := b.Correct(t.Context(), b.scope, uuid.New().String(), nearest.ID, nearest.Transaction.Version, change); err != nil {
		t.Fatal(err)
	}
	again, err := b.Import(t.Context(), b.scope, booked.ID)
	if err != nil || !reflect.DeepEqual(again, booked) {
		t.Errorf("%+v %v", again, err)
	}
	wantStates(t, b.prepare(t, bank, content, columns(false)),
		"present same_text skip", "present same_text skip", "present same_text skip", "present same_text skip")

	// Undoing leaves the transactions that existed before.
	undone, err := b.UndoImport(t.Context(), b.scope, uuid.New().String(), booked.ID)
	if err != nil || undone.State != ledger.ImportUndone || undone.LineCount != 0 || undone.UndoneBy != "anna" {
		t.Fatal(undone.Import, err)
	}
	if got := b.balance(t, bank); got != "-381.00" {
		t.Error(got)
	}
	wantStates(t, b.prepare(t, bank, content, columns(false)),
		"uncertain maybe_recorded ?", "uncertain maybe_recorded ?", "uncertain maybe_recorded ?", "new book")
}

func TestChoices(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	b, other := newBook(t, s, "anna"), newBook(t, s, "bea")
	bank, food, salary := b.account(t, ledger.Asset, "CHF"), b.named(t, ledger.Expense, "Groceries"), b.named(t, ledger.Income, "Salary")
	content := file(payment{"2026-04-01", "-10", "Shop", ""}, payment{"2026-04-02", "100", "Pay", ""}, payment{"2026-04-03", "x", "Broken", ""})
	r := b.prepare(t, bank, content, columns(false))
	for name, c := range map[string]struct {
		choice ledger.Choice
		want   error
	}{
		"no such row":            {ledger.Choice{Number: 4}, ledger.ErrChoice},
		"row 0":                  {ledger.Choice{}, ledger.ErrChoice},
		"unknown action":         {ledger.Choice{Number: 1, Action: "burn"}, ledger.ErrChoice},
		"faulty":                 {ledger.Choice{Number: 3, Action: ledger.BookRow}, ledger.ErrChoice},
		"category of a faulty":   {ledger.Choice{Number: 3, CategoryID: food}, ledger.ErrChoice},
		"income for an expense":  {ledger.Choice{Number: 1, CategoryID: salary}, ledger.ErrChoice},
		"expense for an income":  {ledger.Choice{Number: 2, CategoryID: food}, ledger.ErrChoice},
		"account as a category":  {ledger.Choice{Number: 1, CategoryID: bank}, ledger.ErrAccount},
		"category of a stranger": {ledger.Choice{Number: 1, CategoryID: other.named(t, ledger.Expense, "Groceries")}, ledger.ErrAccount},
		"connect to nothing":     {ledger.Choice{Number: 1, Action: ledger.ConnectRow}, ledger.ErrChoice},
		"no candidate":           {ledger.Choice{Number: 1, Action: ledger.ConnectRow, TransactionID: "?"}, ledger.ErrChoice},
		"transaction to skip":    {ledger.Choice{Number: 1, Action: ledger.SkipRow, TransactionID: "?"}, ledger.ErrChoice},
	} {
		if _, err := b.ChooseRows(t.Context(), b.scope, r.ID, r.Token, []ledger.Choice{c.choice}); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := b.ChooseRows(t.Context(), b.scope, r.ID, r.Token, []ledger.Choice{{Number: 1}, {Number: 1}}); !errors.Is(err, ledger.ErrChoice) {
		t.Error("one row twice:", err)
	}
	chosen := b.choose(t, r, ledger.Choice{Number: 1, CategoryID: food}, ledger.Choice{Number: 2, Action: ledger.SkipRow})
	wantStates(t, chosen, "new book", "new skip", "faulty skip")

	// An old review is refused everywhere.
	_, err1 := b.ChooseRows(t.Context(), b.scope, r.ID, r.Token, nil)
	_, err2 := b.BookImport(t.Context(), b.scope, uuid.New().String(), r.ID, r.Token, "en")
	for _, err := range []error{err1, err2, b.DiscardImport(t.Context(), b.scope, r.ID, r.Token)} {
		if !errors.Is(err, ledger.ErrConflict) {
			t.Error("old review:", err)
		}
	}

	// Two decided drafts of the same file. After one was booked, the decision
	// for the other no longer counts.
	second := b.prepare(t, bank, content, columns(false))
	second = b.choose(t, second, ledger.Choice{Number: 1, Action: ledger.BookRow})
	done := b.commit(t, chosen)
	if _, err := b.BookImport(t.Context(), b.scope, uuid.New().String(), second.ID, second.Token, "en"); !errors.Is(err, ledger.ErrConflict) {
		t.Error("booked twice:", err)
	}
	second, err := b.Import(t.Context(), b.scope, second.ID)
	if err != nil {
		t.Fatal(err)
	}
	wantStates(t, second, "present same_text skip", "new book", "faulty skip")
	if got := b.list(t, bank, false); len(got) != 1 || got[0].Parts[0].CategoryID != food {
		t.Errorf("%+v", got)
	}
	// Nothing is dropped for good: a person can book it anyway.
	second = b.choose(t, second, ledger.Choice{Number: 1, Action: ledger.BookRow}, ledger.Choice{Number: 2, Action: ledger.SkipRow})
	b.commit(t, second)
	if got := b.balance(t, bank); got != "-20.00" {
		t.Error(got)
	}

	// What is booked no longer changes.
	_, err1 = b.ChooseRows(t.Context(), b.scope, done.ID, "", nil)
	_, err2 = b.BookImport(t.Context(), b.scope, uuid.New().String(), done.ID, chosen.Token, "en")
	for _, err := range []error{err1, err2, b.DiscardImport(t.Context(), b.scope, done.ID, "")} {
		if !errors.Is(err, ledger.ErrImportState) {
			t.Error("booked import:", err)
		}
	}
	third := b.prepare(t, bank, content, columns(false))
	if err := b.DiscardImport(t.Context(), b.scope, third.ID, third.Token); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Import(t.Context(), b.scope, third.ID); !errors.Is(err, ledger.ErrImport) {
		t.Error("discarded:", err)
	}
}

func TestRefusedImports(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	b, other := newBook(t, s, "anna"), newBook(t, s, "bea")
	bank := b.account(t, ledger.Asset, "CHF")
	euro, closed := b.account(t, ledger.Asset, "EUR"), b.account(t, ledger.Asset, "CHF")
	if _, err := b.SetClosed(t.Context(), b.scope, closed, 1, true, true); err != nil {
		t.Fatal(err)
	}
	camt := statement(t, "camt-08.xml")
	row := file(payment{"2026-01-01", "-1", "X", ""})
	for name, c := range map[string]struct {
		in   ledger.ImportInput
		want error
	}{
		"account of a stranger": {ledger.ImportInput{AccountID: other.account(t, ledger.Asset, "CHF"), File: camt}, ledger.ErrAccount},
		"category":              {ledger.ImportInput{AccountID: b.named(t, ledger.Expense, "Groceries"), File: camt}, ledger.ErrAccount},
		"closed":                {ledger.ImportInput{AccountID: closed, File: camt}, ledger.ErrClosed},
		"other currency":        {ledger.ImportInput{AccountID: euro, File: camt}, ledger.ErrStatementFor},
		"text without mapping":  {ledger.ImportInput{AccountID: bank, File: row}, ledger.ErrMapping},
		"XML with mapping":      {ledger.ImportInput{AccountID: bank, File: camt, Mapping: columns(false)}, ledger.ErrMapping},
		"PDF with mapping":      {ledger.ImportInput{AccountID: bank, File: []byte("%PDF-1.7"), Mapping: columns(false)}, ledger.ErrMapping},
		"nothing":               {ledger.ImportInput{AccountID: bank}, importer.ErrFormat},
		"titles only":           {ledger.ImportInput{AccountID: bank, File: file(), Mapping: columns(false)}, importer.ErrEmpty},
		"no such part":          {ledger.ImportInput{AccountID: bank, File: camt, Part: 2}, ledger.ErrPart},
		"negative part":         {ledger.ImportInput{AccountID: bank, File: camt, Part: -1}, ledger.ErrPart},
		"too large":             {ledger.ImportInput{AccountID: bank, File: make([]byte, importer.MaxBytes+1)}, importer.ErrTooLarge},
	} {
		if _, err := b.PrepareImport(t.Context(), b.scope, uuid.New().String(), c.in); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}

	// Two accounts in one file: somebody has to choose.
	text := string(camt)
	from, to := strings.Index(text, "<Stmt>"), strings.Index(text, "</Stmt>")+len("</Stmt>")
	second := strings.Replace(text[from:to], "CH9300762011623852957", "CH5604835012345678009", 1)
	if second == text[from:to] {
		t.Fatal("the fixture has another account number")
	}
	both := []byte(text[:to] + second + text[from:to] + text[to:])
	_, err := b.PrepareImport(t.Context(), b.scope, uuid.New().String(), ledger.ImportInput{AccountID: bank, File: both})
	var parts ledger.PartsError
	if !errors.As(err, &parts) || !reflect.DeepEqual(parts.Parts, []ledger.FilePart{{Part: 1, AccountEnding: "2957", Currency: "CHF", Rows: 12}, {Part: 2, AccountEnding: "8009", Currency: "CHF", Rows: 6}}) {
		t.Fatal(parts, err)
	}
	r, err := b.PrepareImport(t.Context(), b.scope, uuid.New().String(), ledger.ImportInput{AccountID: bank, File: both, Part: 2})
	if err != nil || len(r.Rows) != 6 || r.AccountEnding != "8009" || r.Part != 2 {
		t.Fatal(r.Import, err)
	}

	for name, err := range map[string]error{
		"read": func() error { _, err := other.Import(t.Context(), other.scope, r.ID); return err }(),
		"choose": func() error {
			_, err := other.ChooseRows(t.Context(), other.scope, r.ID, r.Token, nil)
			return err
		}(),
		"discard": other.DiscardImport(t.Context(), other.scope, r.ID, r.Token),
		"book": func() error {
			_, err := other.BookImport(t.Context(), other.scope, uuid.New().String(), r.ID, r.Token, "en")
			return err
		}(),
		"undo": func() error {
			_, err := other.UndoImport(t.Context(), other.scope, uuid.New().String(), r.ID)
			return err
		}(),
	} {
		if !errors.Is(err, ledger.ErrImport) {
			t.Errorf("%s from another space: %v", name, err)
		}
	}
	if list, err := other.Imports(t.Context(), other.scope); err != nil || len(list) != 0 {
		t.Error("list of another space:", list, err)
	}

	as := func(role space.Role) space.Scope {
		setRole(t, s, "anna", role, "")
		scope, err := space.NewService(s).Authorize(t.Context(), "anna", b.scope.SpaceID(), space.View)
		if err != nil {
			t.Fatal(err)
		}
		return scope
	}
	prepare := func(scope space.Scope) error {
		r, err := b.PrepareImport(t.Context(), scope, uuid.New().String(), ledger.ImportInput{AccountID: bank, File: row, Mapping: columns(false)})
		if err != nil {
			return err
		}
		if r, err = b.ChooseRows(t.Context(), scope, r.ID, r.Token, nil); err != nil {
			return err
		}
		return b.DiscardImport(t.Context(), scope, r.ID, r.Token)
	}
	reviewer, viewer := as(space.Reviewer), as(space.Viewer)
	if err := prepare(reviewer); err != nil {
		t.Error("reviewer:", err)
	}
	if err := prepare(viewer); !errors.Is(err, space.ErrForbidden) {
		t.Error("viewer:", err)
	}
	for _, scope := range []space.Scope{reviewer, viewer} {
		_, book := b.BookImport(t.Context(), scope, uuid.New().String(), r.ID, r.Token, "en")
		_, undo := b.UndoImport(t.Context(), scope, uuid.New().String(), r.ID)
		_, record := b.Record(t.Context(), scope, uuid.New().String(), ledger.Input{})
		for _, err := range []error{book, undo, record} {
			if !errors.Is(err, space.ErrForbidden) {
				t.Errorf("%s: %v", scope.Role(), err)
			}
		}
	}
}

func TestUndo(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	b := newBook(t, s, "anna")
	bank, food := b.account(t, ledger.Asset, "CHF"), b.named(t, ledger.Expense, "Groceries")
	var payments []payment
	for i := range 4 {
		payments = append(payments, payment{"2026-05-01", "-1" + fmt.Sprint(i), "Shop", ""})
	}
	content := file(payments...)
	draft := b.prepare(t, bank, content, columns(false))
	if _, err := b.UndoImport(t.Context(), b.scope, uuid.New().String(), draft.ID); !errors.Is(err, ledger.ErrImportState) {
		t.Error("undo of a draft:", err)
	}
	for i := range 4 {
		draft = b.choose(t, draft, ledger.Choice{Number: i + 1, CategoryID: food})
	}
	done := b.commit(t, draft)
	get := func(i int) ledger.History {
		h, err := b.Transaction(t.Context(), b.scope, done.Rows[i].TransactionID)
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	first, second, third := get(0), get(1), get(2)
	corrected, err := b.Correct(t.Context(), b.scope, uuid.New().String(), first.ID, first.Transaction.Version, spend(bank, "2026-05-01", food, "99"))
	if err != nil {
		t.Fatal(err)
	}
	refund := spend(bank, "2026-05-02", food, "1")
	refund.Kind, refund.Refunds = ledger.Refund, second.ID
	refunded := b.record(t, refund)
	if _, err := b.Delete(t.Context(), b.scope, uuid.New().String(), third.ID, third.Transaction.Version); err != nil {
		t.Fatal(err)
	}
	before := b.balance(t, bank)
	var changed ledger.UndoError
	if _, err := b.UndoImport(t.Context(), b.scope, uuid.New().String(), done.ID); !errors.As(err, &changed) ||
		!slices.Equal(changed.TransactionIDs, []string{first.ID, second.ID}) {
		t.Fatal(changed, err)
	}
	if got := b.balance(t, bank); got != before {
		t.Error("half undone:", got)
	}
	// A correction stays a reason, even if that version was deleted: somebody
	// worked on it. Without the refund, only this one is left.
	if _, err := b.Delete(t.Context(), b.scope, uuid.New().String(), refunded.ID, refunded.Transaction.Version); err != nil {
		t.Fatal(err)
	}
	if _, err := b.UndoImport(t.Context(), b.scope, uuid.New().String(), done.ID); !errors.As(err, &changed) ||
		!slices.Equal(changed.TransactionIDs, []string{corrected.ID}) {
		t.Fatal(changed, err)
	}

	other := b.account(t, ledger.Asset, "CHF")
	clean := b.commit(t, b.prepare(t, other, content, columns(false)))
	op := uuid.New().String()
	for range 2 {
		if _, err := b.UndoImport(t.Context(), b.scope, op, clean.ID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := b.UndoImport(t.Context(), b.scope, uuid.New().String(), clean.ID); !errors.Is(err, ledger.ErrImportState) {
		t.Error("undone twice:", err)
	}
	if got := b.balance(t, other); got != "0.00" || len(b.list(t, other, false)) != 0 || len(b.list(t, other, true)) != 4 {
		t.Error(got)
	}
	again := b.prepare(t, other, content, columns(false))
	if again.BookedAs != "" {
		t.Error("an undone import counts as booked")
	}
	wantStates(t, again, "new book", "new book", "new book", "new book")
	b.commit(t, again)
	if got := b.balance(t, other); got != "-46.00" {
		t.Error(got)
	}
}

func TestSimultaneousImports(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	b := newBook(t, s, "anna")
	bank := b.account(t, ledger.Asset, "CHF")
	content := file(payment{"2026-06-01", "-10", "Shop", ""}, payment{"2026-06-01", "-10", "Shop", ""})
	var drafts []ledger.Review
	for range 8 {
		drafts = append(drafts, b.prepare(t, bank, content, columns(false)))
	}
	// Eight drafts of one file, each booked by two tabs with one operation and
	// by another tab with its own.
	var wg sync.WaitGroup
	var mu sync.Mutex
	won := map[string]bool{}
	for _, d := range drafts {
		shared := uuid.New().String()
		for _, op := range []string{shared, shared, uuid.New().String()} {
			wg.Go(func() {
				_, err := b.BookImport(t.Context(), b.scope, op, d.ID, d.Token, "en")
				switch {
				case err == nil:
					mu.Lock()
					won[d.ID] = true
					mu.Unlock()
				case !errors.Is(err, ledger.ErrConflict) && !errors.Is(err, ledger.ErrImportState):
					t.Error(err)
				}
			})
		}
	}
	wg.Wait()
	if len(won) != 1 {
		t.Errorf("%d drafts were booked", len(won))
	}
	if got := b.balance(t, bank); got != "-20.00" {
		t.Error(got)
	}
	if _, err := b.PrepareImport(t.Context(), b.scope, uuid.New().String(), ledger.ImportInput{AccountID: bank, File: content, Mapping: columns(false), Part: 2}); !errors.Is(err, ledger.ErrPart) {
		t.Error(err)
	}

	// Repeating the upload gives the same draft.
	op := uuid.New().String()
	in := ledger.ImportInput{AccountID: bank, File: content, Mapping: columns(false)}
	first, err := b.PrepareImport(t.Context(), b.scope, op, in)
	if err != nil {
		t.Fatal(err)
	}
	second, err := b.PrepareImport(t.Context(), b.scope, op, in)
	if err != nil || second.ID != first.ID {
		t.Error(second.ID, err)
	}
	in.File = append(in.File, '\n')
	if _, err := b.PrepareImport(t.Context(), b.scope, op, in); !errors.Is(err, ledger.ErrOperation) {
		t.Error("other file with the same operation:", err)
	}
}

// TestRandomOverlaps cuts a random statement into overlapping files of whole
// days. Importing them in any order must give the same as one import.
func TestRandomOverlaps(t *testing.T) {
	t.Parallel()
	s := newVolumeStore(t)
	// In one space, the opposite amounts would look like transfers.
	r := rand.New(rand.NewPCG(11, 12))
	for round := range rounds(24) {
		unique := round%2 == 0
		var all [][]payment // by day
		n := 0
		for day := range 20 {
			var payments []payment
			for range r.IntN(5) { // few amounts and texts, so that many rows are equal
				n++
				p := payment{time.Date(2026, 7, 1+day, 0, 0, 0, 0, time.UTC).Format(time.DateOnly),
					fmt.Sprintf("%d.%d", r.IntN(7)-3, 1+r.IntN(2)), []string{"Shop", "Coffee"}[r.IntN(2)], ""}
				if unique {
					p[3] = fmt.Sprintf("R%d", n)
				}
				payments = append(payments, p)
			}
			all = append(all, payments)
		}
		another, b := newBook(t, s, fmt.Sprintf("whole%d", round)), newBook(t, s, fmt.Sprintf("cut%d", round))
		whole := another.account(t, ledger.Asset, "CHF")
		if n == 0 {
			continue
		}
		another.commit(t, another.prepare(t, whole, file(slices.Concat(all...)...), columns(unique)))

		var pieces [][]payment
		for from := 0; from < len(all); {
			to := min(len(all), from+1+r.IntN(8))
			pieces = append(pieces, slices.Concat(all[max(0, from-r.IntN(5)):to]...))
			from = to
		}
		pieces = append(pieces, pieces[r.IntN(len(pieces))])
		r.Shuffle(len(pieces), func(i, j int) { pieces[i], pieces[j] = pieces[j], pieces[i] })
		cut := b.account(t, ledger.Asset, "CHF")
		for _, p := range pieces {
			if len(p) == 0 {
				continue
			}
			draft := b.prepare(t, cut, file(p...), columns(unique))
			for _, row := range draft.Rows {
				if row.Action == "" {
					t.Fatalf("round %d: %+v", round, row)
				}
			}
			b.commit(t, draft)
		}
		days := func(b book, account string) (out []string) {
			for _, item := range b.list(t, account, false) {
				out = append(out, string(item.Date)+item.Change.Decimal()+item.Labels.Note)
			}
			slices.Sort(out)
			return out
		}
		if got, want := days(b, cut), days(another, whole); len(want) != n || !slices.Equal(got, want) {
			t.Fatalf("round %d: %d transactions, want %d", round, len(got), len(want))
		}
	}
}

// TestKillDuringImport books the same numbered files again and again.
func TestKillDuringImport(t *testing.T) {
	t.Parallel()
	s, path, key := newStore(t)
	b := newBook(t, s, "anna")
	bank := b.account(t, ledger.Asset, "CHF")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	confirmed := 0
	for round := 1; round <= 6; round++ {
		confirmed += crash(t, "import:"+b.scope.SpaceID(), path, key, crashDelay(round))
		s, err := Open(t.Context(), path, key)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Check(t.Context()); err != nil {
			t.Fatal(err)
		}
		var imports, lines, entries, loose, events int
		if err := s.db.QueryRow(`SELECT (SELECT count(*) FROM statement_import WHERE state = 'booked'),
			(SELECT count(*) FROM statement_row WHERE transaction_id IS NOT NULL), (SELECT count(*) FROM entry WHERE sealed = 1),
			(SELECT count(*) FROM statement_row r JOIN statement_import i ON i.id = r.import_id WHERE i.state = 'draft' AND r.state <> ''),
			(SELECT count(*) FROM audit_event a JOIN operation o ON o.result_id = a.subject_id WHERE action = 'import.booked' AND o.id LIKE '%-8001-%')`).
			Scan(&imports, &lines, &entries, &loose, &events); err != nil {
			t.Fatal(err)
		}
		if lines != imports*crashRows || entries != lines || loose != 0 || events != imports || imports < confirmed {
			t.Fatalf("round %d: %d imports, %d confirmed, %d lines, %d entries, %d half, %d events", round, imports, confirmed, lines, entries, loose, events)
		}
		if got, want := openBook(t, s, "anna", b.scope.SpaceID()).balance(t, bank), fmt.Sprintf("-%d.00", entries); entries > 0 && got != want {
			t.Fatalf("balance %s, want %s", got, want)
		}
		confirmed = imports
		_ = s.Close()
	}
	t.Logf("%d imports survived 6 kills", confirmed)
}

const crashRows = 20

// importUntilKilled numbers its operations, so the next child repeats them.
// It reports only new imports.
func importUntilKilled(t *testing.T, b book) {
	bank := find(t, b, func(a ledger.Account) bool { return a.Name == "test" }).ID
	for i := 0; ; i++ {
		var rows []payment
		for n := range crashRows {
			rows = append(rows, payment{time.Date(2000, 1, 1+i, 0, 0, 0, 0, time.UTC).Format(time.DateOnly), "-1", fmt.Sprintf("Row %d", n), ""})
		}
		r, err := b.PrepareImport(t.Context(), b.scope, fmt.Sprintf("00000000-0000-7000-8000-%012d", i),
			ledger.ImportInput{AccountID: bank, File: file(rows...), Mapping: columns(false)})
		if err != nil {
			t.Fatal(err)
		}
		if r.State == ledger.ImportBooked {
			continue
		}
		if _, err := b.BookImport(t.Context(), b.scope, fmt.Sprintf("00000000-0000-7000-8001-%012d", i), r.ID, r.Token, "en"); err != nil {
			t.Fatal(err)
		}
		fmt.Println("done")
	}
}

// TestImportTriggers goes around the application.
func TestImportTriggers(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	b := newBook(t, s, "anna")
	bank, food := b.account(t, ledger.Asset, "CHF"), b.named(t, ledger.Expense, "Groceries")
	elsewhere := b.record(t, spend(b.account(t, ledger.Asset, "CHF"), "2026-01-01", food, "1"))
	one := file(payment{"2026-01-01", "-1", "X", ""})
	booked := b.commit(t, b.prepare(t, bank, one, columns(false)))
	draft := b.prepare(t, bank, one, columns(false))
	set := func(table, id, change string) string {
		key := "id"
		if table == "statement_row" {
			key = "import_id"
		}
		return fmt.Sprintf("UPDATE %s SET %s WHERE %s = '%s'", table, change, key, id)
	}
	for _, c := range []struct{ name, want, statement string }{
		{"text of a draft", "cannot change", set("statement_row", draft.ID, "text = 'Y'")},
		{"amount", "cannot change", set("statement_row", booked.ID, "minor = 5")},
		{"choice after booking", "only drafts", set("statement_row", booked.ID, "action = 'skip'")},
		{"new transaction for a line", "only drafts", set("statement_row", booked.ID, "transaction_id = '"+elsewhere.ID+"'")},
		{"release of a draft", "only lines", set("statement_row", draft.ID, "released = 1")},
		{"transaction of another account", "of its account", set("statement_row", draft.ID, "transaction_id = '"+elsewhere.ID+"'")},
		{"second line", "UNIQUE", set("statement_row", draft.ID, "transaction_id = '"+booked.Rows[0].TransactionID+"'")},
		{"file of an import", "cannot change", set("statement_import", booked.ID, "part = 2")},
		{"format of an import", "cannot change", set("statement_import", draft.ID, "format = 'pdf'")},
		{"source of an import", "cannot change", set("statement_import", draft.ID, "source = 'x'")},
		{"draft again", "booked once", set("statement_import", booked.ID, "state = 'draft', booked_by = NULL, booked_at = NULL")},
		{"undone with lines", "released first", set("statement_import", booked.ID, "state = 'undone', undone_by = 'anna', undone_at = 'x'")},
		{"undone draft", "booked once", set("statement_import", draft.ID, "state = 'undone', booked_by = 'anna', booked_at = 'x', undone_by = 'anna', undone_at = 'x'")},
		{"delete a booked import", "only drafts", "DELETE FROM statement_import WHERE id = '" + booked.ID + "'"},
		{"delete a booked row", "only drafts", "DELETE FROM statement_row WHERE import_id = '" + booked.ID + "'"},
		{"unknown role", "CHECK", "DROP TRIGGER membership_last_owner; UPDATE membership SET role = 'king'"},
		{"mark a category", "cannot change", "UPDATE account SET uncategorized = 1 WHERE id = '" + food + "'"},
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

	// The audit trail names the import, never its content.
	var events, texts int
	if err := s.db.QueryRow(`SELECT count(*) FILTER (WHERE action IN ('import.prepared', 'import.booked')),
		count(*) FILTER (WHERE action LIKE 'import.%' AND subject_id NOT IN (SELECT id FROM statement_import)) FROM audit_event`).Scan(&events, &texts); err != nil || events != 3 || texts != 0 {
		t.Error(events, texts, err)
	}
}

// TestImportMigration checks that the rebuilt table keeps its content.
func TestImportMigration(t *testing.T) {
	t.Parallel()
	path, key := filepath.Join(t.TempDir(), "old.db"), vault.NewDatabaseKey()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	s, err := Open(t.Context(), path, key)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	all, err := loadMigrations(migrationFiles)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.migrate(t.Context(), all[:11], nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO person (id, login_name, password_hash, created_at) VALUES ('anna', 'anna', '', ''), ('bea', 'bea', '', '');
		INSERT INTO space VALUES ('s', 'shared', 'Home', 'CHF', 1, 1, '');
		INSERT INTO membership VALUES ('s', 'anna', 'owner', 'a'), ('s', 'bea', 'viewer', 'b')`); err != nil {
		t.Fatal(err)
	}
	if err := s.Migrate(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	var got string
	if err := s.db.QueryRow("SELECT group_concat(space_id || person_id || role || created_at, ' ' ORDER BY person_id) FROM membership").Scan(&got); err != nil || got != "sannaownera sbeaviewerb" {
		t.Error(got, err)
	}
	if _, err := s.db.Exec("UPDATE membership SET role = 'reviewer' WHERE person_id = 'bea'"); err != nil {
		t.Error(err)
	}
}
