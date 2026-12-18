package sqlite

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/money"
	"github.com/pblumer/moolah/internal/space"
)

var _ ledger.Store = (*Store)(nil)

// once runs f unless the operation was already done. It returns the ID of the
// first result.
func (s *Store) once(ctx context.Context, scope space.Scope, op ledger.Operation, action, id string, f func(tx *sql.Tx) error) (string, error) {
	errDone := errors.New("already done")
	result := id
	err := s.record(ctx, event{person: scope.PersonID(), action: action, space: scope.SpaceID(), subject: id}, func(tx *sql.Tx) error {
		// Writing first takes the write lock at once, so everything read
		// afterwards is current.
		res, err := tx.ExecContext(ctx, `INSERT INTO operation (space_id, id, content_hash, result_id, created_at)
			VALUES (?, ?, ?, ?, ?) ON CONFLICT DO NOTHING`, scope.SpaceID(), op.ID, op.Hash[:], id, now())
		if err := expectOne(res, err, errDone); !errors.Is(err, errDone) {
			if err != nil {
				return err
			}
			return f(tx)
		}
		var hash []byte
		if err := tx.QueryRowContext(ctx, "SELECT content_hash, result_id FROM operation WHERE space_id = ? AND id = ?",
			scope.SpaceID(), op.ID).Scan(&hash, &result); err != nil {
			return err
		}
		if !bytes.Equal(hash, op.Hash[:]) {
			return ledger.ErrOperation
		}
		return errDone // rolls back, so there is no second audit event
	})
	if errors.Is(err, errDone) {
		err = nil
	}
	if err != nil {
		return "", err
	}
	return result, nil
}

func (s *Store) CreateAccount(ctx context.Context, scope space.Scope, op ledger.Operation, a ledger.Account) (string, error) {
	return s.once(ctx, scope, op, "account.created", a.ID, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "INSERT INTO account (id, space_id, type, currency, created_at) VALUES (?, ?, ?, nullif(?, ''), ?)",
			a.ID, scope.SpaceID(), a.Type, a.Currency, now())
		return err
	})
}

func (s *Store) Accounts(ctx context.Context, scope space.Scope) ([]ledger.Account, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id, type, coalesce(currency, '') FROM account WHERE space_id = ? ORDER BY id", scope.SpaceID())
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []ledger.Account{}
	for rows.Next() {
		var a ledger.Account
		if err := rows.Scan(&a.ID, &a.Type, &a.Currency); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) Post(ctx context.Context, scope space.Scope, op ledger.Operation, e ledger.Entry) (string, error) {
	action := "entry.posted"
	if e.Reverses != "" {
		action = "entry.reversed"
	}
	return s.once(ctx, scope, op, action, e.ID, func(tx *sql.Tx) error { return insertEntry(ctx, tx, scope, e) })
}

func insertEntry(ctx context.Context, tx *sql.Tx, scope space.Scope, e ledger.Entry) error {
	if e.Reverses != "" {
		var taken bool
		if err := tx.QueryRowContext(ctx, `SELECT reverses_id IS NOT NULL OR EXISTS (SELECT 1 FROM entry WHERE reverses_id = e.id)
			FROM entry e WHERE space_id = ? AND id = ?`, scope.SpaceID(), e.Reverses).Scan(&taken); err != nil {
			return noEntry(err)
		}
		if taken {
			return ledger.ErrReversed
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO entry (id, space_id, date, reverses_id, created_by, created_at)
		VALUES (?, ?, ?, nullif(?, ''), ?, ?)`, e.ID, scope.SpaceID(), e.Date, e.Reverses, e.CreatedBy, stamp(e.CreatedAt)); err != nil {
		return err
	}
	for i, p := range e.Postings {
		// Inserts nothing if the account does not fit.
		res, err := tx.ExecContext(ctx, `INSERT INTO posting (entry_id, position, space_id, account_id, minor, currency, scale)
			SELECT ?, ?, space_id, id, ?, ?, ? FROM account WHERE space_id = ? AND id = ? AND coalesce(currency, ?) = ?`,
			e.ID, i, p.Amount.Minor(), p.Amount.Currency(), p.Amount.Scale(),
			scope.SpaceID(), p.AccountID, p.Amount.Currency(), p.Amount.Currency())
		if err := expectOne(res, err, ledger.ErrAccount); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, "UPDATE entry SET sealed = 1 WHERE id = ?", e.ID)
	return err
}

func (s *Store) Entry(ctx context.Context, scope space.Scope, id string) (e ledger.Entry, err error) {
	var created string
	err = s.db.QueryRowContext(ctx, `SELECT e.id, e.date, coalesce(e.reverses_id, ''), coalesce(r.id, ''), e.created_by, e.created_at
		FROM entry e LEFT JOIN entry r ON r.reverses_id = e.id WHERE e.space_id = ? AND e.id = ?`, scope.SpaceID(), id).
		Scan(&e.ID, &e.Date, &e.Reverses, &e.ReversedBy, &e.CreatedBy, &created)
	if err != nil {
		return ledger.Entry{}, noEntry(err)
	}
	if e.CreatedAt, err = time.Parse(timeFormat, created); err != nil {
		return ledger.Entry{}, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT account_id, minor, currency, scale FROM posting
		WHERE space_id = ? AND entry_id = ? ORDER BY position`, scope.SpaceID(), id)
	if err != nil {
		return ledger.Entry{}, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var p ledger.Posting
		if p.AccountID, p.Amount, err = scanAmount(rows); err != nil {
			return ledger.Entry{}, err
		}
		e.Postings = append(e.Postings, p)
	}
	return e, rows.Err()
}

func (s *Store) Balances(ctx context.Context, scope space.Scope, until ledger.Date) (map[string][]money.Amount, error) {
	// SQLite reports an error if an integer sum overflows.
	rows, err := s.db.QueryContext(ctx, `SELECT p.account_id, sum(p.minor), p.currency, p.scale
		FROM posting p JOIN entry e ON e.id = p.entry_id WHERE p.space_id = ? AND e.date <= ?
		GROUP BY p.account_id, p.currency, p.scale ORDER BY p.account_id, p.currency, p.scale`, scope.SpaceID(), until)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string][]money.Amount{}
	for rows.Next() {
		id, amount, err := scanAmount(rows)
		if err != nil {
			return nil, err
		}
		out[id] = append(out[id], amount)
	}
	return out, rows.Err()
}

// scanAmount reads the columns account, minor, currency and scale.
func scanAmount(rows *sql.Rows) (accountID string, a money.Amount, err error) {
	var minor int64
	var currency string
	var scale int
	if err := rows.Scan(&accountID, &minor, &currency, &scale); err != nil {
		return "", money.Amount{}, err
	}
	a, err = money.Restore(minor, currency, scale)
	return accountID, a, err
}

func noEntry(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ledger.ErrNotFound
	}
	return err
}
