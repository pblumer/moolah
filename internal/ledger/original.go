package ledger

import (
	"context"
	"errors"
	"time"

	"github.com/pblumer/moolah/internal/space"
)

// ErrNoOriginal means that the file of an import is not kept.
var ErrNoOriginal = errors.New("the file of this import is not kept")

// Original returns the file of an import and its format. It can contain more
// than the rows, such as whole account numbers and addresses, so it needs more
// than the right to look at the import. Every download is recorded.
func (s *Service) Original(ctx context.Context, scope space.Scope, importID string) (content []byte, format string, err error) {
	if !scope.CanAsPerson(space.Post) {
		return nil, "", space.ErrForbidden
	}
	return s.store.Original(ctx, scope, importID)
}

// DeleteOriginal removes the file of an import. Imports, rows and transactions
// stay.
func (s *Service) DeleteOriginal(ctx context.Context, scope space.Scope, importID string) error {
	if !scope.CanAsPerson(space.Post) {
		return space.ErrForbidden
	}
	return s.store.DeleteOriginal(ctx, scope, importID)
}

// DeleteOriginals removes all kept files of the space.
func (s *Service) DeleteOriginals(ctx context.Context, scope space.Scope) error {
	if !scope.Can(space.Manage) {
		return space.ErrForbidden
	}
	return s.store.DeleteOriginals(ctx, scope)
}

// KeptUntil returns the day on which a kept file is deleted: so many months
// after the day of booking, as it was where the person who booked it lives.
// The day is the last of the month if the month is too short.
func KeptUntil(booked time.Time, zone string, months int) Date {
	y, m, d := booked.In(location(zone)).Date()
	last := time.Date(y, m+time.Month(months)+1, 0, 0, 0, 0, 0, time.UTC)
	return Date(last.AddDate(0, 0, min(d, last.Day())-last.Day()).Format(time.DateOnly))
}

// KeptTooLong reports whether that day has begun there.
func KeptTooLong(until Date, zone string, now time.Time) bool {
	return until != "" && Date(now.In(location(zone)).Format(time.DateOnly)) >= until
}

// location is that of a person. Their settings only accept zones that exist.
func location(zone string) *time.Location {
	if l, err := time.LoadLocation(zone); err == nil {
		return l
	}
	return time.UTC
}

// DeleteExpired removes the kept files of all spaces whose time is over. The
// program itself does this, for no person.
func (s *Service) DeleteExpired(ctx context.Context) error {
	return s.store.DeleteExpired(ctx, s.now())
}
