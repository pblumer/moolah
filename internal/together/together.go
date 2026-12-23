// Package together adds up several spaces of one person, for this person
// alone: the value of all accounts and a month, in one currency. It only
// reads. Agents and exports do not get it, and nothing in a space tells that
// somebody adds it up with others. See the M6 plan.
package together

import (
	"context"
	"errors"
	"slices"

	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/money"
	"github.com/pblumer/moolah/internal/space"
)

// ErrInvalid means that the choice names no space or no known currency.
var ErrInvalid = errors.New("choose a currency and at least one space")

// Choice is all that is stored.
type Choice struct {
	Currency string
	Spaces   []string // IDs
}

// Store persists the choice.
type Store interface {
	// Together returns nil if the person never chose.
	Together(ctx context.Context, personID string) (*Choice, error)
	// SaveTogether returns space.ErrNotFound if the person is no member of one
	// of the spaces.
	SaveTogether(ctx context.Context, personID string, c Choice) error
}

// Ledger reports about one space.
type Ledger interface {
	WorthIn(ctx context.Context, scope space.Scope, date ledger.Date, currency string) (ledger.Worth, error)
	MonthAmong(ctx context.Context, scope space.Scope, among []space.Scope, month, currency string) (ledger.Month, error)
}

// Spaces decides about access.
type Spaces interface {
	List(ctx context.Context, personID string) ([]space.Space, error)
	Authorize(ctx context.Context, personID, spaceID string, c space.Capability) (space.Scope, error)
}

// Service implements the use cases.
type Service struct {
	store  Store
	spaces Spaces
	ledger Ledger
}

// NewService returns a service on a store.
func NewService(store Store, spaces Spaces, reports Ledger) *Service {
	return &Service{store, spaces, reports}
}

// Part is one included space.
type Part struct {
	Space space.Space
	Worth ledger.Worth
	Month ledger.Month
}

// Report has no value for a space without access or outside of the choice.
type Report struct {
	Date     ledger.Date // of the worth
	Currency string
	Parts    []Part
	Excluded []space.Space // of the person, but not in the sums
	Worth    money.Amount
	Month    ledger.Totals // without categories
	// Complete says that no rate is missing; what is missing is in the parts.
	Complete bool
}

// Save replaces the choice.
func (s *Service) Save(ctx context.Context, personID string, c Choice) error {
	if !money.Supported(c.Currency) || len(c.Spaces) == 0 {
		return ErrInvalid
	}
	slices.Sort(c.Spaces)
	c.Spaces = slices.Compact(c.Spaces)
	return s.store.SaveTogether(ctx, personID, c)
}

// Report adds up the chosen spaces, or all as long as the person did not
// choose. Access is asked for each space and each report again, so nothing is
// left of a space the person lost.
func (s *Service) Report(ctx context.Context, personID, month string, today ledger.Date) (Report, error) {
	if _, err := ledger.ParseDate(month + "-01"); err != nil {
		return Report{}, err
	}
	choice, err := s.store.Together(ctx, personID)
	if err != nil {
		return Report{}, err
	}
	all, err := s.spaces.List(ctx, personID)
	if err != nil {
		return Report{}, err
	}
	out := Report{Date: today, Complete: true}
	var scopes []space.Scope
	for _, one := range all {
		if choice != nil && !slices.Contains(choice.Spaces, one.ID) {
			out.Excluded = append(out.Excluded, one)
			continue
		}
		scope, err := s.spaces.Authorize(ctx, personID, one.ID, space.View)
		if errors.Is(err, space.ErrNotFound) {
			continue // left since the list was made
		}
		if err != nil {
			return Report{}, err
		}
		out.Parts, scopes = append(out.Parts, Part{Space: one}), append(scopes, scope)
	}
	switch {
	case choice != nil:
		out.Currency = choice.Currency
	case len(all) > 0:
		out.Currency = all[0].Currency
	default:
		return Report{}, space.ErrNotFound
	}
	if out.Worth, err = money.New(0, out.Currency); err != nil {
		return Report{}, err
	}
	months := make([]ledger.Totals, len(out.Parts))
	for i := range out.Parts {
		p := &out.Parts[i]
		if p.Worth, err = s.ledger.WorthIn(ctx, scopes[i], today, out.Currency); err != nil {
			return Report{}, err
		}
		if out.Worth, err = out.Worth.Add(p.Worth.Total); err != nil {
			return Report{}, err
		}
		if p.Month, err = s.ledger.MonthAmong(ctx, scopes[i], scopes, month, out.Currency); err != nil {
			return Report{}, err
		}
		months[i] = p.Month.Totals
		if len(p.Worth.Unconverted) > 0 || len(p.Month.Unconverted) > 0 {
			out.Complete = false
		}
	}
	out.Month, err = ledger.Sum(out.Currency, months)
	return out, err
}
