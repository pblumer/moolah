package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/pblumer/moolah/internal/budget"
	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/money"
	"github.com/pblumer/moolah/internal/space"
)

const selectRevision = `SELECT r.id, r.number, r.state, r.version, c.login_name, r.created_at, coalesce(a.login_name, ''), coalesce(r.adopted_at, ''),
	b.id, b.first_month, b.currency, b.scale
	FROM budget_revision r JOIN budget b ON b.id = r.budget_id JOIN person c ON c.id = r.created_by LEFT JOIN person a ON a.id = r.adopted_by
	WHERE r.space_id = ?`

func scanRevision(scan func(...any) error) (r budget.Revision, err error) {
	var created, adopted string
	if err = scan(&r.ID, &r.Number, &r.State, &r.Version, &r.CreatedBy, &created, &r.AdoptedBy, &adopted,
		&r.BudgetID, &r.First, &r.Currency, &r.Scale); err != nil {
		return r, err
	}
	if r.CreatedAt, err = time.Parse(timeFormat, created); err == nil && adopted != "" {
		r.AdoptedAt, err = time.Parse(timeFormat, adopted)
	}
	return r, err
}

func (s *Store) Budgets(ctx context.Context, scope space.Scope) ([]budget.Budget, error) {
	rows, err := s.db.QueryContext(ctx, selectRevision+" ORDER BY b.first_month DESC, r.number DESC", scope.SpaceID())
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []budget.Budget
	for rows.Next() {
		r, err := scanRevision(rows.Scan)
		if err != nil {
			return nil, err
		}
		if len(out) == 0 || out[len(out)-1].ID != r.BudgetID {
			out = append(out, budget.Budget{ID: r.BudgetID, First: r.First, Currency: r.Currency, Scale: r.Scale})
		}
		last := &out[len(out)-1]
		last.Revisions = append(last.Revisions, r.About)
	}
	return out, rows.Err()
}

func (s *Store) BudgetRevision(ctx context.Context, scope space.Scope, id string) (budget.Revision, error) {
	// One transaction, so that version and lines belong together
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return budget.Revision{}, err
	}
	defer func() { _ = tx.Rollback() }()
	r, err := scanRevision(tx.QueryRowContext(ctx, selectRevision+" AND r.id = ?", scope.SpaceID(), id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return budget.Revision{}, budget.ErrNotFound
	}
	if err != nil {
		return budget.Revision{}, err
	}
	var proposal string
	if err := tx.QueryRowContext(ctx, "SELECT coalesce((SELECT content FROM budget_proposal WHERE revision_id = ?), 'null')", id).Scan(&proposal); err != nil {
		return budget.Revision{}, err
	}
	if err := json.Unmarshal([]byte(proposal), &r.Proposal); err != nil {
		return budget.Revision{}, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT line, category_id IS NOT NULL, m1, m2, m3, m4, m5, m6, m7, m8, m9, m10, m11, m12
		FROM budget_line WHERE space_id = ? AND revision_id = ? ORDER BY line`, scope.SpaceID(), id)
	if err != nil {
		return budget.Revision{}, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var key string
		var category bool
		var minor [budget.Months]int64
		to := []any{&key, &category}
		for i := range minor {
			to = append(to, &minor[i])
		}
		if err := rows.Scan(to...); err != nil {
			return budget.Revision{}, err
		}
		l := budget.Line{Movement: budget.Movement(key)}
		if category {
			l = budget.Line{CategoryID: key}
		}
		for i, m := range minor {
			if l.Amounts[i], err = money.Restore(m, r.Currency, r.Scale); err != nil {
				return budget.Revision{}, err
			}
		}
		r.Lines = append(r.Lines, l)
	}
	return r, rows.Err()
}

func insertLines(ctx context.Context, tx *sql.Tx, scope space.Scope, id string, lines []budget.Line) error {
	for _, l := range lines {
		args := []any{id, scope.SpaceID(), l.CategoryID + string(l.Movement), l.CategoryID}
		for _, a := range l.Amounts {
			args = append(args, a.Minor())
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO budget_line (revision_id, space_id, line, category_id, m1, m2, m3, m4, m5, m6, m7, m8, m9, m10, m11, m12)
			VALUES (?, ?, ?, nullif(?, ''), ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, args...); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) StartBudget(ctx context.Context, scope space.Scope, op ledger.Operation, r budget.Revision, replaces budget.Version) (string, error) {
	action := "budget.started"
	if replaces.ID != "" {
		action = "budget.replaced"
	}
	return s.once(ctx, scope, op, action, r.ID, func(tx *sql.Tx) error {
		var id, currency string
		var scale int
		err := tx.QueryRowContext(ctx, "SELECT id, currency, scale FROM budget WHERE space_id = ? AND first_month = ?",
			scope.SpaceID(), r.First).Scan(&id, &currency, &scale)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			var overlaps bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM budget WHERE space_id = ?1
				AND abs(substr(first_month, 1, 4) * 12 + substr(first_month, 6) - substr(?2, 1, 4) * 12 - substr(?2, 6)) < 12)`,
				scope.SpaceID(), r.First).Scan(&overlaps); err != nil {
				return err
			}
			if overlaps {
				return budget.ErrOverlap
			}
			id = r.BudgetID
			if _, err := tx.ExecContext(ctx, "INSERT INTO budget (id, space_id, first_month, currency, scale) VALUES (?, ?, ?, ?, ?)",
				id, scope.SpaceID(), r.First, r.Currency, r.Scale); err != nil {
				return err
			}
		case err != nil:
			return err
		case len(r.Lines) > 0 && (currency != r.Currency || scale != r.Scale):
			return budget.ErrCurrency
		}
		if replaces.ID != "" {
			var same bool
			if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM budget_revision WHERE id = ? AND budget_id = ?)", replaces.ID, id).Scan(&same); err != nil {
				return err
			}
			if !same {
				return budget.ErrNotFound
			}
			if err := deleteDraft(ctx, tx, scope, replaces.ID, replaces.Version); err != nil {
				return err
			}
		}
		var draft bool
		var number int
		if err := tx.QueryRowContext(ctx, "SELECT coalesce(max(state = 'draft'), 0), coalesce(max(number), 0) + 1 FROM budget_revision WHERE budget_id = ?",
			id).Scan(&draft, &number); err != nil {
			return err
		}
		if draft {
			return budget.ErrDraft
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO budget_revision (id, space_id, budget_id, number, created_by, created_at) VALUES (?, ?, ?, ?, ?, ?)",
			r.ID, scope.SpaceID(), id, number, r.CreatedBy, stamp(r.CreatedAt)); err != nil {
			return err
		}
		if r.Proposal != nil {
			content, err := json.Marshal(r.Proposal)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO budget_proposal (revision_id, space_id, content) VALUES (?, ?, ?)", r.ID, scope.SpaceID(), string(content)); err != nil {
				return err
			}
		}
		return insertLines(ctx, tx, scope, r.ID, r.Lines)
	})
}

// deleteDraft leaves the budget, also if nothing is left of it.
func deleteDraft(ctx context.Context, tx *sql.Tx, scope space.Scope, id string, version int64) error {
	if err := takeDraft(ctx, tx, scope, id, version); err != nil {
		return err
	}
	for _, statement := range []string{
		"DELETE FROM budget_proposal WHERE revision_id = ?",
		"DELETE FROM budget_line WHERE revision_id = ?",
		"DELETE FROM budget_revision WHERE id = ?",
	} {
		if _, err := tx.ExecContext(ctx, statement, id); err != nil {
			return err
		}
	}
	return nil
}

// takeDraft changes the version of a draft first, which takes the write lock.
func takeDraft(ctx context.Context, tx *sql.Tx, scope space.Scope, id string, version int64) error {
	res, err := tx.ExecContext(ctx, "UPDATE budget_revision SET version = version + 1 WHERE space_id = ? AND id = ? AND version = ? AND state = 'draft'",
		scope.SpaceID(), id, version)
	if err := expectOne(res, err, ledger.ErrConflict); !errors.Is(err, ledger.ErrConflict) {
		return err
	}
	var state budget.State
	err = tx.QueryRowContext(ctx, "SELECT state FROM budget_revision WHERE space_id = ? AND id = ?", scope.SpaceID(), id).Scan(&state)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return budget.ErrNotFound
	case err != nil:
		return err
	case state != budget.Draft:
		return budget.ErrState
	}
	return ledger.ErrConflict
}

func (s *Store) SaveBudget(ctx context.Context, scope space.Scope, id string, version int64, lines []budget.Line) error {
	return s.record(ctx, event{person: scope.PersonID(), agent: scope.AgentID(), action: "budget.saved", space: scope.SpaceID(), subject: id}, func(tx *sql.Tx) error {
		if err := takeDraft(ctx, tx, scope, id, version); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM budget_line WHERE revision_id = ?", id); err != nil {
			return err
		}
		return insertLines(ctx, tx, scope, id, lines)
	})
}

func (s *Store) DiscardBudget(ctx context.Context, scope space.Scope, id string, version int64) error {
	return s.record(ctx, event{person: scope.PersonID(), agent: scope.AgentID(), action: "budget.discarded", space: scope.SpaceID(), subject: id}, func(tx *sql.Tx) error {
		if err := deleteDraft(ctx, tx, scope, id, version); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM budget WHERE space_id = ? AND id NOT IN (SELECT budget_id FROM budget_revision)", scope.SpaceID())
		return err
	})
}

func (s *Store) AdoptBudget(ctx context.Context, scope space.Scope, op ledger.Operation, id string, version int64, at time.Time) error {
	_, err := s.once(ctx, scope, op, "budget.adopted", id, func(tx *sql.Tx) error {
		if err := takeDraft(ctx, tx, scope, id, version); err != nil {
			return err
		}
		var lines int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM budget_line WHERE revision_id = ?", id).Scan(&lines); err != nil {
			return err
		}
		if lines == 0 {
			return budget.ErrEmpty
		}
		closed, err := closedLines(ctx, tx, id)
		if err != nil {
			return err
		}
		if len(closed) > 0 {
			return budget.ClosedError{CategoryIDs: closed}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE budget_revision SET state = 'archived' WHERE state = 'adopted'
			AND budget_id = (SELECT budget_id FROM budget_revision WHERE id = ?)`, id); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "UPDATE budget_revision SET state = 'adopted', adopted_by = ?, adopted_at = ? WHERE id = ?",
			scope.PersonID(), stamp(at), id)
		return err
	})
	return err
}

// closedLines leaves out categories of the adopted revision: somebody closed
// them during the year, and what was planned for them still counts.
func closedLines(ctx context.Context, tx *sql.Tx, id string) (out []string, err error) {
	rows, err := tx.QueryContext(ctx, `SELECT a.id FROM budget_line l JOIN account a ON a.id = l.category_id
		WHERE l.revision_id = ?1 AND a.closed = 1 AND l.line NOT IN (SELECT o.line FROM budget_line o JOIN budget_revision r ON r.id = o.revision_id
			WHERE r.state = 'adopted' AND r.budget_id = (SELECT budget_id FROM budget_revision WHERE id = ?1))
		ORDER BY a.id`, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
