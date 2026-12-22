package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/pblumer/moolah/internal/goal"
	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/money"
	"github.com/pblumer/moolah/internal/space"
)

// Goals returns the goals of a space by name, with what is assigned to them.
func (s *Store) Goals(ctx context.Context, scope space.Scope) ([]goal.Goal, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT g.id, g.name, g.minor, g.currency, g.scale, coalesce(g.due, ''), coalesce(g.account_id, ''),
		g.version, p.login_name, g.changed_at FROM goal g JOIN person p ON p.id = g.changed_by WHERE g.space_id = ? ORDER BY g.name, g.id`, scope.SpaceID())
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []goal.Goal{}
	byID := map[string]int{}
	for rows.Next() {
		var g goal.Goal
		var minor int64
		var currency, changed string
		var scale int
		if err := rows.Scan(&g.ID, &g.Name, &minor, &currency, &scale, &g.Due, &g.AccountID, &g.Version, &g.ChangedBy, &changed); err != nil {
			return nil, err
		}
		if g.Target, err = money.Restore(minor, currency, scale); err != nil {
			return nil, err
		}
		if g.ChangedAt, err = time.Parse(timeFormat, changed); err != nil {
			return nil, err
		}
		byID[g.ID] = len(out)
		out = append(out, g)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	parts, err := s.db.QueryContext(ctx, `SELECT goal_id, account_id, minor FROM goal_part WHERE space_id = ? ORDER BY goal_id, account_id`, scope.SpaceID())
	if err != nil {
		return nil, err
	}
	defer func() { _ = parts.Close() }()
	for parts.Next() {
		var id, account string
		var minor int64
		if err := parts.Scan(&id, &account, &minor); err != nil {
			return nil, err
		}
		g := &out[byID[id]]
		amount, err := money.Restore(minor, g.Target.Currency(), g.Target.Scale())
		if err != nil {
			return nil, err
		}
		g.Parts = append(g.Parts, goal.Part{AccountID: account, Amount: amount})
	}
	return out, parts.Err()
}

// placeGoal writes what a goal counts and refuses an account that is counted
// twice.
func placeGoal(ctx context.Context, tx *sql.Tx, scope space.Scope, g goal.Goal) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM goal_part WHERE space_id = ? AND goal_id = ?", scope.SpaceID(), g.ID); err != nil {
		return err
	}
	var taken bool
	if g.AccountID != "" {
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM goal_part WHERE space_id = ?1 AND account_id = ?2)
			OR EXISTS (SELECT 1 FROM goal WHERE space_id = ?1 AND account_id = ?2 AND id <> ?3)`, scope.SpaceID(), g.AccountID, g.ID).Scan(&taken); err != nil {
			return err
		}
	}
	for _, p := range g.Parts {
		var whole bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM goal WHERE space_id = ? AND account_id = ?)", scope.SpaceID(), p.AccountID).Scan(&whole); err != nil {
			return err
		}
		taken = taken || whole
		if _, err := tx.ExecContext(ctx, "INSERT INTO goal_part (space_id, goal_id, account_id, minor) VALUES (?, ?, ?, ?)",
			scope.SpaceID(), g.ID, p.AccountID, p.Amount.Minor()); err != nil {
			return err
		}
	}
	if taken {
		return goal.ErrTaken
	}
	return nil
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func (s *Store) AddGoal(ctx context.Context, scope space.Scope, op ledger.Operation, g goal.Goal) (string, error) {
	return s.once(ctx, scope, op, "goal.added", g.ID, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO goal (id, space_id, name, minor, currency, scale, due, changed_by, changed_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, g.ID, scope.SpaceID(), g.Name, g.Target.Minor(), g.Target.Currency(), g.Target.Scale(),
			nullable(string(g.Due)), scope.PersonID(), now()); err != nil {
			return err
		}
		if err := placeGoal(ctx, tx, scope, g); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "UPDATE goal SET account_id = ? WHERE id = ?", nullable(g.AccountID), g.ID)
		return err
	})
}

func takeGoal(ctx context.Context, tx *sql.Tx, scope space.Scope, id string, version int64) error {
	res, err := tx.ExecContext(ctx, "UPDATE goal SET version = version + 1 WHERE space_id = ? AND id = ? AND version = ?", scope.SpaceID(), id, version)
	if err := expectOne(res, err, ledger.ErrConflict); !errors.Is(err, ledger.ErrConflict) {
		return err
	}
	var exists bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM goal WHERE space_id = ? AND id = ?)", scope.SpaceID(), id).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return goal.ErrNotFound
	}
	return ledger.ErrConflict
}

func (s *Store) ChangeGoal(ctx context.Context, scope space.Scope, g goal.Goal) error {
	return s.record(ctx, event{person: scope.PersonID(), agent: scope.AgentID(), action: "goal.changed", space: scope.SpaceID(), subject: g.ID}, func(tx *sql.Tx) error {
		if err := takeGoal(ctx, tx, scope, g.ID, g.Version); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE goal SET name = ?, minor = ?, currency = ?, scale = ?, due = ?, account_id = NULL,
			changed_by = ?, changed_at = ? WHERE id = ?`, g.Name, g.Target.Minor(), g.Target.Currency(), g.Target.Scale(), nullable(string(g.Due)),
			scope.PersonID(), now(), g.ID); err != nil {
			return err
		}
		if err := placeGoal(ctx, tx, scope, g); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "UPDATE goal SET account_id = ? WHERE id = ?", nullable(g.AccountID), g.ID)
		return err
	})
}

func (s *Store) DeleteGoal(ctx context.Context, scope space.Scope, id string, version int64) error {
	return s.record(ctx, event{person: scope.PersonID(), agent: scope.AgentID(), action: "goal.deleted", space: scope.SpaceID(), subject: id}, func(tx *sql.Tx) error {
		if err := takeGoal(ctx, tx, scope, id, version); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM goal_part WHERE space_id = ? AND goal_id = ?", scope.SpaceID(), id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM goal WHERE id = ?", id)
		return err
	})
}
