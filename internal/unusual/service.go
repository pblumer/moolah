package unusual

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/recurring"
	"github.com/pblumer/moolah/internal/space"
)

// ErrNotFound is a finding that does not exist, or no longer.
var ErrNotFound = errors.New("nothing unusual of this kind")

// Store reads the ledger and keeps what people found fine.
type Store interface {
	Movements(ctx context.Context, scope space.Scope, from, to ledger.Date) ([]Movement, error)
	LastDays(ctx context.Context, scope space.Scope, until ledger.Date) (map[string]ledger.Date, error)
	Fine(ctx context.Context, scope space.Scope) (map[Kind]map[string]bool, error)
	SetFine(ctx context.Context, scope space.Scope, kind Kind, subject string, fine bool) error
}

// Recurring knows the confirmed recurring payments.
type Recurring interface {
	Overview(ctx context.Context, scope space.Scope, today ledger.Date) (recurring.Overview, error)
}

// Service implements the use cases.
type Service struct {
	store    Store
	payments Recurring
	now      func() time.Time
}

// NewService returns a service on a store.
func NewService(store Store, payments Recurring) *Service { return &Service{store, payments, time.Now} }

// List has what to look at, and apart from it what was found fine.
type List struct {
	Today    ledger.Date
	Findings []Finding
	Fine     []Finding
}

// List looks at the last Window days until today. Everybody with access to
// the space may see it.
func (s *Service) List(ctx context.Context, scope space.Scope, today ledger.Date) (List, error) {
	if today == "" {
		today = ledger.Date(s.now().Format(time.DateOnly))
	}
	if _, err := ledger.ParseDate(string(today)); err != nil {
		return List{}, err
	}
	day, _ := time.Parse(time.DateOnly, string(today))
	overview, err := s.payments.Overview(ctx, scope, today)
	if err != nil {
		return List{}, err
	}
	f := Facts{Today: today, Known: overview.Confirmed}
	from := ledger.Date(day.AddDate(0, 0, -Window-history).Format(time.DateOnly))
	if f.Movements, err = s.store.Movements(ctx, scope, from, today); err != nil {
		return List{}, err
	}
	if f.LastDays, err = s.store.LastDays(ctx, scope, today); err != nil {
		return List{}, err
	}
	fine, err := s.store.Fine(ctx, scope)
	if err != nil {
		return List{}, err
	}
	out := List{Today: today}
	for _, one := range Find(f) {
		if fine[one.Kind][one.Subject] {
			out.Fine = append(out.Fine, one)
		} else {
			out.Findings = append(out.Findings, one)
		}
	}
	return out, nil
}

// SetFine marks a finding of today as fine, or takes that back. Owners and
// editors decide.
func (s *Service) SetFine(ctx context.Context, scope space.Scope, today ledger.Date, kind Kind, subject string, fine bool) error {
	if !scope.CanAsPerson(space.Post) {
		return space.ErrForbidden
	}
	list, err := s.List(ctx, scope, today)
	if err != nil {
		return err
	}
	same := func(f Finding) bool { return f.Kind == kind && f.Subject == subject }
	if !slices.ContainsFunc(list.Findings, same) && !slices.ContainsFunc(list.Fine, same) {
		return ErrNotFound
	}
	return s.store.SetFine(ctx, scope, kind, subject, fine)
}
