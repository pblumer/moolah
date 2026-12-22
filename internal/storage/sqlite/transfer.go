package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/pblumer/moolah/internal/forecast"
	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/money"
	"github.com/pblumer/moolah/internal/recurring"
	"github.com/pblumer/moolah/internal/space"
)

func (s *Store) Transfers(ctx context.Context, scope space.Scope) ([]recurring.Transfer, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT t.id, t.state, t.from_id, t.to_id, t.months, t.due, coalesce(t.minor, 0), t.currency, t.scale,
		t.version, p.login_name, t.changed_at,
		(SELECT json_group_array(transaction_id) FROM regular_transfer_payment WHERE space_id = t.space_id AND transfer_id = t.id)
		FROM regular_transfer t JOIN person p ON p.id = t.changed_by WHERE t.space_id = ? ORDER BY t.due, t.id`, scope.SpaceID())
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []recurring.Transfer
	for rows.Next() {
		var t recurring.Transfer
		var minor int64
		var currency, changed, payments string
		var scale int
		if err := rows.Scan(&t.ID, &t.State, &t.FromID, &t.ToID, &t.Interval, &t.Due, &minor, &currency, &scale,
			&t.Version, &t.ChangedBy, &changed, &payments); err != nil {
			return nil, err
		}
		if t.Amount, err = money.Restore(minor, currency, scale); err != nil {
			return nil, err
		}
		if t.ChangedAt, err = time.Parse(timeFormat, changed); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(payments), &t.Payments); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// minor is NULL for a card bill.
func billMinor(t recurring.Transfer) any {
	if t.Bill() {
		return nil
	}
	return t.Amount.Minor()
}

func (s *Store) AddTransfer(ctx context.Context, scope space.Scope, op ledger.Operation, t recurring.Transfer) (string, error) {
	return s.once(ctx, scope, op, "transfer.added", t.ID, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO regular_transfer (id, space_id, state, from_id, to_id, months, due, minor, currency, scale,
			changed_by, changed_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, t.ID, scope.SpaceID(), t.State, t.FromID, t.ToID,
			t.Interval, t.Due, billMinor(t), t.Amount.Currency(), t.Amount.Scale(), scope.PersonID(), now()); err != nil {
			return err
		}
		for _, id := range t.Payments {
			var exists, decided bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM entry WHERE space_id = ?1 AND id = ?2 AND transaction_id = id AND kind = 'transfer'),
				EXISTS (SELECT 1 FROM regular_transfer_payment WHERE space_id = ?1 AND transaction_id = ?2)`,
				scope.SpaceID(), id).Scan(&exists, &decided); err != nil {
				return err
			}
			if !exists {
				return ledger.ErrNotFound
			}
			if decided {
				return ledger.ErrConflict
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO regular_transfer_payment (space_id, transaction_id, transfer_id) VALUES (?, ?, ?)",
				scope.SpaceID(), id, t.ID); err != nil {
				return err
			}
		}
		return nil
	})
}

// takeTransfer changes the version first, which takes the write lock.
func takeTransfer(ctx context.Context, tx *sql.Tx, scope space.Scope, id string, version int64) error {
	res, err := tx.ExecContext(ctx, "UPDATE regular_transfer SET version = version + 1 WHERE space_id = ? AND id = ? AND version = ?", scope.SpaceID(), id, version)
	if err := expectOne(res, err, ledger.ErrConflict); !errors.Is(err, ledger.ErrConflict) {
		return err
	}
	var exists bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM regular_transfer WHERE space_id = ? AND id = ?)", scope.SpaceID(), id).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return recurring.ErrTransferNotFound
	}
	return ledger.ErrConflict
}

func (s *Store) ChangeTransfer(ctx context.Context, scope space.Scope, t recurring.Transfer) error {
	return s.record(ctx, event{person: scope.PersonID(), agent: scope.AgentID(), action: "transfer.changed", space: scope.SpaceID(), subject: t.ID}, func(tx *sql.Tx) error {
		if err := takeTransfer(ctx, tx, scope, t.ID, t.Version); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE regular_transfer SET state = ?, from_id = ?, to_id = ?, months = ?, due = ?, minor = ?, currency = ?, scale = ?,
			changed_by = ?, changed_at = ? WHERE id = ?`, t.State, t.FromID, t.ToID, t.Interval, t.Due, billMinor(t), t.Amount.Currency(),
			t.Amount.Scale(), scope.PersonID(), now(), t.ID)
		return err
	})
}

func (s *Store) DeleteTransfer(ctx context.Context, scope space.Scope, id string, version int64) error {
	return s.record(ctx, event{person: scope.PersonID(), agent: scope.AgentID(), action: "transfer.deleted", space: scope.SpaceID(), subject: id}, func(tx *sql.Tx) error {
		if err := takeTransfer(ctx, tx, scope, id, version); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM regular_transfer_payment WHERE space_id = ? AND transfer_id = ?", scope.SpaceID(), id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM regular_transfer WHERE id = ?", id)
		return err
	})
}

// TransferParts uses the current versions. The first posting is where the
// money comes from.
func (s *Store) TransferParts(ctx context.Context, scope space.Scope, from, to ledger.Date) ([]recurring.Payment, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT e.transaction_id, e.date, m.account_id, p.account_id, p.minor, p.currency, p.scale
		FROM entry e CROSS JOIN posting m ON m.entry_id = e.id AND m.position = 0 CROSS JOIN posting p ON p.entry_id = e.id AND p.position = 1
		WHERE e.space_id = ? AND e.date BETWEEN ? AND ? AND e.kind = 'transfer' AND `+currentEntry+" ORDER BY e.date, e.transaction_id",
		scope.SpaceID(), from, to)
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
		if err := rows.Scan(&p.TransactionID, &p.Date, &p.AccountID, &p.CategoryID, &minor, &currency, &scale); err != nil {
			return nil, err
		}
		if p.Amount, err = money.Restore(minor, currency, scale); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// Payers adds up by category, or by movement to and from other spaces, and by
// the account that paid or received it. Only amounts in one currency count.
func (s *Store) Payers(ctx context.Context, scope space.Scope, from, to ledger.Date, currency string) ([]forecast.Payer, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT CASE WHEN e.kind IN ('sent', 'received') THEN e.kind ELSE p.account_id END, m.account_id,
		sum(abs(p.minor)) FROM entry e CROSS JOIN posting m ON m.entry_id = e.id AND m.position = 0
		CROSS JOIN posting p ON p.entry_id = e.id AND p.position > 0 CROSS JOIN account a ON a.id = p.account_id
		WHERE e.space_id = ? AND e.date BETWEEN ? AND ? AND e.kind IN ('expense', 'income', 'sent', 'received') AND p.currency = ? AND a.kind IN ('category', 'clearing') AND `+currentEntry+`
		GROUP BY 1, 2 ORDER BY 1, 3 DESC, 2`, scope.SpaceID(), from, to, currency)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []forecast.Payer
	for rows.Next() {
		var p forecast.Payer
		if err := rows.Scan(&p.Line, &p.AccountID, &p.Minor); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) Limits(ctx context.Context, scope space.Scope) ([]forecast.Limit, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT l.account_id, l.minor, l.currency, l.scale, l.version, p.login_name, l.changed_at
		FROM balance_limit l JOIN person p ON p.id = l.changed_by WHERE l.space_id = ? ORDER BY l.account_id`, scope.SpaceID())
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []forecast.Limit
	for rows.Next() {
		var l forecast.Limit
		var minor int64
		var currency, changed string
		var scale int
		if err := rows.Scan(&l.AccountID, &minor, &currency, &scale, &l.Version, &l.ChangedBy, &changed); err != nil {
			return nil, err
		}
		if l.Amount, err = money.Restore(minor, currency, scale); err != nil {
			return nil, err
		}
		if l.ChangedAt, err = time.Parse(timeFormat, changed); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// SetLimit expects version 0 if the account has none yet. Without an amount,
// the account goes back to the usual limit.
func (s *Store) SetLimit(ctx context.Context, scope space.Scope, accountID string, version int64, amount *money.Amount) error {
	return s.record(ctx, event{person: scope.PersonID(), agent: scope.AgentID(), action: "limit.changed", space: scope.SpaceID(), subject: accountID}, func(tx *sql.Tx) error {
		var res sql.Result
		var err error
		switch {
		case version == 0 && amount != nil:
			res, err = tx.ExecContext(ctx, `INSERT INTO balance_limit (space_id, account_id, minor, currency, scale, changed_by, changed_at)
				VALUES (?, ?, ?, ?, ?, ?, ?) ON CONFLICT DO NOTHING`, scope.SpaceID(), accountID, amount.Minor(), amount.Currency(), amount.Scale(),
				scope.PersonID(), now())
		case amount != nil:
			res, err = tx.ExecContext(ctx, `UPDATE balance_limit SET minor = ?, scale = ?, version = version + 1, changed_by = ?, changed_at = ?
				WHERE space_id = ? AND account_id = ? AND version = ? AND currency = ?`, amount.Minor(), amount.Scale(), scope.PersonID(), now(),
				scope.SpaceID(), accountID, version, amount.Currency())
		case version == 0:
			var exists bool
			err = tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM balance_limit WHERE space_id = ? AND account_id = ?)", scope.SpaceID(), accountID).Scan(&exists)
			if err == nil && exists {
				err = ledger.ErrConflict
			}
			return err
		default:
			res, err = tx.ExecContext(ctx, "DELETE FROM balance_limit WHERE space_id = ? AND account_id = ? AND version = ?", scope.SpaceID(), accountID, version)
		}
		return expectOne(res, err, ledger.ErrConflict)
	})
}
