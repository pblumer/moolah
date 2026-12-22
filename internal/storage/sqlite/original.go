package sqlite

import (
	"context"
	"database/sql"
	"errors"

	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/space"
)

// keepOriginal stores the file of a new import if the space wants that.
func keepOriginal(ctx context.Context, tx *sql.Tx, scope space.Scope, im ledger.Import, file []byte) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO original (space_id, fingerprint, size, content)
		SELECT id, ?, ?, ? FROM space WHERE id = ? AND keep_originals = 1 ON CONFLICT DO NOTHING`,
		im.Fingerprint[:], len(file), file, scope.SpaceID())
	return err
}

func (s *Store) Original(ctx context.Context, scope space.Scope, importID string) (content []byte, format string, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT i.format, o.content FROM statement_import i
		LEFT JOIN original o ON o.space_id = i.space_id AND o.fingerprint = i.fingerprint
		WHERE i.space_id = ? AND i.id = ?`, scope.SpaceID(), importID).Scan(&format, &content)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil, "", ledger.ErrImport
	case err != nil:
		return nil, "", err
	case content == nil:
		return nil, "", ledger.ErrNoOriginal
	}
	return content, format, nil
}

func (s *Store) DeleteOriginal(ctx context.Context, scope space.Scope, importID string) error {
	return s.record(ctx, event{person: scope.PersonID(), agent: scope.AgentID(), action: "import.original_deleted", space: scope.SpaceID(), subject: importID}, func(tx *sql.Tx) error {
		var fingerprint []byte
		err := tx.QueryRowContext(ctx, "SELECT fingerprint FROM statement_import WHERE space_id = ? AND id = ?", scope.SpaceID(), importID).Scan(&fingerprint)
		if errors.Is(err, sql.ErrNoRows) {
			return ledger.ErrImport
		}
		if err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, "DELETE FROM original WHERE space_id = ? AND fingerprint = ?", scope.SpaceID(), fingerprint)
		return expectOne(res, err, ledger.ErrNoOriginal)
	})
}

func (s *Store) DeleteOriginals(ctx context.Context, scope space.Scope) error {
	return s.record(ctx, event{person: scope.PersonID(), agent: scope.AgentID(), action: "space.originals_deleted", space: scope.SpaceID()}, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "DELETE FROM original WHERE space_id = ?", scope.SpaceID())
		return err
	})
}
