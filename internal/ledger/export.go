package ledger

import (
	"context"
	"slices"

	"github.com/pblumer/moolah/internal/money"
	"github.com/pblumer/moolah/internal/space"
)

// exportBatch is how many entries an export reads at once.
const exportBatch = 1000

// Effect is what a transaction did to one account, for one category if it has
// any. The amounts of all effects of an account add up to its balance, and the
// converted ones of a category to what the monthly reports show.
type Effect struct {
	TransactionID string
	Date          Date
	Kind          EntryKind
	AccountID     string
	OtherID       string // the other account of a transfer or exchange
	CategoryID    string
	Amount        money.Amount // what it added to the account
	// Converted is in the currency of the space; without a currency if there is
	// no rate.
	Converted money.Amount
	Original  money.Amount // paid abroad; only in the first effect of a transaction
	Labels    Labels
}

// Effects calls each for everything that counts between two days, both
// included, ordered by day.
func (s *Service) Effects(ctx context.Context, scope space.Scope, from, to Date, each func(Effect) error) error {
	for _, d := range []Date{from, to} {
		if _, err := ParseDate(string(d)); err != nil {
			return err
		}
	}
	// Entries never change, so their IDs are enough to keep what counts now.
	ids, err := s.store.EntryIDs(ctx, scope, from, to)
	if err != nil {
		return err
	}
	conv, err := s.converter(ctx, scope, to)
	if err != nil {
		return err
	}
	accounts, err := s.store.Accounts(ctx, scope)
	if err != nil {
		return err
	}
	money, categories := map[string]bool{}, map[string]bool{}
	for _, a := range accounts {
		money[a.ID], categories[a.ID] = a.holdsMoney(), a.Kind == Category
	}
	for batch := range slices.Chunk(ids, exportBatch) {
		entries, err := s.store.Entries(ctx, scope, batch)
		if err != nil {
			return err
		}
		for _, e := range entries {
			effects, err := e.effects(money, categories, conv)
			if err != nil {
				return err
			}
			for _, r := range effects {
				if err := each(r); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// effects makes one of each posting on the other side if the entry has a single
// account, otherwise one of each account. That covers everything that a person
// can record.
func (e Entry) effects(money, categories map[string]bool, conv *converter) (out []Effect, err error) {
	var own, others []Posting
	for _, p := range e.Postings {
		if money[p.AccountID] {
			own = append(own, p)
		} else {
			others = append(others, p)
		}
	}
	add := func(account, other string, p Posting, reverse bool) error {
		r := Effect{TransactionID: e.TransactionID, Date: e.Date, Kind: e.Kind, AccountID: account, OtherID: other,
			Amount: p.Amount, Labels: e.Labels}
		// Reports convert the same posting, so both are rounded alike.
		converted, ok, err := conv.convert(p.Amount, e.Date)
		if err != nil {
			return err
		}
		if ok {
			r.Converted = converted
		}
		if reverse {
			r.Amount, r.Converted = r.Amount.Neg(), r.Converted.Neg()
		}
		if categories[p.AccountID] {
			r.CategoryID = p.AccountID
		}
		if len(out) == 0 && e.Original.Currency() != "" {
			if r.Original = e.Original; r.Amount.Sign() < 0 {
				r.Original = r.Original.Neg()
			}
		}
		out = append(out, r)
		return nil
	}
	if len(own) == 1 {
		for _, p := range others {
			if err := add(own[0].AccountID, "", p, true); err != nil {
				return nil, err
			}
		}
		return out, nil
	}
	for i, p := range own {
		other := ""
		if len(own) == 2 {
			other = own[1-i].AccountID
		}
		if err := add(p.AccountID, other, p, false); err != nil {
			return nil, err
		}
	}
	return out, nil
}
