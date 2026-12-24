// Package activity tells the owner of a space who did what in it, and every
// person what happened with their own account. It only reads the audit trail,
// which each change writes itself.
package activity

import (
	"context"
	"errors"
	"time"

	"github.com/pblumer/moolah/internal/space"
)

// pageSize is how many events a page has at most.
const pageSize = 50

// ErrCursor means that a page does not continue after an event of this list.
var ErrCursor = errors.New("no such place in the list")

// Event is something that somebody did. It names what it was about as it is
// called now, and nothing that is gone.
type Event struct {
	ID      string
	At      time.Time
	Action  string
	Outcome string
	// Person is a login name, also of the person of an agent. It is empty if
	// the program did it itself, or if nobody signed in.
	Person string
	Agent  string // its name
	// Name is that of the account, goal, person or whatever changed.
	Name string
	// Month is the first of a budget, such as "2026-01".
	Month string
	// TransactionID and Date say which transaction it was about.
	TransactionID string
	Date          string
	ImportID      string // of an import that still exists
}

// Store reads the audit trail, newest first. Both functions continue after an
// event of the same list, or start at the newest if it is empty, and return
// ErrCursor for an event that is not in the list.
type Store interface {
	// SpaceActivity leaves out what another event of the space says already.
	SpaceActivity(ctx context.Context, scope space.Scope, after string, limit int) ([]Event, error)
	// PersonActivity has what the person and their agents did outside of
	// spaces, and what was done to the person.
	PersonActivity(ctx context.Context, personID, after string, limit int) ([]Event, error)
}

// Service implements the use cases.
type Service struct{ store Store }

// NewService returns a service on a store.
func NewService(store Store) *Service { return &Service{store} }

// Space returns a page of what happened in a space, for its owners only, and
// where the next page starts.
func (s *Service) Space(ctx context.Context, scope space.Scope, after string) ([]Event, string, error) {
	if !scope.CanAsPerson(space.Manage) {
		return nil, "", space.ErrForbidden
	}
	return page(s.store.SpaceActivity(ctx, scope, after, pageSize+1))
}

// Own returns a page of what happened with the account of a person.
func (s *Service) Own(ctx context.Context, personID, after string) ([]Event, string, error) {
	return page(s.store.PersonActivity(ctx, personID, after, pageSize+1))
}

func page(events []Event, err error) ([]Event, string, error) {
	if err != nil || len(events) <= pageSize {
		return events, "", err
	}
	return events[:pageSize], events[pageSize-1].ID, nil
}
