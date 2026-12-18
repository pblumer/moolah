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

const selectAccount = `SELECT id, kind, type, coalesce(currency, ''), name, institution, reference,
	coalesce(parent_id, ''), closed, version FROM account WHERE space_id = ?`

func scanAccount(scan func(...any) error) (a ledger.Account, err error) {
	err = scan(&a.ID, &a.Kind, &a.Type, &a.Currency, &a.Name, &a.Institution, &a.Reference, &a.ParentID, &a.Closed, &a.Version)
	if errors.Is(err, sql.ErrNoRows) {
		err = ledger.ErrAccount
	}
	return a, err
}

func (s *Store) Accounts(ctx context.Context, scope space.Scope) ([]ledger.Account, error) {
	rows, err := s.db.QueryContext(ctx, selectAccount+" ORDER BY created_at, id", scope.SpaceID())
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []ledger.Account{}
	for rows.Next() {
		a, err := scanAccount(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) Account(ctx context.Context, scope space.Scope, id string) (ledger.Account, error) {
	return scanAccount(s.db.QueryRowContext(ctx, selectAccount+" AND id = ?", scope.SpaceID(), id).Scan)
}

func (s *Store) CreateAccount(ctx context.Context, scope space.Scope, op ledger.Operation, a ledger.Account, opening *ledger.OpeningEntry) (string, error) {
	return s.once(ctx, scope, op, "account.created", a.ID, func(tx *sql.Tx) error {
		if a.ParentID != "" {
			parent, err := scanAccount(tx.QueryRowContext(ctx, selectAccount+" AND id = ?", scope.SpaceID(), a.ParentID).Scan)
			if err != nil {
				return err
			}
			if parent.Kind != ledger.Category || parent.Type != a.Type || parent.ParentID != "" {
				return ledger.ErrParent
			}
			if parent.Closed {
				return ledger.ErrClosed
			}
		}
		if err := insertAccount(ctx, tx, scope.SpaceID(), a); err != nil || opening == nil {
			return err
		}
		return insertOpening(ctx, tx, scope, a.ID, *opening)
	})
}

func insertAccount(ctx context.Context, tx *sql.Tx, spaceID string, a ledger.Account) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO account
		(id, space_id, kind, type, currency, name, institution, reference, parent_id, created_at)
		VALUES (?, ?, ?, ?, nullif(?, ''), ?, ?, ?, nullif(?, ''), ?)`,
		a.ID, spaceID, a.Kind, a.Type, a.Currency, a.Name, a.Institution, a.Reference, a.ParentID, now())
	return err
}

func insertOpening(ctx context.Context, tx *sql.Tx, scope space.Scope, accountID string, o ledger.OpeningEntry) error {
	var equity string
	err := tx.QueryRowContext(ctx, "SELECT id FROM account WHERE space_id = ? AND kind = 'opening'", scope.SpaceID()).Scan(&equity)
	if errors.Is(err, sql.ErrNoRows) {
		equity = uuid.NewV7().String()
		err = insertAccount(ctx, tx, scope.SpaceID(), ledger.Account{ID: equity, Kind: ledger.Opening, Type: ledger.Equity})
	}
	if err != nil {
		return err
	}
	if err := insertEntry(ctx, tx, scope, ledger.Entry{
		ID: o.EntryID, CreatedBy: scope.PersonID(), CreatedAt: o.At,
		Draft: ledger.Draft{Date: o.Date, Postings: []ledger.Posting{
			{AccountID: accountID, Amount: o.Amount}, {AccountID: equity, Amount: o.Amount.Neg()}}},
	}); err != nil {
		return err
	}
	return insertEvent(ctx, tx, event{person: scope.PersonID(), action: "entry.posted", space: scope.SpaceID(), subject: o.EntryID})
}

func (s *Store) AddCategories(ctx context.Context, scope space.Scope, categories []ledger.Account) error {
	return s.record(ctx, event{person: scope.PersonID(), action: "category.starter_added", space: scope.SpaceID()}, func(tx *sql.Tx) error {
		return insertCategories(ctx, tx, scope.SpaceID(), categories)
	})
}

// insertCategories skips names that exist at the top level.
func insertCategories(ctx context.Context, tx *sql.Tx, spaceID string, categories []ledger.Account) error {
	at := stamp(time.Now())
	for _, c := range categories {
		if _, err := tx.ExecContext(ctx, `INSERT INTO account (id, space_id, kind, type, name, created_at)
			SELECT ?, ?, 'category', ?, ?, ? WHERE NOT EXISTS (SELECT 1 FROM account
				WHERE space_id = ? AND kind = 'category' AND type = ? AND name = ? AND parent_id IS NULL)`,
			c.ID, spaceID, c.Type, c.Name, at, spaceID, c.Type, c.Name); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) UpdateAccount(ctx context.Context, scope space.Scope, id string, version int64, d ledger.Details) error {
	return s.record(ctx, event{person: scope.PersonID(), action: "account.changed", space: scope.SpaceID(), subject: id}, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE account SET name = ?, institution = ?, reference = ?, version = version + 1
			WHERE space_id = ? AND id = ? AND version = ? AND kind <> 'opening'`,
			d.Name, d.Institution, d.Reference, scope.SpaceID(), id, version)
		return expectOne(res, err, ledger.ErrConflict)
	})
}

func (s *Store) SetClosed(ctx context.Context, scope space.Scope, id string, version int64, closed, mustBeEmpty bool) error {
	action := "account.reopened"
	if closed {
		action = "account.closed"
	}
	return s.record(ctx, event{person: scope.PersonID(), action: action, space: scope.SpaceID(), subject: id}, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE account SET closed = ?, version = version + 1
			WHERE space_id = ? AND id = ? AND version = ? AND kind <> 'opening'`, closed, scope.SpaceID(), id, version)
		if err := expectOne(res, err, ledger.ErrConflict); err != nil {
			return err
		}
		if mustBeEmpty {
			var open bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM posting WHERE space_id = ? AND account_id = ?
				GROUP BY currency, scale HAVING sum(minor) <> 0)`, scope.SpaceID(), id).Scan(&open); err != nil {
				return err
			}
			if open {
				return ledger.ErrNotEmpty
			}
		}
		related := "id = (SELECT parent_id FROM account WHERE id = ?)"
		if closed {
			related = "parent_id = ?"
		}
		_, err = tx.ExecContext(ctx, "UPDATE account SET closed = ?, version = version + 1 WHERE closed <> ? AND "+related, closed, closed, id)
		return err
	})
}
