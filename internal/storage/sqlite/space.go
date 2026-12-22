package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"time"
	"uuid"

	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/space"
)

var _ space.Store = (*Store)(nil)

func (s *Store) Role(ctx context.Context, personID, spaceID string) (role space.Role, err error) {
	err = s.db.QueryRowContext(ctx, "SELECT role FROM membership WHERE space_id = ? AND person_id = ?", spaceID, personID).Scan(&role)
	return role, noSpace(err)
}

const selectSpace = `SELECT s.id, s.kind, s.name, s.currency, s.fiscal_year_start_month, s.keep_originals, coalesce(sm.address, ''), coalesce(sm.name, ''), s.version, m.role
	FROM membership m JOIN space s ON s.id = m.space_id LEFT JOIN space_model sm ON sm.space_id = s.id WHERE m.person_id = ?`

func scanSpace(scan func(...any) error) (out space.Space, err error) {
	err = scan(&out.ID, &out.Kind, &out.Name, &out.Currency, &out.FiscalYearStartMonth, &out.KeepOriginals, &out.ModelAddress, &out.ModelName, &out.Version, &out.Role)
	return out, err
}

func (s *Store) Spaces(ctx context.Context, personID string) ([]space.Space, error) {
	rows, err := s.db.QueryContext(ctx, selectSpace+" ORDER BY s.created_at, s.id", personID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []space.Space{}
	for rows.Next() {
		one, err := scanSpace(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, one)
	}
	return out, rows.Err()
}

func (s *Store) Space(ctx context.Context, scope space.Scope) (space.Space, error) {
	out, err := scanSpace(s.db.QueryRowContext(ctx, selectSpace+" AND s.id = ?", scope.PersonID(), scope.SpaceID()).Scan)
	return out, noSpace(err)
}

func (s *Store) CreateSpace(ctx context.Context, personID string, created space.Space) error {
	return s.record(ctx, event{person: personID, action: "space.created", space: created.ID}, func(tx *sql.Tx) error {
		return insertSpace(ctx, tx, personID, created)
	})
}

func insertSpace(ctx context.Context, tx *sql.Tx, personID string, created space.Space) error {
	at := stamp(time.Now())
	if _, err := tx.ExecContext(ctx, `INSERT INTO space (id, kind, name, currency, fiscal_year_start_month, keep_originals, version, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, created.ID, created.Kind, created.Name, created.Currency,
		created.FiscalYearStartMonth, created.KeepOriginals, created.Version, at); err != nil {
		return err
	}
	if err := setModel(ctx, tx, created.ID, created.Details); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "INSERT INTO membership (space_id, person_id, role, created_at) VALUES (?, ?, ?, ?)",
		created.ID, personID, space.Owner, at)
	if err != nil {
		return err
	}
	var locale string
	if err := tx.QueryRowContext(ctx, "SELECT locale FROM person WHERE id = ?", personID).Scan(&locale); err != nil {
		return err
	}
	for _, kind := range []ledger.Kind{ledger.Opening, ledger.Clearing, ledger.Exchanging} {
		a := ledger.Account{ID: uuid.NewV7().String(), Kind: kind, Type: ledger.Equity}
		if err := insertAccount(ctx, tx, created.ID, a); err != nil {
			return err
		}
	}
	return insertCategories(ctx, tx, created.ID, ledger.StarterCategories(locale))
}

func (s *Store) UpdateSpace(ctx context.Context, scope space.Scope, version int64, d space.Details) error {
	return s.record(ctx, event{person: scope.PersonID(), agent: scope.AgentID(), action: "space.changed", space: scope.SpaceID()}, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE space SET name = ?, currency = ?, fiscal_year_start_month = ?, keep_originals = ?, version = version + 1
			WHERE id = ? AND version = ?`, d.Name, d.Currency, d.FiscalYearStartMonth, d.KeepOriginals, scope.SpaceID(), version)
		if err := expectOne(res, err, space.ErrConflict); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM space_model WHERE space_id = ?", scope.SpaceID()); err != nil {
			return err
		}
		return setModel(ctx, tx, scope.SpaceID(), d)
	})
}

func (s *Store) AddMember(ctx context.Context, scope space.Scope, personID string, role space.Role) error {
	return s.record(ctx, event{person: scope.PersonID(), agent: scope.AgentID(), action: "space.member_added", space: scope.SpaceID(), subject: personID}, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `INSERT INTO membership (space_id, person_id, role, created_at)
			SELECT s.id, p.id, ?, ? FROM space s, person p WHERE s.id = ? AND s.kind = 'shared' AND p.id = ?
			ON CONFLICT DO NOTHING`, role, stamp(time.Now()), scope.SpaceID(), personID)
		return expectOne(res, err, space.ErrMember)
	})
}

func (s *Store) ChangeRole(ctx context.Context, scope space.Scope, personID string, role space.Role) error {
	return s.record(ctx, event{person: scope.PersonID(), agent: scope.AgentID(), action: "space.role_changed", space: scope.SpaceID(), subject: personID}, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE membership SET role = ? WHERE space_id = ? AND person_id = ?
			AND (role <> 'owner' OR ? = 'owner' OR (SELECT count(*) FROM membership WHERE space_id = ? AND role = 'owner') > 1)`,
			role, scope.SpaceID(), personID, role, scope.SpaceID())
		return expectOne(res, err, space.ErrMember)
	})
}

// expectOne returns otherwise if a statement changed no row.
func expectOne(res sql.Result, err, otherwise error) error {
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n != 1 {
		return otherwise
	}
	return nil
}

func noSpace(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return space.ErrNotFound
	}
	return err
}

func (s *Store) AuditModel(ctx context.Context, scope space.Scope, transactionID, outcome string) error {
	return s.record(ctx, event{person: scope.PersonID(), action: "model.asked", outcome: outcome, space: scope.SpaceID(), subject: transactionID},
		func(*sql.Tx) error { return nil })
}

// setModel stores the language model of a space, if it has one.
func setModel(ctx context.Context, tx *sql.Tx, spaceID string, d space.Details) error {
	if d.ModelAddress == "" {
		return nil
	}
	_, err := tx.ExecContext(ctx, "INSERT INTO space_model (space_id, address, name) VALUES (?, ?, ?)", spaceID, d.ModelAddress, d.ModelName)
	return err
}
