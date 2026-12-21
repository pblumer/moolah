package ledger

import (
	"context"
	"errors"

	"github.com/pblumer/moolah/internal/space"
)

// ErrNoOriginal means that the file of an import is not kept.
var ErrNoOriginal = errors.New("the file of this import is not kept")

// Original returns the file of an import and its format. It can contain more
// than the rows, such as whole account numbers and addresses, so it needs more
// than the right to look at the import.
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
