package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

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
	// Nobody gets the file without a trace.
	if err := s.record(ctx, event{person: scope.PersonID(), agent: scope.AgentID(), action: "import.original_downloaded", space: scope.SpaceID(), subject: importID},
		func(*sql.Tx) error { return nil }); err != nil {
		return nil, "", err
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

// lastBooking selects when and in which time zone the file of an import i was
// booked last. There is none as long as a draft still belongs to the file.
const lastBooking = `(SELECT b.booked_at || ' ' || p.time_zone FROM statement_import b JOIN person p ON p.id = b.booked_by
	WHERE b.space_id = i.space_id AND b.fingerprint = i.fingerprint AND NOT EXISTS (SELECT 1 FROM statement_import d
		WHERE d.space_id = i.space_id AND d.fingerprint = i.fingerprint AND d.state = 'draft')
	ORDER BY b.booked_at DESC, b.id DESC LIMIT 1)`

// keptUntil reads what lastBooking selects.
func keptUntil(booking string, months int) (until ledger.Date, zone string, err error) {
	if booking == "" || months == 0 {
		return "", "", nil
	}
	at, zone, _ := strings.Cut(booking, " ")
	booked, err := time.Parse(timeFormat, at)
	if err != nil {
		return "", "", err
	}
	return ledger.KeptUntil(booked, zone, months), zone, nil
}

func (s *Store) DeleteExpired(ctx context.Context, now time.Time) error {
	if due, err := expired(ctx, s.db, now); err != nil || len(due) == 0 {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// This changes nothing, but it makes other changes wait, so that nobody
	// books a draft or changes the setting in between.
	if _, err := tx.ExecContext(ctx, "UPDATE space SET keep_months = keep_months WHERE keep_months > 0"); err != nil {
		return err
	}
	due, err := expired(ctx, tx, now)
	if err != nil {
		return err
	}
	for _, one := range due {
		res, err := tx.ExecContext(ctx, "DELETE FROM original WHERE space_id = ? AND fingerprint = ?", one.space, one.fingerprint)
		if err := expectOne(res, err, ledger.ErrNoOriginal); err != nil {
			return err
		}
		if err := insertEvent(ctx, tx, event{action: "import.original_expired", space: one.space, subject: one.importID}); err != nil {
			return err
		}
	}
	return tx.Commit()
}

type expiredFile struct {
	space, importID string
	fingerprint     []byte
}

// expired returns the files of all spaces whose time is over, each with the
// last import that was made from it.
func expired(ctx context.Context, q querier, now time.Time) (out []expiredFile, err error) {
	rows, err := q.QueryContext(ctx, `SELECT o.space_id, o.fingerprint, i.id, s.keep_months, coalesce(`+lastBooking+`, '')
		FROM space s JOIN original o ON o.space_id = s.id JOIN statement_import i ON i.id = (SELECT id FROM statement_import
			WHERE space_id = o.space_id AND fingerprint = o.fingerprint AND state <> 'draft' ORDER BY booked_at DESC, id DESC LIMIT 1)
		WHERE s.keep_months > 0`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var one expiredFile
		var months int
		var booking string
		if err := rows.Scan(&one.space, &one.fingerprint, &one.importID, &months, &booking); err != nil {
			return nil, err
		}
		until, zone, err := keptUntil(booking, months)
		if err != nil {
			return nil, err
		}
		if ledger.KeptTooLong(until, zone, now) {
			out = append(out, one)
		}
	}
	return out, rows.Err()
}
