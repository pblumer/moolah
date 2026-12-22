package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/pblumer/moolah/internal/forecast"
	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/space"
)

// Scenarios returns the scenarios of a space by name.
func (s *Store) Scenarios(ctx context.Context, scope space.Scope) ([]forecast.Scenario, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT c.id, c.name, c.changes, c.version, p.login_name, c.changed_at
		FROM scenario c JOIN person p ON p.id = c.changed_by WHERE c.space_id = ? ORDER BY c.name, c.id`, scope.SpaceID())
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []forecast.Scenario{}
	for rows.Next() {
		var one forecast.Scenario
		var changes, changed string
		if err := rows.Scan(&one.ID, &one.Name, &changes, &one.Version, &one.ChangedBy, &changed); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(changes), &one.Changes); err != nil {
			return nil, err
		}
		if one.ChangedAt, err = time.Parse(timeFormat, changed); err != nil {
			return nil, err
		}
		out = append(out, one)
	}
	return out, rows.Err()
}

func (s *Store) AddScenario(ctx context.Context, scope space.Scope, op ledger.Operation, one forecast.Scenario) (string, error) {
	changes, err := json.Marshal(one.Changes)
	if err != nil {
		return "", err
	}
	return s.once(ctx, scope, op, "scenario.added", one.ID, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "INSERT INTO scenario (id, space_id, name, changes, changed_by, changed_at) VALUES (?, ?, ?, ?, ?, ?)",
			one.ID, scope.SpaceID(), one.Name, string(changes), scope.PersonID(), now())
		return err
	})
}

func takeScenario(ctx context.Context, tx *sql.Tx, scope space.Scope, id string, version int64) error {
	res, err := tx.ExecContext(ctx, "UPDATE scenario SET version = version + 1 WHERE space_id = ? AND id = ? AND version = ?", scope.SpaceID(), id, version)
	if err := expectOne(res, err, ledger.ErrConflict); !errors.Is(err, ledger.ErrConflict) {
		return err
	}
	var exists bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM scenario WHERE space_id = ? AND id = ?)", scope.SpaceID(), id).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return forecast.ErrScenarioNotFound
	}
	return ledger.ErrConflict
}

func (s *Store) ChangeScenario(ctx context.Context, scope space.Scope, one forecast.Scenario) error {
	changes, err := json.Marshal(one.Changes)
	if err != nil {
		return err
	}
	return s.record(ctx, event{person: scope.PersonID(), agent: scope.AgentID(), action: "scenario.changed", space: scope.SpaceID(), subject: one.ID}, func(tx *sql.Tx) error {
		if err := takeScenario(ctx, tx, scope, one.ID, one.Version); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "UPDATE scenario SET name = ?, changes = ?, changed_by = ?, changed_at = ? WHERE id = ?",
			one.Name, string(changes), scope.PersonID(), now(), one.ID)
		return err
	})
}

func (s *Store) DeleteScenario(ctx context.Context, scope space.Scope, id string, version int64) error {
	return s.record(ctx, event{person: scope.PersonID(), agent: scope.AgentID(), action: "scenario.deleted", space: scope.SpaceID(), subject: id}, func(tx *sql.Tx) error {
		if err := takeScenario(ctx, tx, scope, id, version); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM scenario WHERE id = ?", id)
		return err
	})
}
