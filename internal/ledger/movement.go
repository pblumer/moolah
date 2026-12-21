package ledger

import (
	"context"
	"errors"
	"slices"

	"github.com/pblumer/moolah/internal/money"
	"github.com/pblumer/moolah/internal/space"
)

// A movement between spaces has one entry in each of them (ADR-0009). Nobody
// may learn more about the other side than that it exists and whether it was
// reversed, unless they have access to it. So everything about the other side
// is read with a Scope of that space.

const maxCandidates = 20

// LinkState says what a person with access to one side may know.
type LinkState string

const (
	LinkOpen     LinkState = "open" // no other side is known
	Linked       LinkState = "linked"
	LinkReversed LinkState = "reversed" // only the other side was reversed
)

// Pair names the entries on both sides.
type Pair struct{ Own, Other string }

// Change is what happens in one space.
type Change struct {
	Scope   space.Scope
	Entries []Entry
}

// Link leads to the other side. It is internal to this package and the store.
type Link struct {
	SpaceID, EntryID string
	Active           bool
}

// OtherSide is only given to people who may view it.
type OtherSide struct {
	SpaceID, TransactionID string
	CanChange              bool
}

// Candidate is a transaction that could be the other side.
type Candidate struct {
	Transaction
	SpaceID, AccountName string
}

// Spaces decides about access to the other space.
type Spaces interface {
	AuthorizeOther(ctx context.Context, from space.Scope, spaceID string, c space.Capability) (space.Scope, error)
	List(ctx context.Context, personID string) ([]space.Space, error)
	Get(ctx context.Context, scope space.Scope) (space.Space, error)
}

func (k EntryKind) movement() bool { return k == Sent || k == Received }

func (k EntryKind) opposite() EntryKind {
	if k == Sent {
		return Received
	}
	return Sent
}

// optional turns a refusal into nil.
func (s *Service) optional(ctx context.Context, scope space.Scope, spaceID string, c space.Capability) (*space.Scope, error) {
	other, err := s.spaces.AuthorizeOther(ctx, scope, spaceID, c)
	if errors.Is(err, space.ErrNotFound) || errors.Is(err, space.ErrForbidden) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &other, nil
}

// counterpart returns the linked entry if the person may change it, too.
func (s *Service) counterpart(ctx context.Context, scope space.Scope, e Entry) (*space.Scope, Entry, error) {
	if !e.Kind.movement() {
		return nil, Entry{}, nil
	}
	link, err := s.store.Link(ctx, scope, e.ID)
	if err != nil || link == nil || !link.Active {
		return nil, Entry{}, err
	}
	other, err := s.optional(ctx, scope, link.SpaceID, space.Post)
	if err != nil || other == nil {
		return nil, Entry{}, err
	}
	entry, err := s.store.Entry(ctx, *other, link.EntryID)
	return other, entry, err
}

// otherSide describes the linked side to people who may view it.
func (s *Service) otherSide(ctx context.Context, scope space.Scope, entryID string) (*OtherSide, error) {
	link, err := s.store.Link(ctx, scope, entryID)
	if err != nil || link == nil {
		return nil, err
	}
	other, err := s.optional(ctx, scope, link.SpaceID, space.View)
	if err != nil || other == nil {
		return nil, err
	}
	e, err := s.store.Entry(ctx, *other, link.EntryID)
	if err != nil {
		return nil, err
	}
	return &OtherSide{link.SpaceID, e.TransactionID, scope.Can(space.Post) && other.Can(space.Post)}, nil
}

// recordBoth records both sides of a movement at once.
func (s *Service) recordBoth(ctx context.Context, scope space.Scope, op Operation, e Entry, in Input) (string, error) {
	other, err := s.spaces.AuthorizeOther(ctx, scope, in.OtherSpaceID, space.Post)
	if err != nil {
		return "", err
	}
	if other.SpaceID() == scope.SpaceID() {
		return "", ErrTransaction
	}
	mirrored, err := s.entry(ctx, other, Input{Kind: in.Kind.opposite(), Date: in.Date, AccountID: in.OtherAccountID, Amount: in.Amount})
	if err != nil {
		return "", err
	}
	if mirrored.Postings[0].Amount != e.Postings[0].Amount.Neg() {
		return "", ErrTransaction // another currency
	}
	e, mirrored = s.stamp(scope, e), s.stamp(other, mirrored)
	return s.store.PostPair(ctx, op, "entry.posted", Change{scope, []Entry{e}}, Change{other, []Entry{mirrored}}, nil, &Pair{e.ID, mirrored.ID})
}

// correctBoth replaces own by e and brings the other side along: what was
// equal on both sides stays equal.
func (s *Service) correctBoth(ctx context.Context, scope, other space.Scope, op Operation, own, e, old Entry) error {
	mirrored := old
	mirrored.Postings = slices.Clone(old.Postings)
	if e.Date != own.Date && old.Date == own.Date {
		mirrored.Date = e.Date
	}
	if before, after := own.Postings[0].Amount, e.Postings[0].Amount; before != after && old.Postings[0].Amount == before.Neg() {
		if after.Currency() != before.Currency() {
			return ErrTransaction
		}
		mirrored.Postings[0].Amount, mirrored.Postings[1].Amount = after.Neg(), after
	}
	e = s.stamp(scope, e)
	theirs, last := []Entry(nil), old.ID
	if mirrored.Date != old.Date || !slices.Equal(mirrored.Postings, old.Postings) {
		mirrored = s.stamp(other, Entry{Kind: old.Kind, TransactionID: old.TransactionID, Draft: mirrored.Draft})
		theirs, last = []Entry{s.stamp(other, old.opposite()), mirrored}, mirrored.ID
	}
	_, err := s.store.PostPair(ctx, op, "entry.corrected", Change{scope, []Entry{s.stamp(scope, own.opposite()), e}},
		Change{other, theirs}, &Pair{own.ID, old.ID}, &Pair{e.ID, last})
	return err
}

// Candidates lists movements in other spaces that could be the other side, the
// most similar ones first. The person must be allowed to change them.
func (s *Service) Candidates(ctx context.Context, scope space.Scope, id string) ([]Candidate, error) {
	h, err := s.Transaction(ctx, scope, id)
	if err != nil {
		return nil, err
	}
	if !h.Kind.movement() || h.Deleted {
		return nil, ErrTransaction
	}
	spaces, err := s.spaces.List(ctx, scope.PersonID())
	if err != nil {
		return nil, err
	}
	out := []Candidate{}
	for _, one := range spaces {
		other, err := s.optional(ctx, scope, one.ID, space.Post)
		if err != nil {
			return nil, err
		}
		if other == nil || one.ID == scope.SpaceID() {
			continue
		}
		entries, err := s.store.OpenMovements(ctx, *other, h.Kind.opposite(), h.Date, h.Amount, maxCandidates)
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			a, err := s.store.Account(ctx, *other, e.Postings[0].AccountID)
			if err != nil {
				return nil, err
			}
			out = append(out, Candidate{e.view(), one.ID, a.Name})
		}
	}
	slices.SortStableFunc(out, func(a, b Candidate) int {
		return rank(a, h.Amount) - rank(b, h.Amount)
	})
	return out[:min(len(out), maxCandidates)], nil
}

func rank(c Candidate, amount money.Amount) int {
	if c.Amount == amount {
		return 0
	}
	return 1
}

// Connect links two movements that were recorded separately. Different amounts
// or dates need a confirmation.
func (s *Service) Connect(ctx context.Context, scope space.Scope, operation, id, version, otherSpaceID, otherID, otherVersion string, confirmed bool) (History, error) {
	if !scope.CanAsPerson(space.Post) {
		return History{}, space.ErrForbidden
	}
	op, err := NewOperation(scope, operation, "movement.link", []any{id, version, otherSpaceID, otherID, otherVersion, confirmed})
	if err != nil {
		return History{}, err
	}
	own, err := s.version(ctx, scope, id, version)
	if err != nil {
		return History{}, err
	}
	other, err := s.spaces.AuthorizeOther(ctx, scope, otherSpaceID, space.Post)
	if err != nil {
		return History{}, err
	}
	theirs, err := s.version(ctx, other, otherID, otherVersion)
	if err != nil {
		return History{}, err
	}
	if !own.Kind.movement() || theirs.Kind != own.Kind.opposite() || other.SpaceID() == scope.SpaceID() {
		return History{}, ErrTransaction
	}
	if !confirmed && (own.Date != theirs.Date || own.Postings[0].Amount != theirs.Postings[0].Amount.Neg()) {
		return History{}, ErrDiffers
	}
	if _, err := s.store.PostPair(ctx, op, "movement.linked", Change{Scope: scope}, Change{Scope: other}, nil, &Pair{own.ID, theirs.ID}); err != nil {
		return History{}, err
	}
	return s.Transaction(ctx, scope, id)
}

// Disconnect ends a wrong link. Both movements stay.
func (s *Service) Disconnect(ctx context.Context, scope space.Scope, operation, id, version string) (History, error) {
	if !scope.CanAsPerson(space.Post) {
		return History{}, space.ErrForbidden
	}
	op, err := NewOperation(scope, operation, "movement.unlink", []string{id, version})
	if err != nil {
		return History{}, err
	}
	own, err := s.version(ctx, scope, id, version)
	if err != nil {
		return History{}, err
	}
	link, err := s.store.Link(ctx, scope, own.ID)
	if err != nil {
		return History{}, err
	}
	if link == nil || !link.Active {
		// Either a repeated command or nothing to do.
		return s.Transaction(ctx, scope, id)
	}
	other, err := s.spaces.AuthorizeOther(ctx, scope, link.SpaceID, space.Post)
	if errors.Is(err, space.ErrNotFound) {
		err = space.ErrForbidden // do not speak about the other space
	}
	if err != nil {
		return History{}, err
	}
	if _, err := s.store.PostPair(ctx, op, "movement.unlinked", Change{Scope: scope}, Change{Scope: other}, &Pair{own.ID, link.EntryID}, nil); err != nil {
		return History{}, err
	}
	return s.Transaction(ctx, scope, id)
}
