package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	"uuid"

	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/space"
)

// labelName returns the ID of a name and adds it if it is new.
func labelName(ctx context.Context, tx *sql.Tx, scope space.Scope, kind, name string) (id string, err error) {
	if _, err := tx.ExecContext(ctx, `INSERT INTO label_name (id, space_id, kind, name, key, created_at) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (space_id, kind, key) DO NOTHING`, uuid.NewV7().String(), scope.SpaceID(), kind, name, ledger.Fold(name), now()); err != nil {
		return "", err
	}
	err = tx.QueryRowContext(ctx, "SELECT id FROM label_name WHERE space_id = ? AND kind = ? AND key = ?",
		scope.SpaceID(), kind, ledger.Fold(name)).Scan(&id)
	return id, err
}

func insertLabels(ctx context.Context, tx *sql.Tx, scope space.Scope, transactionID string, l ledger.Labels) error {
	var counterparty any
	if l.Counterparty != "" {
		id, err := labelName(ctx, tx, scope, "counterparty", l.Counterparty)
		if err != nil {
			return err
		}
		counterparty = id
	}
	for _, tag := range l.Tags {
		id, err := labelName(ctx, tx, scope, "tag", tag)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO label_tag (transaction_id, revision, tag_id, space_id) VALUES (?, ?, ?, ?)",
			transactionID, l.Revision, id, scope.SpaceID()); err != nil {
			return err
		}
	}
	search := ledger.Fold(strings.Join(append([]string{l.Note, l.Counterparty}, l.Tags...), "\n"))
	_, err := tx.ExecContext(ctx, `INSERT INTO label (transaction_id, revision, space_id, note, counterparty_id, search, created_by, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, transactionID, l.Revision, scope.SpaceID(), l.Note, counterparty, search, scope.PersonID(), now())
	return err
}

func (s *Store) SetLabels(ctx context.Context, scope space.Scope, op ledger.Operation, transactionID string, l ledger.Labels) error {
	_, err := s.once(ctx, scope, op, "labels.changed", transactionID, func(tx *sql.Tx) error {
		var last int64
		if err := tx.QueryRowContext(ctx, `SELECT (SELECT coalesce(max(revision), 0) FROM label WHERE transaction_id = e.id)
			FROM entry e WHERE space_id = ? AND id = ? AND transaction_id = id`, scope.SpaceID(), transactionID).Scan(&last); err != nil {
			return noEntry(err)
		}
		if l.Revision != last+1 {
			return ledger.ErrConflict
		}
		return insertLabels(ctx, tx, scope, transactionID, l)
	})
	return err
}

// labelColumns reads a label l: revision, note, counterparty and tags. Names
// keep the spelling in which they were used first.
const labelColumns = `l.revision, l.note, coalesce((SELECT name FROM label_name WHERE id = l.counterparty_id), ''),
	(SELECT json_group_array(n.name ORDER BY n.key) FROM label_tag t JOIN label_name n ON n.id = t.tag_id
		WHERE t.transaction_id = l.transaction_id AND t.revision = l.revision)`

// lastLabel selects the label l that counts.
const lastLabel = "l.revision = (SELECT max(revision) FROM label WHERE transaction_id = l.transaction_id)"

func scanLabels(rows *sql.Rows, more ...any) (ledger.Labels, error) {
	var l ledger.Labels
	var tags string
	if err := rows.Scan(append(more, &l.Revision, &l.Note, &l.Counterparty, &tags)...); err != nil {
		return l, err
	}
	err := json.Unmarshal([]byte(tags), &l.Tags)
	return l, err
}

// addLabels sets the labels of entries. ids are their IDs as a JSON list.
func (s *Store) addLabels(ctx context.Context, scope space.Scope, ids string, entries []ledger.Entry) error {
	rows, err := s.db.QueryContext(ctx, `SELECT l.transaction_id, `+labelColumns+` FROM label l
		WHERE l.space_id = ? AND l.transaction_id IN (SELECT e.transaction_id FROM json_each(?) j CROSS JOIN entry e ON e.id = j.value)
			AND `+lastLabel, scope.SpaceID(), ids)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	all := map[string]ledger.Labels{}
	for rows.Next() {
		var id string
		l, err := scanLabels(rows, &id)
		if err != nil {
			return err
		}
		all[id] = l
	}
	for i := range entries {
		entries[i].Labels = all[entries[i].TransactionID]
	}
	return rows.Err()
}

func (s *Store) LabelHistory(ctx context.Context, scope space.Scope, transactionID string) ([]ledger.LabelChange, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT p.login_name, l.created_at, `+labelColumns+` FROM label l JOIN person p ON p.id = l.created_by
		WHERE l.space_id = ? AND l.transaction_id = ? ORDER BY l.revision`, scope.SpaceID(), transactionID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []ledger.LabelChange
	for rows.Next() {
		var c ledger.LabelChange
		var at string
		if c.Labels, err = scanLabels(rows, &c.By, &at); err != nil {
			return nil, err
		}
		if c.At, err = time.Parse(timeFormat, at); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) LabelNames(ctx context.Context, scope space.Scope) (out ledger.LabelNames, err error) {
	rows, err := s.db.QueryContext(ctx, "SELECT kind, name FROM label_name WHERE space_id = ? ORDER BY key", scope.SpaceID())
	if err != nil {
		return out, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var kind, name string
		if err := rows.Scan(&kind, &name); err != nil {
			return out, err
		}
		if kind == "tag" {
			out.Tags = append(out.Tags, name)
		} else {
			out.Counterparties = append(out.Counterparties, name)
		}
	}
	return out, rows.Err()
}

func (s *Store) Search(ctx context.Context, scope space.Scope, f ledger.Filter, after *ledger.Cursor, limit int) ([]ledger.Entry, error) {
	from := ledger.Cursor{Date: "9999-99-99"}
	if after != nil {
		from = *after
	}
	var failed error
	list := func(v any) string {
		text, err := json.Marshal(v)
		failed = errors.Join(failed, err)
		return string(text)
	}
	// The plus signs make SQLite go through the entries by day, so that it can
	// stop when the page is full.
	query := `SELECT e.id FROM entry e WHERE e.space_id = ? AND e.date BETWEEN ? AND ? AND (e.date, e.transaction_id) < (?, ?)`
	args := []any{scope.SpaceID(), f.From, f.To, from.Date, from.TransactionID}
	and := func(condition string, values ...any) {
		query += " AND " + condition
		args = append(args, values...)
	}
	// posting wants a posting with this condition. If few postings fit, they are
	// the start. Otherwise the pages fill quickly by looking at each entry. With
	// the plus signs, SQLite takes the index for the condition, which repeats the
	// space, or the postings of the entry.
	posting := func(condition string, values ...any) (string, []any) {
		values = append([]any{scope.SpaceID()}, values...)
		all := " FROM posting p WHERE +p.space_id = ? AND (" + condition + ")"
		one := " FROM posting p WHERE p.entry_id = e.id AND p.space_id = ? AND (" + condition + ")"
		return "CASE WHEN (SELECT count(*) FROM (SELECT 1" + all + " LIMIT 5000)) < 5000 THEN e.id IN (SELECT p.entry_id" + all +
			") ELSE EXISTS (SELECT 1" + strings.ReplaceAll(one, "p.space_id", "+p.space_id") + ") END", slices.Repeat(values, 3)
	}
	const label = "+e.transaction_id IN (SELECT l.transaction_id FROM label l WHERE l.space_id = ? AND " + lastLabel + " AND "
	if f.Text != "" {
		condition, values := label+"instr(l.search, ?) > 0)", []any{scope.SpaceID(), f.Text}
		if f.Named != nil {
			named, more := posting("p.space_id = ? AND p.account_id IN (SELECT value FROM json_each(?))", scope.SpaceID(), list(f.Named))
			condition, values = condition+" OR "+named, append(values, more...)
		}
		and("("+condition+")", values...)
	}
	if f.Counterparty != "" {
		and(label+"l.counterparty_id = (SELECT id FROM label_name WHERE space_id = ? AND kind = 'counterparty' AND key = ?))",
			scope.SpaceID(), scope.SpaceID(), f.Counterparty)
	}
	if f.Tag != "" {
		and(label+`EXISTS (SELECT 1 FROM label_tag t WHERE t.transaction_id = l.transaction_id AND t.revision = l.revision
			AND t.tag_id = (SELECT id FROM label_name WHERE space_id = ? AND kind = 'tag' AND key = ?)))`, scope.SpaceID(), scope.SpaceID(), f.Tag)
	}
	if f.AccountID != "" {
		condition, values := posting("p.space_id = ? AND p.account_id = ?", scope.SpaceID(), f.AccountID)
		and(condition, values...)
	}
	if f.CategoryIDs != nil {
		condition, values := posting("p.space_id = ? AND p.account_id IN (SELECT value FROM json_each(?))", scope.SpaceID(), list(f.CategoryIDs))
		and(condition, values...)
	}
	if f.Amounts != nil {
		const amounts = "p.space_id = ? AND p.scale = ? AND p.minor BETWEEN ? AND ?"
		var ranges []string
		var values []any
		for _, r := range f.Amounts {
			ranges = append(ranges, amounts, amounts)
			values = append(values, scope.SpaceID(), r.Scale, r.Min, r.Max, scope.SpaceID(), r.Scale, -r.Max, -r.Min)
		}
		condition, values := posting(strings.Join(ranges, " OR "), values...)
		and(condition, values...)
	}
	and(currentEntry)
	if failed != nil {
		return nil, failed
	}
	return s.entriesWhere(ctx, scope, query+" ORDER BY e.date DESC, e.transaction_id DESC LIMIT ?", append(args, limit)...)
}
