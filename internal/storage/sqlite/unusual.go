package sqlite

import (
	"context"
	"database/sql"

	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/money"
	"github.com/pblumer/moolah/internal/space"
	"github.com/pblumer/moolah/internal/unusual"
)

// Movements uses the current versions. The first posting is the account; the
// category is that of the largest other part.
func (s *Store) Movements(ctx context.Context, scope space.Scope, from, to ledger.Date) ([]unusual.Movement, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT e.transaction_id, e.date, e.kind = 'income', m.account_id,
			coalesce((SELECT n.name FROM label l JOIN label_name n ON n.id = l.counterparty_id WHERE l.transaction_id = e.transaction_id
				ORDER BY l.revision DESC LIMIT 1), ''),
			(SELECT p.account_id FROM posting p WHERE p.entry_id = e.id AND p.position > 0 ORDER BY abs(p.minor) DESC, p.position LIMIT 1),
			abs(m.minor), m.currency, m.scale
		FROM entry e CROSS JOIN posting m ON m.entry_id = e.id AND m.position = 0
		WHERE e.space_id = ? AND e.date BETWEEN ? AND ? AND e.kind IN ('expense', 'income') AND `+currentEntry+" ORDER BY e.date, e.transaction_id",
		scope.SpaceID(), from, to)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []unusual.Movement
	for rows.Next() {
		var m unusual.Movement
		var minor int64
		var currency string
		var scale int
		if err := rows.Scan(&m.TransactionID, &m.Date, &m.Income, &m.AccountID, &m.Counterparty, &m.CategoryID, &minor, &currency, &scale); err != nil {
			return nil, err
		}
		if m.Amount, err = money.Restore(minor, currency, scale); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// Fine returns what was marked as fine, by kind and subject.
func (s *Store) Fine(ctx context.Context, scope space.Scope) (map[unusual.Kind]map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT kind, subject FROM unusual_fine WHERE space_id = ?", scope.SpaceID())
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[unusual.Kind]map[string]bool{}
	for rows.Next() {
		var kind unusual.Kind
		var subject string
		if err := rows.Scan(&kind, &subject); err != nil {
			return nil, err
		}
		if out[kind] == nil {
			out[kind] = map[string]bool{}
		}
		out[kind][subject] = true
	}
	return out, rows.Err()
}

// SetFine is idempotent.
func (s *Store) SetFine(ctx context.Context, scope space.Scope, kind unusual.Kind, subject string, fine bool) error {
	action := "unusual.fine"
	if !fine {
		action = "unusual.unfine"
	}
	return s.record(ctx, event{person: scope.PersonID(), agent: scope.AgentID(), action: action, space: scope.SpaceID(), subject: string(kind) + ":" + subject}, func(tx *sql.Tx) error {
		if fine {
			_, err := tx.ExecContext(ctx, `INSERT INTO unusual_fine (space_id, kind, subject, changed_by, changed_at) VALUES (?, ?, ?, ?, ?)
				ON CONFLICT DO NOTHING`, scope.SpaceID(), kind, subject, scope.PersonID(), now())
			return err
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM unusual_fine WHERE space_id = ? AND kind = ? AND subject = ?", scope.SpaceID(), kind, subject)
		return err
	})
}
