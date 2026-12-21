package recurring

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"
	"uuid"

	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/money"
	"github.com/pblumer/moolah/internal/space"
)

var (
	ErrTransferNotFound = errors.New("no such regular transfer")
	ErrTransferInvalid  = errors.New("a regular transfer needs two open accounts with the same currency, a day, an interval and a positive amount, unless it pays a card bill")
)

// Transfer moves money regularly between own accounts, or pays a card bill. A
// person confirmed, entered or rejected it. It never records a transaction.
type Transfer struct {
	ID           string
	State        State
	FromID, ToID string
	Schedule
	// Amount is zero for a card bill, which is what the card owed at the end
	// of the month before.
	Amount money.Amount
	// Payments are the transfers it was based on; none if entered by hand.
	Payments  []string
	Version   int64
	ChangedBy string // login name, when read
	ChangedAt time.Time
}

// Bill is whether it pays what the card owed.
func (t Transfer) Bill() bool { return t.Amount.Sign() == 0 }

// TransferInput is what a person enters. An empty amount pays a card bill.
type TransferInput struct {
	State    State       `json:"state"`
	FromID   string      `json:"from_id"`
	ToID     string      `json:"to_id"`
	Interval int         `json:"interval"` // months
	Due      ledger.Date `json:"due"`
	Amount   string      `json:"amount"`
	Currency string      `json:"currency"`
}

// TransferStore persists decisions. Every change adds an audit event in the
// same transaction.
type TransferStore interface {
	Transfers(ctx context.Context, scope space.Scope) ([]Transfer, error)
	// AddTransfer returns ledger.ErrConflict if somebody already decided about
	// one of the transfers, and ledger.ErrNotFound if one does not exist.
	AddTransfer(ctx context.Context, scope space.Scope, op ledger.Operation, t Transfer) (id string, err error)
	// ChangeTransfer and DeleteTransfer return ErrTransferNotFound, or
	// ledger.ErrConflict for an old version.
	ChangeTransfer(ctx context.Context, scope space.Scope, t Transfer) error
	DeleteTransfer(ctx context.Context, scope space.Scope, id string, version int64) error
	// TransferParts returns current transfers between accounts that hold
	// money. AccountID is where the money comes from, CategoryID where it goes.
	TransferParts(ctx context.Context, scope space.Scope, from, to ledger.Date) ([]Payment, error)
	LastDays(ctx context.Context, scope space.Scope, until ledger.Date) (map[string]ledger.Date, error)
}

// Transfers implements the use cases.
type Transfers struct {
	store  TransferStore
	ledger Ledger
	now    func() time.Time
}

// NewTransfers returns a service on a store.
func NewTransfers(store TransferStore, accounts Ledger) *Transfers {
	return &Transfers{store, accounts, time.Now}
}

// KnownTransfer is a confirmed transfer with those that settled it.
type KnownTransfer struct {
	Transfer
	Last *Payment
	// Paid are the transfers of the last three years that belong to it.
	Paid []Payment
}

// Dates lists the due days including both limits, with the transfer that
// settled each one.
func (k KnownTransfer) Dates(from, to ledger.Date) []Dated {
	return Known{Recurring: Recurring{Schedule: k.Schedule}, Paid: k.Paid}.Dates(from, to)
}

// TransferOverview has everything about the regular transfers of a space.
// The payments of a candidate come from Payment.AccountID and go to
// Payment.CategoryID.
type TransferOverview struct {
	Confirmed  []KnownTransfer
	Rejected   []Transfer
	Candidates []Series
}

// Overview looks at the last three years until today.
func (s *Transfers) Overview(ctx context.Context, scope space.Scope, today ledger.Date) (TransferOverview, error) {
	if today == "" {
		today = ledger.Date(s.now().Format(time.DateOnly))
	}
	if _, err := ledger.ParseDate(string(today)); err != nil {
		return TransferOverview{}, err
	}
	decided, err := s.store.Transfers(ctx, scope)
	if err != nil {
		return TransferOverview{}, err
	}
	accounts, err := s.ledger.Accounts(ctx, scope)
	if err != nil {
		return TransferOverview{}, err
	}
	payments, err := s.store.TransferParts(ctx, scope, moved(today, -historyYears, 0), today)
	if err != nil {
		return TransferOverview{}, err
	}
	reach, err := s.store.LastDays(ctx, scope, today)
	if err != nil {
		return TransferOverview{}, err
	}
	closed := map[string]bool{}
	for _, a := range accounts {
		closed[a.ID] = a.Closed
		if reach[a.ID] = max(reach[a.ID], moved(today, 0, -silentDays)); a.Closed {
			reach[a.ID] = today
		}
	}
	// Detection groups by counterparty, so that is where the money comes from.
	for i := range payments {
		payments[i].Counterparty = payments[i].AccountID
	}
	found := slices.DeleteFunc(detect(payments, reach), func(s Series) bool {
		last := s.Last()
		return closed[last.AccountID] || closed[last.CategoryID]
	})
	// A series belongs to the decision that was based on its transfers, and
	// otherwise to the first one between the same accounts.
	belongs := make([]int, len(found))
	for i, series := range found {
		belongs[i] = slices.IndexFunc(decided, func(t Transfer) bool { return t.based(series) })
	}
	for i, series := range found {
		if belongs[i] < 0 {
			belongs[i] = slices.IndexFunc(decided, func(t Transfer) bool { return t.between(series) })
		}
	}
	var out TransferOverview
	for at, t := range decided {
		if t.State == Rejected {
			out.Rejected = append(out.Rejected, t)
			continue
		}
		k := KnownTransfer{Transfer: t}
		for i, series := range found {
			if belongs[i] == at {
				if p := series.Last(); k.Last == nil || p.Date > k.Last.Date {
					k.Last = &p
				}
				k.Paid = append(k.Paid, series.Payments...)
			}
		}
		for _, p := range payments {
			if t.covers(p) && !slices.Contains(k.Paid, p) {
				k.Paid = append(k.Paid, p)
			}
		}
		slices.SortFunc(k.Paid, func(a, b Payment) int { return cmp.Compare(a.Date, b.Date) })
		out.Confirmed = append(out.Confirmed, k)
	}
	for i, series := range found {
		if belongs[i] < 0 {
			out.Candidates = append(out.Candidates, series)
		}
	}
	return out, nil
}

// based is whether a decision was based on transfers of a series.
func (t Transfer) based(s Series) bool {
	return slices.ContainsFunc(s.Payments, func(p Payment) bool { return slices.Contains(t.Payments, p.TransactionID) })
}

// between is whether a series has the accounts and interval of a decision.
func (t Transfer) between(s Series) bool {
	last := s.Last()
	return last.AccountID == t.FromID && last.CategoryID == t.ToID && s.Interval == t.Interval
}

// covers recognizes a transfer between the same accounts near a due day. A
// card bill can have any amount.
func (t Transfer) covers(p Payment) bool {
	if p.AccountID != t.FromID || p.CategoryID != t.ToID {
		return false
	}
	_, away := t.rhythm().nearest(read(p.Date))
	return slices.Contains(t.Payments, p.TransactionID) || away <= tolerance[t.Interval] &&
		(t.Bill() || Recurring{Amount: t.Amount}.similar(p))
}

func (s *Transfers) check(ctx context.Context, scope space.Scope, in TransferInput) (Transfer, error) {
	t := Transfer{State: in.State, FromID: in.FromID, ToID: in.ToID, Schedule: Schedule{in.Interval, in.Due}}
	if t.State != Confirmed && t.State != Rejected || !slices.Contains(Intervals, t.Interval) || t.FromID == t.ToID {
		return Transfer{}, ErrTransferInvalid
	}
	if _, err := ledger.ParseDate(string(t.Due)); err != nil {
		return Transfer{}, err
	}
	accounts, err := s.ledger.Accounts(ctx, scope)
	if err != nil {
		return Transfer{}, err
	}
	find := func(id string) (ledger.Account, bool) {
		i := slices.IndexFunc(accounts, func(a ledger.Account) bool {
			return a.ID == id && (a.Kind == ledger.Bank || a.Kind == ledger.Cash || a.Kind == ledger.Card)
		})
		if i < 0 {
			return ledger.Account{}, false
		}
		return accounts[i], true
	}
	from, ok := find(t.FromID)
	to, ok2 := find(t.ToID)
	if !ok || !ok2 {
		return Transfer{}, ledger.ErrAccount
	}
	if from.Closed || to.Closed || from.Currency != to.Currency || in.Currency != from.Currency {
		return Transfer{}, ErrTransferInvalid
	}
	if in.Amount == "" && to.Kind == ledger.Card {
		t.Amount, err = money.New(0, in.Currency)
		return t, err
	}
	if t.Amount, err = money.Parse(in.Amount, in.Currency); err != nil {
		return Transfer{}, err
	}
	if t.Amount.Sign() <= 0 || t.Amount.Minor() > ledger.MaxMinor {
		return Transfer{}, ErrTransferInvalid
	}
	return t, nil
}

// Add keeps a decision about the transfers of a candidate, or a regular
// transfer entered by hand if there are none.
func (s *Transfers) Add(ctx context.Context, scope space.Scope, operation string, in TransferInput, payments []string) error {
	if !scope.CanAsPerson(space.Post) {
		return space.ErrForbidden
	}
	op, err := ledger.NewOperation(scope, operation, "transfer.add", []any{in, payments})
	if err != nil {
		return err
	}
	t, err := s.check(ctx, scope, in)
	if err != nil {
		return err
	}
	t.Payments = slices.Clone(payments)
	slices.Sort(t.Payments)
	if t.Payments = slices.Compact(t.Payments); len(t.Payments) > maxPayments || t.State == Rejected && len(t.Payments) == 0 {
		return ErrTransferInvalid
	}
	t.ID = uuid.NewV7().String()
	_, err = s.store.AddTransfer(ctx, scope, op, t)
	return err
}

// Change replaces what was entered. The transfers it is based on stay.
func (s *Transfers) Change(ctx context.Context, scope space.Scope, id string, version int64, in TransferInput) error {
	if !scope.CanAsPerson(space.Post) {
		return space.ErrForbidden
	}
	decided, err := s.store.Transfers(ctx, scope)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(decided, func(t Transfer) bool { return t.ID == id }) {
		return ErrTransferNotFound
	}
	t, err := s.check(ctx, scope, in)
	if err != nil {
		return err
	}
	t.ID, t.Version = id, version
	return s.store.ChangeTransfer(ctx, scope, t)
}

// Delete forgets a decision. If the transfers go on, they are proposed again.
func (s *Transfers) Delete(ctx context.Context, scope space.Scope, id string, version int64) error {
	if !scope.CanAsPerson(space.Post) {
		return space.ErrForbidden
	}
	return s.store.DeleteTransfer(ctx, scope, id, version)
}
