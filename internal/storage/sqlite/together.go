package sqlite

import (
	"context"
	"database/sql"

	"github.com/pblumer/moolah/internal/space"
	"github.com/pblumer/moolah/internal/together"
)

var _ together.Store = (*Store)(nil)

func (s *Store) Together(ctx context.Context, personID string) (*together.Choice, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT t.currency, coalesce(s.space_id, '') FROM together t
		LEFT JOIN together_space s ON s.person_id = t.person_id WHERE t.person_id = ? ORDER BY s.space_id`, personID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out *together.Choice
	for rows.Next() {
		if out == nil {
			out = &together.Choice{}
		}
		var id string
		if err := rows.Scan(&out.Currency, &id); err != nil {
			return nil, err
		}
		if id != "" {
			out.Spaces = append(out.Spaces, id)
		}
	}
	return out, rows.Err()
}

// SaveTogether does not name a space in the audit log, because members of one
// space may read what belongs to it.
func (s *Store) SaveTogether(ctx context.Context, personID string, c together.Choice) error {
	return s.record(ctx, event{person: personID, action: "together.changed"}, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO together (person_id, currency) VALUES (?, ?)
			ON CONFLICT (person_id) DO UPDATE SET currency = excluded.currency`, personID, c.Currency); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM together_space WHERE person_id = ?", personID); err != nil {
			return err
		}
		for _, id := range c.Spaces {
			res, err := tx.ExecContext(ctx, `INSERT INTO together_space (person_id, space_id)
				SELECT person_id, space_id FROM membership WHERE person_id = ? AND space_id = ?`, personID, id)
			if err := expectOne(res, err, space.ErrNotFound); err != nil {
				return err
			}
		}
		return nil
	})
}
