package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/pblumer/moolah/internal/forecast"
	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/space"
)

const keptColumns = `SELECT k.id, k.note, p.login_name, k.kept_at, k.content FROM kept_forecast k JOIN person p ON p.id = k.kept_by`

func scanKept(row interface{ Scan(...any) error }) (forecast.Stored, error) {
	var one forecast.Stored
	var kept, content string
	if err := row.Scan(&one.ID, &one.Note, &one.KeptBy, &kept, &content); err != nil {
		return one, err
	}
	one.Content = []byte(content)
	var err error
	one.KeptAt, err = time.Parse(timeFormat, kept)
	return one, err
}

// KeptForecasts returns the kept forecasts of a space, newest first.
func (s *Store) KeptForecasts(ctx context.Context, scope space.Scope) ([]forecast.Stored, error) {
	rows, err := s.db.QueryContext(ctx, keptColumns+" WHERE k.space_id = ? ORDER BY k.kept_at DESC, k.id DESC", scope.SpaceID())
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []forecast.Stored{}
	for rows.Next() {
		one, err := scanKept(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, one)
	}
	return out, rows.Err()
}

func (s *Store) KeptForecast(ctx context.Context, scope space.Scope, id string) (forecast.Stored, error) {
	one, err := scanKept(s.db.QueryRowContext(ctx, keptColumns+" WHERE k.space_id = ? AND k.id = ?", scope.SpaceID(), id))
	if errors.Is(err, sql.ErrNoRows) {
		return one, forecast.ErrKeptNotFound
	}
	return one, err
}

func (s *Store) KeepForecast(ctx context.Context, scope space.Scope, op ledger.Operation, one forecast.Stored) (string, error) {
	return s.once(ctx, scope, op, "forecast.kept", one.ID, func(tx *sql.Tx) error {
		var count int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM kept_forecast WHERE space_id = ?", scope.SpaceID()).Scan(&count); err != nil {
			return err
		}
		if count >= forecast.MostKept {
			return forecast.ErrKeptFull
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO kept_forecast (id, space_id, note, content, kept_by, kept_at) VALUES (?, ?, ?, ?, ?, ?)",
			one.ID, scope.SpaceID(), one.Note, string(one.Content), scope.PersonID(), now())
		return err
	})
}

func (s *Store) ForgetForecast(ctx context.Context, scope space.Scope, id string) error {
	return s.record(ctx, event{person: scope.PersonID(), agent: scope.AgentID(), action: "forecast.forgotten", space: scope.SpaceID(), subject: id}, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, "DELETE FROM kept_forecast WHERE space_id = ? AND id = ?", scope.SpaceID(), id)
		return expectOne(res, err, forecast.ErrKeptNotFound)
	})
}
