package sqlite

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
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

func (s *Store) Post(ctx context.Context, scope space.Scope, op ledger.Operation, entries ...ledger.Entry) (string, error) {
	last := entries[len(entries)-1]
	action := "entry.posted"
	if last.Reverses != "" {
		action = "entry.reversed"
	} else if last.ID != last.TransactionID {
		action = "entry.corrected"
	}
	return s.once(ctx, scope, op, action, last.ID, func(tx *sql.Tx) error {
		for i, e := range entries {
			if err := insertEntry(ctx, tx, scope, e); err != nil {
				return err
			}
			if i == len(entries)-1 {
				break // once adds its event
			}
			if err := insertEvent(ctx, tx, event{person: scope.PersonID(), action: "entry.reversed", space: scope.SpaceID(), subject: e.ID}); err != nil {
				return err
			}
		}
		return checkRules(ctx, tx, scope, last)
	})
}

// checkRules checks what depends on other transactions, after all is written.
func checkRules(ctx context.Context, tx *sql.Tx, scope space.Scope, e ledger.Entry) error {
	var broken bool
	switch e.Kind {
	case ledger.Spending, ledger.Refund:
		expense := e.TransactionID
		if e.Kind == ledger.Refund {
			expense = e.Refunds
		}
		// Reversals cancel out, so the sums need no other condition.
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1
			FROM (SELECT id FROM entry WHERE transaction_id = ? UNION ALL SELECT id FROM entry WHERE refunds_id = ?) e
			JOIN posting p ON p.entry_id = e.id JOIN account a ON a.id = p.account_id
			WHERE p.space_id = ? AND a.type = 'expense' GROUP BY p.account_id, p.currency HAVING sum(p.minor) < 0)`,
			expense, expense, scope.SpaceID()).Scan(&broken); err != nil {
			return err
		}
		if broken {
			return ledger.ErrRefund
		}
	case ledger.OpeningBalance:
		if err := tx.QueryRowContext(ctx, `SELECT count(*) > 1 FROM posting p JOIN entry e ON e.id = p.entry_id
			WHERE p.space_id = ? AND p.account_id = ? AND e.kind = 'opening' AND `+currentEntry,
			scope.SpaceID(), e.Postings[0].AccountID).Scan(&broken); err != nil {
			return err
		}
		if broken {
			return ledger.ErrOpening
		}
	}
	return nil
}

// currentEntry selects entries e that are neither reversed nor reversals.
const currentEntry = "e.reverses_id IS NULL AND NOT EXISTS (SELECT 1 FROM entry r WHERE r.reverses_id = e.id)"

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
	original := [3]any{}
	if e.Original.Currency() != "" {
		original = [3]any{e.Original.Minor(), e.Original.Currency(), e.Original.Scale()}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO entry (id, space_id, date, reverses_id, created_by, created_at, kind, transaction_id, refunds_id,
		original_minor, original_currency, original_scale)
		VALUES (?, ?, ?, nullif(?, ''), ?, ?, ?, ?, nullif(?, ''), ?, ?, ?)`, e.ID, scope.SpaceID(), e.Date, e.Reverses, e.CreatedBy,
		stamp(e.CreatedAt), e.Kind, e.TransactionID, e.Refunds, original[0], original[1], original[2]); err != nil {
		return err
	}
	for i, p := range e.Postings {
		var closed bool
		if err := tx.QueryRowContext(ctx, "SELECT closed FROM account WHERE space_id = ? AND id = ?",
			scope.SpaceID(), p.AccountID).Scan(&closed); errors.Is(err, sql.ErrNoRows) {
			return ledger.ErrAccount
		} else if err != nil {
			return err
		}
		if closed {
			return ledger.ErrClosed
		}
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

func (s *Store) Entry(ctx context.Context, scope space.Scope, id string) (ledger.Entry, error) {
	entries, err := s.entries(ctx, scope, []string{id})
	if err != nil {
		return ledger.Entry{}, err
	}
	if len(entries) == 0 {
		return ledger.Entry{}, ledger.ErrNotFound
	}
	return entries[0], nil
}

// entries loads entries in the order of the IDs. It leaves out unknown ones.
func (s *Store) entries(ctx context.Context, scope space.Scope, ids []string) ([]ledger.Entry, error) {
	list, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT e.id, e.transaction_id, e.kind, coalesce(e.refunds_id, ''), e.date,
		coalesce(e.reverses_id, ''), coalesce(r.id, ''), e.created_by, p.login_name, e.created_at,
		CASE WHEN e.kind NOT IN ('sent', 'received') OR e.reverses_id IS NOT NULL OR r.id IS NOT NULL THEN ''
			ELSE coalesce((SELECT CASE WHEN `+active+` THEN 'linked' ELSE 'reversed' END FROM `+linked+`
				ORDER BY l.created_at DESC, l.id DESC LIMIT 1), 'open') END,
		coalesce(e.original_minor, 0), coalesce(e.original_currency, ''), coalesce(e.original_scale, 0)
		FROM json_each(?) j JOIN entry e ON e.id = j.value JOIN person p ON p.id = e.created_by
		LEFT JOIN entry r ON r.reverses_id = e.id WHERE e.space_id = ? ORDER BY j.key`, string(list), scope.SpaceID())
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []ledger.Entry
	index := map[string]int{}
	for rows.Next() {
		var e ledger.Entry
		var created, currency string
		var minor int64
		var scale int
		if err := rows.Scan(&e.ID, &e.TransactionID, &e.Kind, &e.Refunds, &e.Date, &e.Reverses, &e.ReversedBy,
			&e.CreatedBy, &e.Author, &created, &e.Link, &minor, &currency, &scale); err != nil {
			return nil, err
		}
		if currency != "" {
			if e.Original, err = money.Restore(minor, currency, scale); err != nil {
				return nil, err
			}
		}
		if e.CreatedAt, err = time.Parse(timeFormat, created); err != nil {
			return nil, err
		}
		index[e.ID] = len(out)
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	lines, err := s.db.QueryContext(ctx, `SELECT p.entry_id, p.account_id, p.minor, p.currency, p.scale
		FROM json_each(?) j JOIN posting p ON p.entry_id = j.value WHERE p.space_id = ? ORDER BY j.key, p.position`,
		string(list), scope.SpaceID())
	if err != nil {
		return nil, err
	}
	defer func() { _ = lines.Close() }()
	for lines.Next() {
		var id, account, currency string
		var minor int64
		var scale int
		if err := lines.Scan(&id, &account, &minor, &currency, &scale); err != nil {
			return nil, err
		}
		amount, err := money.Restore(minor, currency, scale)
		if err != nil {
			return nil, err
		}
		e := &out[index[id]]
		e.Postings = append(e.Postings, ledger.Posting{AccountID: account, Amount: amount})
	}
	return out, lines.Err()
}

func (s *Store) entriesWhere(ctx context.Context, scope space.Scope, query string, args ...any) ([]ledger.Entry, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return s.entries(ctx, scope, ids)
}

func (s *Store) Transaction(ctx context.Context, scope space.Scope, id string) ([]ledger.Entry, error) {
	entries, err := s.entriesWhere(ctx, scope, `SELECT id FROM entry WHERE space_id = ? AND transaction_id = ?
		ORDER BY created_at, id`, scope.SpaceID(), id)
	if err == nil && len(entries) == 0 {
		err = ledger.ErrNotFound
	}
	return entries, err
}

func (s *Store) Refunds(ctx context.Context, scope space.Scope, id string) ([]ledger.Entry, error) {
	return s.entriesWhere(ctx, scope, "SELECT id FROM entry e WHERE space_id = ? AND refunds_id = ? AND "+currentEntry+
		" ORDER BY date, transaction_id", scope.SpaceID(), id)
}

func (s *Store) AccountEntries(ctx context.Context, scope space.Scope, accountID string, after *ledger.Cursor, deleted bool, limit int) ([]ledger.Entry, []money.Amount, error) {
	which := currentEntry
	if deleted {
		which = `e.reverses_id IS NULL AND NOT EXISTS (SELECT 1 FROM entry o WHERE o.transaction_id = e.transaction_id
			AND o.reverses_id IS NULL AND (o.created_at, o.id) > (e.created_at, e.id))
			AND EXISTS (SELECT 1 FROM entry r WHERE r.reverses_id = e.id)`
	}
	from := ledger.Cursor{Date: "9999-99-99"}
	if after != nil {
		from = *after
	}
	// A reversal has the date of its entry, so leaving out both keeps the sums.
	rows, err := s.db.QueryContext(ctx, `SELECT id, balance, currency, scale FROM (
			SELECT e.id, e.date, e.transaction_id, p.currency, p.scale,
				sum(sum(p.minor)) OVER (ORDER BY e.date, e.transaction_id) AS balance
			FROM posting p JOIN entry e ON e.id = p.entry_id
			WHERE p.space_id = ? AND p.account_id = ? AND `+which+` GROUP BY e.id)
		WHERE (date, transaction_id) < (?, ?) ORDER BY date DESC, transaction_id DESC LIMIT ?`,
		scope.SpaceID(), accountID, from.Date, from.TransactionID, limit)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = rows.Close() }()
	ids, balances := []string{}, []money.Amount{}
	for rows.Next() {
		id, balance, err := scanAmount(rows)
		if err != nil {
			return nil, nil, err
		}
		ids, balances = append(ids, id), append(balances, balance)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	entries, err := s.entries(ctx, scope, ids)
	return entries, balances, err
}

func (s *Store) CategorySums(ctx context.Context, scope space.Scope, from, to ledger.Date) (map[string][]money.Amount, error) {
	return s.sums(ctx, `JOIN account a ON a.id = p.account_id
		WHERE p.space_id = ? AND e.date BETWEEN ? AND ? AND a.type IN ('income', 'expense')`, scope.SpaceID(), from, to)
}

func (s *Store) Balances(ctx context.Context, scope space.Scope, until ledger.Date) (map[string][]money.Amount, error) {
	return s.sums(ctx, "WHERE p.space_id = ? AND e.date <= ?", scope.SpaceID(), until)
}

// sums adds up postings p of entries e by account.
func (s *Store) sums(ctx context.Context, where string, args ...any) (map[string][]money.Amount, error) {
	// SQLite reports an error if an integer sum overflows.
	rows, err := s.db.QueryContext(ctx, `SELECT p.account_id, sum(p.minor), p.currency, p.scale
		FROM posting p JOIN entry e ON e.id = p.entry_id `+where+`
		GROUP BY p.account_id, p.currency, p.scale ORDER BY p.account_id, p.currency, p.scale`, args...)
	return collectAmounts(rows, err)
}

// collectAmounts reads rows with the columns key, minor, currency and scale.
func collectAmounts(rows *sql.Rows, err error) (map[string][]money.Amount, error) {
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

// scanAmount reads the columns ID, minor, currency and scale.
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
