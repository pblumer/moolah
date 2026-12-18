package ledger

import (
	"context"
	"maps"
	"slices"
	"strings"
	"time"
	"uuid"

	"github.com/pblumer/moolah/internal/money"
	"github.com/pblumer/moolah/internal/space"
)

const pageSize = 100

// EntryKind is what a person calls an entry.
type EntryKind string

const (
	Spending       EntryKind = "expense"
	Earning        EntryKind = "income"
	Transfer       EntryKind = "transfer" // also pays a credit card
	Refund         EntryKind = "refund"   // reduces the categories of an expense
	OpeningBalance EntryKind = "opening"
	Sent           EntryKind = "sent"     // to another space
	Received       EntryKind = "received" // from another space
	Journal        EntryKind = "journal"  // posted directly, without a form
)

// Input describes a transaction the way a person enters it. Amounts are
// decimal numbers in the currency of the account, and positive except for
// opening balances. Fields that the kind does not use must be empty.
type Input struct {
	Kind        EntryKind   `json:"kind"`
	Date        Date        `json:"date"`
	AccountID   string      `json:"account_id"`
	ToAccountID string      `json:"to_account_id"` // of a transfer
	Amount      string      `json:"amount"`        // of a transfer, movement or opening balance
	Parts       []InputPart `json:"parts"`         // of the other kinds
	Refunds     string      `json:"refunds"`       // the expense that a refund belongs to
	// Both are set to record the two sides of a movement at once.
	OtherSpaceID   string `json:"other_space_id,omitempty"`
	OtherAccountID string `json:"other_account_id,omitempty"`
}

// InputPart is the amount for one category.
type InputPart struct {
	CategoryID string `json:"category_id"`
	Amount     string `json:"amount"`
}

// Part of a transaction.
type Part struct {
	CategoryID string
	Amount     money.Amount
}

// Transaction is one version of what a person entered.
type Transaction struct {
	ID          string
	Version     string // ID of the entry
	Kind        EntryKind
	Date        Date
	AccountID   string
	ToAccountID string
	Amount      money.Amount // total; signed for opening balances
	Parts       []Part
	Refunds     string
	Corrected   bool      // is not the first version
	Deleted     bool      // only set on the last version
	Link        LinkState // only of current movements
}

// Version says who recorded a version and who ended it, if somebody did.
type Version struct {
	Transaction
	By, EndedBy string
	At, EndedAt time.Time
}

// History has all versions, oldest first, and the refunds of an expense.
type History struct {
	Transaction // the last version
	Versions    []Version
	RefundedBy  []Transaction
	Other       *OtherSide // of a movement, if the person may view it
}

// ListItem is a transaction as seen from one account.
type ListItem struct {
	Transaction
	Change  money.Amount
	Balance money.Amount // of the account after this transaction
}

// Cursor is a place in a list that is sorted by date and transaction.
type Cursor struct {
	Date          Date
	TransactionID string
}

// view is the opposite of entry: the first posting belongs to the account.
func (e Entry) view() Transaction {
	first := e.Postings[0]
	t := Transaction{ID: e.TransactionID, Version: e.ID, Kind: e.Kind, Date: e.Date, AccountID: first.AccountID,
		Amount: first.Amount, Refunds: e.Refunds, Corrected: e.ID != e.TransactionID, Link: e.Link}
	if e.Kind == Spending || e.Kind == Transfer || e.Kind == Sent {
		t.Amount = first.Amount.Neg()
	}
	switch e.Kind {
	case Transfer:
		t.ToAccountID = e.Postings[1].AccountID
	case Spending, Earning, Refund:
		for _, p := range e.Postings[1:] {
			if e.Kind != Spending {
				p.Amount = p.Amount.Neg()
			}
			t.Parts = append(t.Parts, Part{p.AccountID, p.Amount})
		}
	}
	return t
}

// entry turns the input into postings.
func (s *Service) entry(ctx context.Context, scope space.Scope, in Input) (Entry, error) {
	all, err := s.store.Accounts(ctx, scope)
	if err != nil {
		return Entry{}, err
	}
	accounts := map[string]Account{}
	single := map[Kind]string{}
	for _, a := range all {
		accounts[a.ID] = a
		if a.Kind == Opening || a.Kind == Clearing {
			single[a.Kind] = a.ID
		}
	}
	account := accounts[in.AccountID]
	if !account.holdsMoney() {
		return Entry{}, ErrAccount
	}
	parse := func(text string) (money.Amount, error) {
		a, err := money.Parse(text, account.Currency)
		if err == nil && (a.Sign() == 0 || a.Sign() < 0 && in.Kind != OpeningBalance) {
			err = ErrPostings
		}
		return a, err
	}
	e := Entry{Kind: in.Kind, Refunds: in.Refunds, Draft: Draft{Date: in.Date}}
	simple := in.Kind == Transfer || in.Kind == OpeningBalance || in.Kind.movement()
	if simple == (in.Amount == "") || simple != (len(in.Parts) == 0) || (in.Kind == Transfer) != (in.ToAccountID != "") ||
		(in.Kind == Refund) != (in.Refunds != "") || (in.OtherSpaceID == "") != (in.OtherAccountID == "") ||
		in.OtherSpaceID != "" && !in.Kind.movement() {
		return Entry{}, ErrTransaction
	}
	if simple {
		amount, err := parse(in.Amount)
		if err != nil {
			return Entry{}, err
		}
		switch in.Kind {
		case OpeningBalance:
			e.Postings = []Posting{{account.ID, amount}, {single[Opening], amount.Neg()}}
			return e, e.validate()
		case Sent:
			e.Postings = []Posting{{account.ID, amount.Neg()}, {single[Clearing], amount}}
			return e, e.validate()
		case Received:
			e.Postings = []Posting{{account.ID, amount}, {single[Clearing], amount.Neg()}}
			return e, e.validate()
		}
		to := accounts[in.ToAccountID]
		if !to.holdsMoney() {
			return Entry{}, ErrAccount
		}
		if to.ID == account.ID || to.Currency != account.Currency {
			return Entry{}, ErrTransaction
		}
		e.Postings = []Posting{{account.ID, amount.Neg()}, {to.ID, amount}}
		return e, e.validate()
	}

	categoryType := Expense
	switch in.Kind {
	case Spending, Refund:
	case Earning:
		categoryType = Income
	default:
		return Entry{}, ErrTransaction
	}
	total, err := money.New(0, account.Currency)
	if err != nil {
		return Entry{}, err
	}
	e.Postings = []Posting{{AccountID: account.ID}}
	used := map[string]bool{}
	for _, part := range in.Parts {
		category, ok := accounts[part.CategoryID]
		if !ok || category.Kind != Category {
			return Entry{}, ErrAccount
		}
		if category.Type != categoryType || used[category.ID] {
			return Entry{}, ErrTransaction
		}
		used[category.ID] = true
		amount, err := parse(part.Amount)
		if err != nil {
			return Entry{}, err
		}
		if total, err = total.Add(amount); err != nil {
			return Entry{}, err
		}
		if in.Kind != Spending {
			amount = amount.Neg()
		}
		e.Postings = append(e.Postings, Posting{category.ID, amount})
	}
	if in.Kind == Spending {
		total = total.Neg()
	}
	e.Postings[0].Amount = total
	return e, e.validate()
}

// Record adds a transaction.
func (s *Service) Record(ctx context.Context, scope space.Scope, operation string, in Input) (History, error) {
	if !scope.Can(space.Post) {
		return History{}, space.ErrForbidden
	}
	op, err := newOperation(scope, operation, "transaction.record", in)
	if err != nil {
		return History{}, err
	}
	e, err := s.entry(ctx, scope, in)
	if err != nil {
		return History{}, err
	}
	if in.Kind == Refund {
		if _, err := s.store.Transaction(ctx, scope, in.Refunds); err != nil {
			return History{}, err
		}
	}
	var id string
	if in.OtherSpaceID != "" {
		id, err = s.recordBoth(ctx, scope, op, e, in)
	} else {
		id, err = s.store.Post(ctx, scope, op, s.stamp(scope, e))
	}
	if err != nil {
		return History{}, err
	}
	return s.Transaction(ctx, scope, id)
}

// version finds one version of a transaction, also if it is no longer current.
func (s *Service) version(ctx context.Context, scope space.Scope, id, version string) (Entry, error) {
	entries, err := s.store.Transaction(ctx, scope, id)
	if err != nil {
		return Entry{}, err
	}
	i := slices.IndexFunc(entries, func(e Entry) bool { return e.ID == version && e.Reverses == "" })
	if i < 0 {
		return Entry{}, ErrNotFound
	}
	return entries[i], nil
}

// Correct replaces a version by a reversal and a new entry. The kind stays,
// and so do the expense of a refund and the account of an opening balance.
// If version is no longer current, the result is ErrReversed. The other side
// of a movement changes along if the person may change it.
func (s *Service) Correct(ctx context.Context, scope space.Scope, operation, id, version string, in Input) (History, error) {
	if !scope.Can(space.Post) {
		return History{}, space.ErrForbidden
	}
	op, err := newOperation(scope, operation, "transaction.correct", []any{id, version, in})
	if err != nil {
		return History{}, err
	}
	old, err := s.version(ctx, scope, id, version)
	if err != nil {
		return History{}, err
	}
	e, err := s.entry(ctx, scope, in)
	if err != nil {
		return History{}, err
	}
	if e.Kind != old.Kind || e.Refunds != old.Refunds || in.OtherSpaceID != "" ||
		e.Kind == OpeningBalance && e.Postings[0].AccountID != old.Postings[0].AccountID {
		return History{}, ErrTransaction
	}
	unchanged := old.ReversedBy == "" && e.Date == old.Date && slices.Equal(e.Postings, old.Postings)
	if !unchanged {
		e.TransactionID = id
		other, theirs, err := s.counterpart(ctx, scope, old)
		if err != nil {
			return History{}, err
		}
		if other != nil {
			err = s.correctBoth(ctx, scope, *other, op, old, e, theirs)
		} else {
			_, err = s.store.Post(ctx, scope, op, s.stamp(scope, old.opposite()), s.stamp(scope, e))
		}
		if err != nil {
			return History{}, err
		}
	}
	return s.Transaction(ctx, scope, id)
}

// Delete reverses the current version. The history remains. The other side of a
// movement is reversed along if the person may change it.
func (s *Service) Delete(ctx context.Context, scope space.Scope, operation, id, version string) (History, error) {
	if !scope.Can(space.Post) {
		return History{}, space.ErrForbidden
	}
	op, err := newOperation(scope, operation, "transaction.delete", []string{id, version})
	if err != nil {
		return History{}, err
	}
	old, err := s.version(ctx, scope, id, version)
	if err != nil {
		return History{}, err
	}
	other, theirs, err := s.counterpart(ctx, scope, old)
	if err != nil {
		return History{}, err
	}
	if other != nil {
		_, err = s.store.PostPair(ctx, op, "entry.reversed", Change{scope, []Entry{s.stamp(scope, old.opposite())}},
			Change{*other, []Entry{s.stamp(*other, theirs.opposite())}}, &Pair{old.ID, theirs.ID}, nil)
	} else {
		_, err = s.store.Post(ctx, scope, op, s.stamp(scope, old.opposite()))
	}
	if err != nil {
		return History{}, err
	}
	return s.Transaction(ctx, scope, id)
}

func (e Entry) opposite() Entry {
	o := Entry{Kind: e.Kind, TransactionID: e.TransactionID, Refunds: e.Refunds, Reverses: e.ID, Draft: Draft{Date: e.Date}}
	for _, p := range e.Postings {
		o.Postings = append(o.Postings, Posting{p.AccountID, p.Amount.Neg()})
	}
	return o
}

// stamp makes an entry ready to be stored.
func (s *Service) stamp(scope space.Scope, e Entry) Entry {
	e.ID, e.CreatedBy, e.CreatedAt = uuid.NewV7().String(), scope.PersonID(), s.now()
	if e.TransactionID == "" {
		e.TransactionID = e.ID
	}
	return e
}

// Transaction returns a transaction with its history.
func (s *Service) Transaction(ctx context.Context, scope space.Scope, id string) (History, error) {
	entries, err := s.store.Transaction(ctx, scope, id)
	if err != nil {
		return History{}, err
	}
	reversals := map[string]Entry{}
	for _, e := range entries {
		if e.Reverses != "" {
			reversals[e.Reverses] = e
		}
	}
	var h History
	for _, e := range entries {
		if e.Reverses != "" {
			continue
		}
		v := Version{Transaction: e.view(), By: e.Author, At: e.CreatedAt}
		if r, ok := reversals[e.ID]; ok {
			v.EndedBy, v.EndedAt = r.Author, r.CreatedAt
		}
		h.Versions = append(h.Versions, v)
	}
	last := &h.Versions[len(h.Versions)-1]
	last.Deleted = !last.EndedAt.IsZero()
	h.Transaction = last.Transaction
	if h.Kind.movement() && !h.Deleted {
		if h.Other, err = s.otherSide(ctx, scope, h.Transaction.Version); err != nil {
			return History{}, err
		}
	}
	refunds, err := s.store.Refunds(ctx, scope, id)
	if err != nil {
		return History{}, err
	}
	for _, e := range refunds {
		h.RefundedBy = append(h.RefundedBy, e.view())
	}
	return h, nil
}

// Transactions lists those of an account, newest first, starting after a
// cursor if there is one. next is nil at the end. Deleted transactions have
// their own list, in which the balances have no meaning.
func (s *Service) Transactions(ctx context.Context, scope space.Scope, accountID string, after *Cursor, deleted bool) (items []ListItem, next *Cursor, err error) {
	a, err := s.store.Account(ctx, scope, accountID)
	if err != nil {
		return nil, nil, err
	}
	if !a.holdsMoney() {
		return nil, nil, ErrAccount
	}
	entries, balances, err := s.store.AccountEntries(ctx, scope, accountID, after, deleted, pageSize+1)
	if err != nil {
		return nil, nil, err
	}
	for i, e := range entries {
		if i == pageSize {
			last := items[i-1]
			return items, &Cursor{last.Date, last.ID}, nil
		}
		item := ListItem{Transaction: e.view(), Balance: balances[i]}
		item.Deleted = deleted
		if item.Change, err = money.New(0, a.Currency); err != nil {
			return nil, nil, err
		}
		for _, p := range e.Postings {
			if p.AccountID == accountID {
				if item.Change, err = item.Change.Add(p.Amount); err != nil {
					return nil, nil, err
				}
			}
		}
		items = append(items, item)
	}
	return items, nil, nil
}

// Totals are the income and expenses of a period in one currency.
type Totals struct {
	Currency              string
	Income, Expenses, Net money.Amount
	// Movements to and from other spaces are neither income nor expenses.
	Sent, Received money.Amount
	Categories     []Part // income and expenses are both positive
}

// Month adds up a month such as "2026-12", one result per currency. Transfers
// and opening balances are left out.
func (s *Service) Month(ctx context.Context, scope space.Scope, month string) ([]Totals, error) {
	first, err := ParseDate(month + "-01")
	if err != nil {
		return nil, err
	}
	accounts, err := s.store.Accounts(ctx, scope)
	if err != nil {
		return nil, err
	}
	sums, err := s.store.CategorySums(ctx, scope, first, Date(month+"-31"))
	if err != nil {
		return nil, err
	}
	movements, err := s.store.MovementSums(ctx, scope, first, Date(month+"-31"))
	if err != nil {
		return nil, err
	}
	totals := map[string]*Totals{}
	in := func(currency string) (*Totals, error) {
		if totals[currency] == nil {
			zero, err := money.New(0, currency)
			if err != nil {
				return nil, err
			}
			totals[currency] = &Totals{Currency: currency, Income: zero, Expenses: zero, Net: zero, Sent: zero, Received: zero}
		}
		return totals[currency], nil
	}
	for kind, sums := range movements {
		for _, sum := range sums {
			if sum.Sign() == 0 {
				continue
			}
			t, err := in(sum.Currency())
			if err != nil {
				return nil, err
			}
			if kind == string(Sent) {
				t.Sent = sum
			} else {
				t.Received = sum.Neg()
			}
		}
	}
	for _, a := range accounts {
		for _, sum := range sums[a.ID] {
			if sum.Sign() == 0 {
				continue
			}
			t, err := in(sum.Currency())
			if err != nil {
				return nil, err
			}
			if t.Net, err = t.Net.Sub(sum); err != nil {
				return nil, err
			}
			total := &t.Expenses
			if a.Type == Income {
				total, sum = &t.Income, sum.Neg()
			}
			if *total, err = total.Add(sum); err != nil {
				return nil, err
			}
			t.Categories = append(t.Categories, Part{a.ID, sum})
		}
	}
	out := []Totals{}
	for _, t := range slices.SortedFunc(maps.Values(totals), func(a, b *Totals) int { return strings.Compare(a.Currency, b.Currency) }) {
		out = append(out, *t)
	}
	return out, nil
}
