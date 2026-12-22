package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/money"
	"github.com/pblumer/moolah/internal/recurring"
	"github.com/pblumer/moolah/internal/space"
)

func (s *Store) Recurring(ctx context.Context, scope space.Scope) ([]recurring.Recurring, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT r.id, r.state, r.counterparty, r.category_id, r.months, r.due, r.minor, r.currency, r.scale,
		r.version, p.login_name, r.changed_at,
		(SELECT json_group_array(transaction_id) FROM recurring_payment WHERE space_id = r.space_id AND recurring_id = r.id)
		FROM recurring r JOIN person p ON p.id = r.changed_by WHERE r.space_id = ? ORDER BY lower(r.counterparty), r.id`, scope.SpaceID())
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []recurring.Recurring
	for rows.Next() {
		var r recurring.Recurring
		var minor int64
		var currency, changed, payments string
		var scale int
		if err := rows.Scan(&r.ID, &r.State, &r.Counterparty, &r.CategoryID, &r.Interval, &r.Due, &minor, &currency, &scale,
			&r.Version, &r.ChangedBy, &changed, &payments); err != nil {
			return nil, err
		}
		if r.Amount, err = money.Restore(minor, currency, scale); err != nil {
			return nil, err
		}
		if r.ChangedAt, err = time.Parse(timeFormat, changed); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(payments), &r.Payments); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) AddRecurring(ctx context.Context, scope space.Scope, op ledger.Operation, r recurring.Recurring) (string, error) {
	return s.once(ctx, scope, op, "recurring.added", r.ID, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO recurring (id, space_id, state, counterparty, category_id, months, due, minor, currency, scale,
			changed_by, changed_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, r.ID, scope.SpaceID(), r.State, r.Counterparty, r.CategoryID,
			r.Interval, r.Due, r.Amount.Minor(), r.Amount.Currency(), r.Amount.Scale(), scope.PersonID(), now()); err != nil {
			return err
		}
		for _, id := range r.Payments {
			var exists, decided bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM entry WHERE space_id = ?1 AND id = ?2 AND transaction_id = id AND kind IN ('expense', 'income')),
				EXISTS (SELECT 1 FROM recurring_payment WHERE space_id = ?1 AND transaction_id = ?2 AND category_id = ?3)`,
				scope.SpaceID(), id, r.CategoryID).Scan(&exists, &decided); err != nil {
				return err
			}
			if !exists {
				return ledger.ErrNotFound
			}
			if decided {
				return ledger.ErrConflict
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO recurring_payment (space_id, transaction_id, category_id, recurring_id) VALUES (?, ?, ?, ?)",
				scope.SpaceID(), id, r.CategoryID, r.ID); err != nil {
				return err
			}
		}
		return nil
	})
}

// takeRecurring changes the version first, which takes the write lock.
func takeRecurring(ctx context.Context, tx *sql.Tx, scope space.Scope, id string, version int64) error {
	res, err := tx.ExecContext(ctx, "UPDATE recurring SET version = version + 1 WHERE space_id = ? AND id = ? AND version = ?", scope.SpaceID(), id, version)
	if err := expectOne(res, err, ledger.ErrConflict); !errors.Is(err, ledger.ErrConflict) {
		return err
	}
	var exists bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM recurring WHERE space_id = ? AND id = ?)", scope.SpaceID(), id).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return recurring.ErrNotFound
	}
	return ledger.ErrConflict
}

func (s *Store) ChangeRecurring(ctx context.Context, scope space.Scope, r recurring.Recurring) error {
	return s.record(ctx, event{person: scope.PersonID(), agent: scope.AgentID(), action: "recurring.changed", space: scope.SpaceID(), subject: r.ID}, func(tx *sql.Tx) error {
		if err := takeRecurring(ctx, tx, scope, r.ID, r.Version); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE recurring SET state = ?, counterparty = ?, category_id = ?, months = ?, due = ?, minor = ?, currency = ?, scale = ?,
			changed_by = ?, changed_at = ? WHERE id = ?`, r.State, r.Counterparty, r.CategoryID, r.Interval, r.Due, r.Amount.Minor(), r.Amount.Currency(),
			r.Amount.Scale(), scope.PersonID(), now(), r.ID)
		return err
	})
}

func (s *Store) DeleteRecurring(ctx context.Context, scope space.Scope, id string, version int64) error {
	return s.record(ctx, event{person: scope.PersonID(), agent: scope.AgentID(), action: "recurring.deleted", space: scope.SpaceID(), subject: id}, func(tx *sql.Tx) error {
		if err := takeRecurring(ctx, tx, scope, id, version); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM recurring_payment WHERE space_id = ? AND recurring_id = ?", scope.SpaceID(), id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM recurring WHERE id = ?", id)
		return err
	})
}

// PaymentParts uses the current versions and the last labels. The first posting
// is that of the account.
func (s *Store) PaymentParts(ctx context.Context, scope space.Scope, from, to ledger.Date) ([]recurring.Payment, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT e.transaction_id, e.date, m.account_id, n.name, p.account_id, abs(p.minor), p.currency, p.scale
		FROM entry e CROSS JOIN label l ON l.transaction_id = e.transaction_id CROSS JOIN label_name n ON n.id = l.counterparty_id
		CROSS JOIN posting p ON p.entry_id = e.id CROSS JOIN account a ON a.id = p.account_id
		CROSS JOIN posting m ON m.entry_id = e.id AND m.position = 0
		WHERE e.space_id = ? AND e.date BETWEEN ? AND ? AND e.kind IN ('expense', 'income')
			AND l.revision = (SELECT max(revision) FROM label WHERE transaction_id = e.transaction_id)
			AND a.kind = 'category' AND a.uncategorized = 0 AND `+currentEntry+" ORDER BY e.date, e.transaction_id", scope.SpaceID(), from, to)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []recurring.Payment
	for rows.Next() {
		var p recurring.Payment
		var minor int64
		var currency string
		var scale int
		if err := rows.Scan(&p.TransactionID, &p.Date, &p.AccountID, &p.Counterparty, &p.CategoryID, &minor, &currency, &scale); err != nil {
			return nil, err
		}
		if p.Amount, err = money.Restore(minor, currency, scale); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// LastDays names the scale, of which an account has only one, so that the index
// leads straight to the day.
func (s *Store) LastDays(ctx context.Context, scope space.Scope, until ledger.Date) (map[string]ledger.Date, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT a.id, coalesce((SELECT max(date) FROM posting WHERE space_id = a.space_id AND account_id = a.id
		AND currency = a.currency AND scale = (SELECT scale FROM posting WHERE space_id = a.space_id AND account_id = a.id LIMIT 1) AND date <= ?), '') FROM account a WHERE a.space_id = ? AND a.kind IN ('bank', 'cash', 'card')`, until, scope.SpaceID())
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]ledger.Date{}
	for rows.Next() {
		var id string
		var day ledger.Date
		if err := rows.Scan(&id, &day); err != nil {
			return nil, err
		}
		out[id] = day
	}
	return out, rows.Err()
}
