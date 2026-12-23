package sqlite

import (
	"context"
	"database/sql"
	"errors"

	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/money"
	"github.com/pblumer/moolah/internal/space"
)

const selectRate = "SELECT id, date, base, quote, units, scale, source FROM rate WHERE space_id = ?"

func scanRate(scan func(...any) error) (r ledger.Rate, err error) {
	var base, quote string
	var units int64
	var scale int
	if err := scan(&r.ID, &r.Date, &base, &quote, &units, &scale, &r.Source); err != nil {
		return ledger.Rate{}, err
	}
	r.Value, err = money.RestoreRate(units, scale, base, quote)
	return r, err
}

func (s *Store) Rates(ctx context.Context, scope space.Scope, until ledger.Date) ([]ledger.Rate, error) {
	rows, err := s.db.QueryContext(ctx, selectRate+" AND ended_at IS NULL AND date <= ? ORDER BY date, base, quote", scope.SpaceID(), until)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []ledger.Rate{}
	for rows.Next() {
		r, err := scanRate(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) Rate(ctx context.Context, scope space.Scope, id string) (ledger.Rate, error) {
	r, err := scanRate(s.db.QueryRowContext(ctx, selectRate+" AND id = ?", scope.SpaceID(), id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		err = ledger.ErrNoRate
	}
	return r, err
}

func (s *Store) SaveRate(ctx context.Context, scope space.Scope, op ledger.Operation, oldID string, r *ledger.Rate) (string, error) {
	action, id := "rate.recorded", oldID
	switch {
	case r == nil:
		action = "rate.deleted"
	case oldID != "":
		action = "rate.corrected"
	}
	if r != nil {
		id = r.ID
	}
	return s.once(ctx, scope, op, action, id, func(tx *sql.Tx) error {
		if oldID != "" {
			res, err := tx.ExecContext(ctx, "UPDATE rate SET ended_by = ?, ended_at = ? WHERE space_id = ? AND id = ? AND ended_at IS NULL",
				scope.PersonID(), now(), scope.SpaceID(), oldID)
			if err := expectOne(res, err, ledger.ErrConflict); err != nil {
				return err
			}
		}
		if r == nil {
			return nil
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO rate (id, space_id, date, base, quote, units, scale, source, created_by, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT DO NOTHING`, r.ID, scope.SpaceID(), r.Date, r.Value.Base(), r.Value.Quote(),
			r.Value.Units(), r.Value.Scale(), r.Source, scope.PersonID(), now())
		return expectOne(res, err, ledger.ErrRateExists)
	})
}

func (s *Store) ForeignPostings(ctx context.Context, scope space.Scope, home string, from, to ledger.Date) ([]ledger.DatedPosting, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT p.account_id, p.minor, p.currency, p.scale, e.kind, e.date
		FROM entry e CROSS JOIN posting p ON p.entry_id = e.id JOIN account a ON a.id = p.account_id
		WHERE e.space_id = ? AND e.date BETWEEN ? AND ? AND p.currency <> ? AND a.kind IN ('category', 'opening', 'clearing')
		AND `+currentEntry+" ORDER BY e.date, e.id, p.position", scope.SpaceID(), from, to, home)
	return datedPostings(rows, err)
}

// datedPostings reads rows with the columns account, minor, currency, scale,
// kind and date.
func datedPostings(rows *sql.Rows, err error) ([]ledger.DatedPosting, error) {
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []ledger.DatedPosting
	for rows.Next() {
		var p ledger.DatedPosting
		var minor int64
		var currency string
		var scale int
		if err := rows.Scan(&p.AccountID, &minor, &currency, &scale, &p.Kind, &p.Date); err != nil {
			return nil, err
		}
		if p.Amount, err = money.Restore(minor, currency, scale); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
