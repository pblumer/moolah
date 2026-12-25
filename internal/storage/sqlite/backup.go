package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/pblumer/moolah/internal/backup"
)

var _ backup.Store = (*Store)(nil)

func (s *Store) BackupsFor(ctx context.Context, person string) (*backup.Record, error) {
	if err := isAdministrator(ctx, s.db, person); err != nil {
		return nil, err
	}
	return s.Backups(ctx)
}

func (s *Store) Backups(ctx context.Context) (*backup.Record, error) {
	var r backup.Record
	var succeeded, failed string
	err := s.db.QueryRowContext(ctx, `SELECT folder, days, keep, coalesce(succeeded_at, ''), coalesce(failed_at, ''), coalesce(failure, '')
		FROM backup_plan`).Scan(&r.Folder, &r.Days, &r.Keep, &succeeded, &failed, &r.Failure)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := parseTimes(timeText{succeeded, &r.Succeeded}, timeText{failed, &r.Failed}); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT folder, name, started_at, coalesce(made_at, ''), coalesce(size, 0)
		FROM backup_file ORDER BY started_at, name`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var f backup.File
		var started, made string
		if err := rows.Scan(&f.Folder, &f.Name, &started, &made, &f.Size); err != nil {
			return nil, err
		}
		if err := parseTimes(timeText{started, &f.Started}, timeText{made, &f.Made}); err != nil {
			return nil, err
		}
		r.Files = append(r.Files, f)
	}
	return &r, rows.Err()
}

// SaveBackupPlan starts afresh with another folder: what counts is when the
// last backup got there.
func (s *Store) SaveBackupPlan(ctx context.Context, person string, p backup.Plan) error {
	return s.asAdministrator(ctx, person, "backup.plan_changed", "", func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO backup_plan (singleton, folder, days, keep) VALUES (1, ?, ?, ?)
			ON CONFLICT (singleton) DO UPDATE SET folder = excluded.folder, days = excluded.days, keep = excluded.keep,
				failed_at = NULL, failure = NULL, succeeded_at = CASE WHEN folder = excluded.folder THEN succeeded_at END`,
			p.Folder, p.Days, p.Keep)
		return err
	})
}

func (s *Store) StartBackup(ctx context.Context, f backup.File) error {
	_, err := s.db.ExecContext(ctx, "INSERT INTO backup_file (folder, name, started_at) VALUES (?, ?, ?)", f.Folder, f.Name, stamp(f.Started))
	return err
}

// FinishBackup records a verified file. The administrator was checked when the
// person asked for it.
func (s *Store) FinishBackup(ctx context.Context, person string, f backup.File) error {
	return s.change(ctx, person, "backup.made", "success", func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, "UPDATE backup_file SET made_at = ?, size = ? WHERE folder = ? AND name = ?",
			stamp(f.Made), f.Size, f.Folder, f.Name)
		if err := expectOne(res, err, sql.ErrNoRows); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "UPDATE backup_plan SET succeeded_at = ?, failed_at = NULL, failure = NULL WHERE folder = ?",
			stamp(f.Made), f.Folder)
		return err
	})
}

// FailBackup keeps since when backups fail for the same reason. The audit
// trail gets one event for this, and one whenever a person asked.
func (s *Store) FailBackup(ctx context.Context, person string, at time.Time, why backup.Reason) error {
	r, err := s.Backups(ctx)
	if err != nil || r == nil || person == "" && r.Failure == why {
		return err
	}
	return s.change(ctx, person, "backup.made", "failure", func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE backup_plan SET failed_at = ?2, failure = ?1 WHERE failure IS NOT ?1", why, stamp(at))
		return err
	})
}

func (s *Store) ForgetBackup(ctx context.Context, f backup.File) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM backup_file WHERE folder = ? AND name = ?", f.Folder, f.Name)
	return err
}

// MarkRestored is the last step of restoring a backup. The files in the folder
// for backups belong to the instance that wrote them, which may still run, so
// the restored one forgets them and makes none until somebody chooses a folder.
// Everybody signs in again: a session in the backup may have been ended since,
// for example that of a lost device.
func (s *Store) MarkRestored(ctx context.Context) error {
	return s.change(ctx, "", "instance.restored", "success", func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "DELETE FROM backup_file; DELETE FROM backup_plan; DELETE FROM session")
		return err
	})
}
