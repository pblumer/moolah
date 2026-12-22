package sqlite

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/money"
	"github.com/pblumer/moolah/internal/space"
)

var _ ledger.Store = (*Store)(nil)

// countBooking counts a booking by an agent and refuses one beyond its
// daily limit.
func countBooking(ctx context.Context, tx *sql.Tx, scope space.Scope, op ledger.Operation) error {
	if scope.AgentID() == "" {
		return nil
	}
	if op.Agent != scope.AgentID() || op.PerDay <= 0 {
		return ledger.Refusal{Reason: "level"} // not checked against a grant
	}
	day := time.Now().UTC().Format(time.DateOnly)
	if _, err := tx.ExecContext(ctx, "DELETE FROM agent_booking WHERE day < ?", day); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO agent_booking (agent_id, space_id, day, bookings) VALUES (?, ?, ?, 1)
		ON CONFLICT DO UPDATE SET bookings = bookings + 1 WHERE bookings < ?`, op.Agent, scope.SpaceID(), day, op.PerDay)
	return expectOne(res, err, ledger.Refusal{Reason: "per_day"})
}

// once runs f unless the operation was already done. It returns the ID of the
// first result.
func (s *Store) once(ctx context.Context, scope space.Scope, op ledger.Operation, action, id string, f func(tx *sql.Tx) error) (string, error) {
	errDone := errors.New("already done")
	result := id
	err := s.record(ctx, event{person: scope.PersonID(), agent: scope.AgentID(), action: action, space: scope.SpaceID(), subject: id}, func(tx *sql.Tx) error {
		// Writing first takes the write lock at once, so everything read
		// afterwards is current.
		res, err := tx.ExecContext(ctx, `INSERT INTO operation (space_id, id, content_hash, result_id, created_at)
			VALUES (?, ?, ?, ?, ?) ON CONFLICT DO NOTHING`, scope.SpaceID(), op.ID, op.Hash[:], id, now())
		if err := expectOne(res, err, errDone); !errors.Is(err, errDone) {
			if err != nil {
				return err
			}
			if op.Agent != "" {
				if err := proposedOtherwise(ctx, tx, scope, op); err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx, "INSERT INTO agent_operation (space_id, operation_id, agent_id) VALUES (?, ?, ?)",
					scope.SpaceID(), op.ID, op.Agent); err != nil {
					return err
				}
			}
			if op.Proposal != "" {
				if scope.AgentID() != "" {
					return ledger.Refusal{Reason: "level"} // only people approve
				}
				if err := approveProposal(ctx, tx, scope, op); err != nil {
					return err
				}
			} else if err := countBooking(ctx, tx, scope, op); err != nil {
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
		if r := ledger.ReceiptOf(ctx); r != nil {
			r.Replayed = true
		}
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
			if err := insertEvent(ctx, tx, event{person: scope.PersonID(), agent: scope.AgentID(), action: "entry.reversed", space: scope.SpaceID(), subject: e.ID}); err != nil {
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
	// A transfer can have been an expense before; then it must have no refunds.
	case ledger.Spending, ledger.Refund, ledger.Transfer:
		expense := e.TransactionID
		if e.Kind == ledger.Refund {
			expense = e.Refunds
		}
		// Reversals cancel out, so the sums need no other condition.
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1
			FROM (SELECT id FROM entry WHERE transaction_id = ? UNION ALL SELECT id FROM entry WHERE refunds_id = ?) e
			JOIN posting p ON p.entry_id = e.id JOIN account a ON a.id = p.account_id
			WHERE +p.space_id = ? AND a.type = 'expense' GROUP BY p.account_id, p.currency HAVING sum(p.minor) < 0)`,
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

// The queries for one transaction write +space_id: without statistics, SQLite
// would otherwise read all entries or postings of the space instead of using
// the index for the transaction (M5.8).

// currentEntry selects entries e that are neither reversed nor reversals. The
// plus sign excludes the index on this column: nearly all entries have NULL, but
// SQLite expects few and would read all of them.
const currentEntry = "+e.reverses_id IS NULL AND NOT EXISTS (SELECT 1 FROM entry r WHERE r.reverses_id = e.id)"

func insertEntry(ctx context.Context, tx writer, scope space.Scope, e ledger.Entry) error {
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
		res, err := tx.ExecContext(ctx, `INSERT INTO posting (entry_id, position, space_id, account_id, minor, currency, scale, date)
			SELECT ?, ?, space_id, id, ?, ?, ?, ? FROM account WHERE space_id = ? AND id = ? AND coalesce(currency, ?) = ?`,
			e.ID, i, p.Amount.Minor(), p.Amount.Currency(), p.Amount.Scale(), e.Date,
			scope.SpaceID(), p.AccountID, p.Amount.Currency(), p.Amount.Currency())
		if err := expectOne(res, err, ledger.ErrAccount); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, "UPDATE entry SET sealed = 1 WHERE id = ?", e.ID); err != nil {
		return err
	}
	if e.ID != e.TransactionID || e.Labels.Revision == 0 {
		return nil
	}
	return insertLabels(ctx, tx, scope, e.TransactionID, e.Labels)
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
// With CROSS JOIN, SQLite starts with the IDs instead of the whole space.
func (s *Store) entries(ctx context.Context, scope space.Scope, ids []string) ([]ledger.Entry, error) {
	return loadEntries(ctx, s.db, scope, ids)
}

// querier is the database or a transaction.
type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// writer is a transaction, or one that keeps its statements.
type writer interface {
	querier
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// prepared keeps the statements of a transaction. SQLite compiles all triggers
// of a table with every statement, which takes longer than running it.
type prepared struct {
	tx         *sql.Tx
	statements map[string]*sql.Stmt
}

func prepare(tx *sql.Tx) *prepared { return &prepared{tx, map[string]*sql.Stmt{}} }

func (p *prepared) get(ctx context.Context, query string) (*sql.Stmt, error) {
	if s := p.statements[query]; s != nil {
		return s, nil
	}
	s, err := p.tx.PrepareContext(ctx, query)
	if err == nil {
		p.statements[query] = s
	}
	return s, err
}

func (p *prepared) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	s, err := p.get(ctx, query)
	if err != nil {
		return nil, err
	}
	return s.ExecContext(ctx, args...)
}

func (p *prepared) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	s, err := p.get(ctx, query)
	if err != nil {
		return nil, err
	}
	return s.QueryContext(ctx, args...)
}

func (p *prepared) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	s, err := p.get(ctx, query)
	if err != nil {
		return p.tx.QueryRowContext(ctx, query, args...) // returns the error
	}
	return s.QueryRowContext(ctx, args...)
}

func (p *prepared) close() {
	for _, s := range p.statements {
		_ = s.Close()
	}
}

func loadEntries(ctx context.Context, q querier, scope space.Scope, ids []string) ([]ledger.Entry, error) {
	list, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	rows, err := q.QueryContext(ctx, `SELECT e.id, e.transaction_id, e.kind, coalesce(e.refunds_id, ''), e.date,
		coalesce(e.reverses_id, ''), coalesce(r.id, ''), e.created_by, p.login_name, e.created_at,
		CASE WHEN e.kind NOT IN ('sent', 'received') OR e.reverses_id IS NOT NULL OR r.id IS NOT NULL THEN ''
			ELSE coalesce((SELECT CASE WHEN `+active+` THEN 'linked' ELSE 'reversed' END FROM `+linked+`
				ORDER BY l.created_at DESC, l.id DESC LIMIT 1), 'open') END,
		coalesce(e.original_minor, 0), coalesce(e.original_currency, ''), coalesce(e.original_scale, 0)
		FROM json_each(?) j CROSS JOIN entry e ON e.id = j.value JOIN person p ON p.id = e.created_by
		LEFT JOIN entry r ON r.reverses_id = e.id WHERE +e.space_id = ? ORDER BY j.key`, string(list), scope.SpaceID())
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

	lines, err := q.QueryContext(ctx, `SELECT p.entry_id, p.account_id, p.minor, p.currency, p.scale
		FROM json_each(?) j CROSS JOIN posting p ON p.entry_id = j.value WHERE +p.space_id = ? ORDER BY j.key, p.position`,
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
	if err := lines.Err(); err != nil {
		return nil, err
	}
	return out, addLabels(ctx, q, scope, string(list), out)
}

func (s *Store) entriesWhere(ctx context.Context, scope space.Scope, query string, args ...any) ([]ledger.Entry, error) {
	ids, err := collectIDs(s.db.QueryContext(ctx, query, args...))
	if err != nil {
		return nil, err
	}
	return s.entries(ctx, scope, ids)
}

func collectIDs(rows *sql.Rows, err error) ([]string, error) {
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
	return ids, rows.Err()
}

func (s *Store) Transaction(ctx context.Context, scope space.Scope, id string) ([]ledger.Entry, error) {
	entries, err := s.entriesWhere(ctx, scope, `SELECT id FROM entry WHERE +space_id = ? AND transaction_id = ?
		ORDER BY created_at, id`, scope.SpaceID(), id)
	if err == nil && len(entries) == 0 {
		err = ledger.ErrNotFound
	}
	return entries, err
}

func (s *Store) Refunds(ctx context.Context, scope space.Scope, id string) ([]ledger.Entry, error) {
	return s.entriesWhere(ctx, scope, "SELECT id FROM entry e WHERE +space_id = ? AND refunds_id = ? AND "+currentEntry+
		" ORDER BY date, transaction_id", scope.SpaceID(), id)
}

// AccountEntries relies on an account with a balance having one currency and scale.
func (s *Store) AccountEntries(ctx context.Context, scope space.Scope, accountID string, after *ledger.Cursor, deleted bool, limit int) ([]ledger.Entry, []money.Amount, error) {
	from := ledger.Cursor{Date: "9999-99-99"}
	if after != nil {
		from = *after
	}
	source := ` FROM posting p CROSS JOIN entry e ON e.id = p.entry_id
		WHERE p.space_id = ?1 AND p.account_id = ?2 AND p.currency = (SELECT currency FROM account WHERE id = ?2)
			AND p.scale = (SELECT scale FROM posting WHERE space_id = ?1 AND account_id = ?2 LIMIT 1) AND p.date <= ?3 AND ` + currentEntry
	if deleted {
		// There are few reversals, so start with them.
		source = ` FROM entry r CROSS JOIN entry e ON e.id = r.reverses_id CROSS JOIN posting p ON p.entry_id = e.id
			WHERE r.reverses_id > '' AND +r.space_id = ?1 AND +p.account_id = ?2 AND NOT EXISTS (SELECT 1 FROM entry o
				WHERE o.transaction_id = e.transaction_id AND +o.reverses_id IS NULL AND (o.created_at, o.id) > (e.created_at, e.id))`
	}
	// From the balance after the newest transaction of the page, go back change
	// by change. A reversal has the day and transaction of its entry, so that it
	// does not disturb the sum. An account can occur twice in an entry.
	rows, err := s.db.QueryContext(ctx, `WITH page AS MATERIALIZED (
			SELECT e.id, e.date, e.transaction_id, p.currency, p.scale,
				(SELECT sum(minor) FROM posting WHERE entry_id = e.id AND +account_id = ?2) AS change`+source+`
				AND p.position = (SELECT min(position) FROM posting WHERE entry_id = e.id AND +account_id = ?2)
				AND (p.date, e.transaction_id) < (?3, ?4) ORDER BY p.date DESC, e.transaction_id DESC LIMIT ?5),
		newest AS MATERIALIZED (SELECT date, transaction_id FROM page ORDER BY date DESC, transaction_id DESC LIMIT 1),
		total AS MATERIALIZED (SELECT sum(p.minor) AS minor FROM newest n CROSS JOIN posting p WHERE p.space_id = ?1 AND p.account_id = ?2
			AND (p.date < n.date OR p.date = n.date AND (SELECT transaction_id FROM entry WHERE id = p.entry_id) <= n.transaction_id))
		SELECT id, total.minor + change - sum(change) OVER (ORDER BY date DESC, transaction_id DESC), currency, scale
		FROM page, total ORDER BY date DESC, transaction_id DESC`, scope.SpaceID(), accountID, from.Date, from.TransactionID, limit)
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
	// SQLite reports an error if an integer sum overflows.
	rows, err := s.db.QueryContext(ctx, `SELECT p.account_id, sum(p.minor), p.currency, p.scale
		FROM entry e CROSS JOIN posting p ON p.entry_id = e.id JOIN account a ON a.id = p.account_id
		WHERE e.space_id = ? AND e.date BETWEEN ? AND ? AND a.type IN ('income', 'expense')
		GROUP BY p.account_id, p.currency, p.scale ORDER BY p.account_id, p.currency, p.scale`, scope.SpaceID(), from, to)
	return collectAmounts(rows, err)
}

func (s *Store) Balances(ctx context.Context, scope space.Scope, accountIDs []string, days ...ledger.Date) ([]map[string][]money.Amount, error) {
	out := make([]map[string][]money.Amount, len(days))
	for i := range out {
		out[i] = map[string][]money.Amount{}
	}
	ids, err := json.Marshal(accountIDs)
	if err != nil || len(days) == 0 {
		return out, err
	}
	// All days in one pass, because that takes most of the time.
	var sums strings.Builder
	var args []any
	for _, day := range days {
		sums.WriteString(", sum(minor) FILTER (WHERE date <= ?)")
		args = append(args, day)
	}
	rows, err := s.db.QueryContext(ctx, "SELECT account_id, currency, scale"+sums.String()+` FROM posting
		WHERE space_id = ? AND account_id IN (SELECT value FROM json_each(?)) AND date <= ? GROUP BY account_id, currency, scale
		ORDER BY account_id, currency, scale`, append(args, scope.SpaceID(), string(ids), slices.Max(days))...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id, currency string
		var scale int
		values := make([]sql.NullInt64, len(days)) // NULL: nothing until that day
		columns := []any{&id, &currency, &scale}
		for i := range values {
			columns = append(columns, &values[i])
		}
		if err := rows.Scan(columns...); err != nil {
			return nil, err
		}
		for i, value := range values {
			if !value.Valid {
				continue
			}
			amount, err := money.Restore(value.Int64, currency, scale)
			if err != nil {
				return nil, err
			}
			out[i][id] = append(out[i][id], amount)
		}
	}
	return out, rows.Err()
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
