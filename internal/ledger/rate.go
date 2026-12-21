package ledger

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"
	"uuid"

	"github.com/pblumer/moolah/internal/money"
	"github.com/pblumer/moolah/internal/space"
)

// maxRateAge is how many days a rate is used without a warning.
const maxRateAge = 31

// Rate is valid from its day until the next one.
type Rate struct {
	ID     string
	Date   Date
	Value  money.Rate
	Source string
}

// UsedRate is one that a report needed.
type UsedRate struct {
	Rate
	Outdated bool // more than 31 days older than something it converted
}

// Rates returns all current rates, oldest first.
func (s *Service) Rates(ctx context.Context, scope space.Scope) ([]Rate, error) {
	return s.store.Rates(ctx, scope, "9999-12-31")
}

func (r Rate) normalize() (Rate, error) {
	r.Source = strings.TrimSpace(r.Source)
	if _, err := ParseDate(string(r.Date)); err != nil {
		return Rate{}, err
	}
	if r.Source == "" || !printable(r.Source) {
		return Rate{}, ErrRate
	}
	r.ID = uuid.NewV7().String()
	return r, nil
}

func (s *Service) saveRate(ctx context.Context, scope space.Scope, op Operation, oldID string, r Rate) (Rate, error) {
	r, err := r.normalize()
	if err != nil {
		return Rate{}, err
	}
	id, err := s.store.SaveRate(ctx, scope, op, oldID, &r)
	if err != nil {
		return Rate{}, err
	}
	return s.store.Rate(ctx, scope, id)
}

// AddRate records the rate of a day: one unit of base is worth value of quote.
func (s *Service) AddRate(ctx context.Context, scope space.Scope, operation string, date Date, base, quote, value, source string) (Rate, error) {
	if !scope.CanAsPerson(space.Post) {
		return Rate{}, space.ErrForbidden
	}
	op, err := NewOperation(scope, operation, "rate.record", []any{date, base, quote, value, source})
	if err != nil {
		return Rate{}, err
	}
	parsed, err := money.ParseRate(value, base, quote)
	if err != nil {
		return Rate{}, err
	}
	return s.saveRate(ctx, scope, op, "", Rate{Date: date, Value: parsed, Source: source})
}

// CorrectRate replaces the number and source. Reports change accordingly.
func (s *Service) CorrectRate(ctx context.Context, scope space.Scope, operation, id, value, source string) (Rate, error) {
	if !scope.CanAsPerson(space.Post) {
		return Rate{}, space.ErrForbidden
	}
	op, err := NewOperation(scope, operation, "rate.correct", []string{id, value, source})
	if err != nil {
		return Rate{}, err
	}
	old, err := s.store.Rate(ctx, scope, id)
	if err != nil {
		return Rate{}, err
	}
	parsed, err := money.ParseRate(value, old.Value.Base(), old.Value.Quote())
	if err != nil {
		return Rate{}, err
	}
	return s.saveRate(ctx, scope, op, id, Rate{Date: old.Date, Value: parsed, Source: source})
}

// DeleteRate ends a rate, so that the one before applies again.
func (s *Service) DeleteRate(ctx context.Context, scope space.Scope, operation, id string) error {
	if !scope.CanAsPerson(space.Post) {
		return space.ErrForbidden
	}
	op, err := NewOperation(scope, operation, "rate.delete", id)
	if err != nil {
		return err
	}
	if _, err := s.store.Rate(ctx, scope, id); err != nil {
		return err
	}
	_, err = s.store.SaveRate(ctx, scope, op, id, nil)
	return err
}

// converter turns amounts into the currency of the space and remembers the
// rates it needed. It never goes over a third currency.
type converter struct {
	home  string
	rates map[string][]Rate // by the other currency, oldest first
	used  map[string]UsedRate
}

func (s *Service) converter(ctx context.Context, scope space.Scope, until Date) (*converter, error) {
	about, err := s.spaces.Get(ctx, scope)
	if err != nil {
		return nil, err
	}
	return s.converterTo(ctx, scope, until, about.Currency)
}

func (s *Service) converterTo(ctx context.Context, scope space.Scope, until Date, currency string) (*converter, error) {
	rates, err := s.store.Rates(ctx, scope, until)
	if err != nil {
		return nil, err
	}
	c := &converter{currency, map[string][]Rate{}, map[string]UsedRate{}}
	for _, r := range rates {
		switch c.home {
		case r.Value.Base():
			c.rates[r.Value.Quote()] = append(c.rates[r.Value.Quote()], r)
		case r.Value.Quote():
			c.rates[r.Value.Base()] = append(c.rates[r.Value.Base()], r)
		}
	}
	return c, nil
}

// convert uses the latest rate on or before the day. Without one, ok is false
// and the amount must be shown in its own currency.
func (c *converter) convert(a money.Amount, date Date) (out money.Amount, ok bool, err error) {
	if a.Currency() == c.home {
		return a, true, nil
	}
	rates := c.rates[a.Currency()]
	// The first rate after the day follows the one to use.
	i, _ := slices.BinarySearchFunc(rates, date, func(r Rate, d Date) int {
		if r.Date <= d {
			return -1
		}
		return 1
	})
	if i == 0 {
		return money.Amount{}, false, nil
	}
	r := rates[i-1]
	out, err = r.Value.Convert(a)
	if errors.Is(err, money.ErrOverflow) {
		err = ErrTooLarge
	}
	if err != nil {
		return money.Amount{}, false, err
	}
	used := c.used[r.ID]
	c.used[r.ID] = UsedRate{r, used.Outdated || daysBetween(r.Date, date) > maxRateAge}
	return out, true, nil
}

func (c *converter) usedRates() []UsedRate {
	out := []UsedRate{}
	for _, r := range c.used {
		out = append(out, r)
	}
	slices.SortFunc(out, func(a, b UsedRate) int {
		return cmp.Or(cmp.Compare(a.Date, b.Date), cmp.Compare(a.Value.Base(), b.Value.Base()), cmp.Compare(a.ID, b.ID))
	})
	return out
}

// daysBetween needs valid dates.
func daysBetween(from, to Date) int {
	a, _ := time.Parse(time.DateOnly, string(from))
	b, _ := time.Parse(time.DateOnly, string(to))
	return int(b.Sub(a) / (24 * time.Hour))
}
