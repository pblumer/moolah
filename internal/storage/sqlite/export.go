package sqlite

import (
	"context"
	"database/sql"

	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/space"
)

func (s *Store) EntryIDs(ctx context.Context, scope space.Scope, from, to ledger.Date) ([]string, error) {
	return collectIDs(s.db.QueryContext(ctx, "SELECT id FROM entry e WHERE space_id = ? AND date BETWEEN ? AND ? AND "+currentEntry+
		" ORDER BY date, transaction_id", scope.SpaceID(), from, to))
}

func (s *Store) Entries(ctx context.Context, scope space.Scope, ids []string) ([]ledger.Entry, error) {
	return s.entries(ctx, scope, ids)
}

func (s *Store) Exported(ctx context.Context, scope space.Scope, action, subject string) error {
	return s.record(ctx, event{person: scope.PersonID(), agent: scope.AgentID(), action: action, space: scope.SpaceID(), subject: subject},
		func(*sql.Tx) error { return nil })
}
