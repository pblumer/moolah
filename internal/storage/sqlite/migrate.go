package sqlite

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strconv"
	"strings"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

// ErrNewerSchema protects data written by a later version of the program.
var ErrNewerSchema = errors.New("the data was written by a newer version of this program")

type migration struct {
	version             int
	name, sql, checksum string
}

// loadMigrations reads files named 0001_name.sql, numbered without gaps.
func loadMigrations(files fs.FS) ([]migration, error) {
	names, err := fs.Glob(files, "migrations/*.sql") // sorted by name
	if err != nil {
		return nil, err
	}
	var out []migration
	for i, file := range names {
		number, name, ok := strings.Cut(strings.TrimSuffix(path.Base(file), ".sql"), "_")
		version, err := strconv.Atoi(number)
		if !ok || err != nil || len(number) != 4 || version != i+1 {
			return nil, fmt.Errorf("unexpected migration file %s", file)
		}
		data, err := fs.ReadFile(files, file)
		if err != nil {
			return nil, err
		}
		// Line endings must not change the checksum.
		text := strings.ReplaceAll(string(data), "\r\n", "\n")
		sum := sha256.Sum256([]byte(text))
		out = append(out, migration{version, name, text, hex.EncodeToString(sum[:])})
	}
	return out, nil
}

// Migrate brings the schema to the current version, one transaction per step.
// If existing data will be changed, beforeChange runs first; its failure stops
// the migration.
func (s *Store) Migrate(ctx context.Context, beforeChange func() error) error {
	migrations, err := loadMigrations(migrationFiles)
	if err != nil {
		return err
	}
	return s.migrate(ctx, migrations, beforeChange)
}

func (s *Store) migrate(ctx context.Context, migrations []migration, beforeChange func() error) error {
	applied, err := s.applied(ctx)
	if err != nil {
		return err
	}
	if len(applied) > len(migrations) {
		return ErrNewerSchema
	}
	for i, checksum := range applied {
		if checksum != migrations[i].checksum {
			return fmt.Errorf("migration %d differs from the one that was applied", migrations[i].version)
		}
	}
	pending := migrations[len(applied):]
	if len(pending) == 0 {
		return nil
	}
	if len(applied) > 0 && beforeChange != nil {
		if err := beforeChange(); err != nil {
			return fmt.Errorf("back up before migration: %w", err)
		}
	}

	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	// Rebuilding a referenced table requires this, and it has no effect inside
	// a transaction. Each step checks the references itself.
	if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys=OFF"); err != nil {
		return err
	}
	for _, m := range pending {
		if err := apply(ctx, conn, m); err != nil {
			err = fmt.Errorf("migration %d (%s): %w", m.version, m.name, err)
			_, reset := conn.ExecContext(context.WithoutCancel(ctx), "PRAGMA foreign_keys=ON")
			return errors.Join(err, reset)
		}
	}
	_, err = conn.ExecContext(ctx, "PRAGMA foreign_keys=ON")
	return err
}

// SchemaVersion returns how many migrations the data has.
func (s *Store) SchemaVersion(ctx context.Context) (int, error) {
	applied, err := s.applied(ctx)
	return len(applied), err
}

// applied returns the recorded checksums in order.
func (s *Store) applied(ctx context.Context) ([]string, error) {
	if _, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migration (
		version INTEGER PRIMARY KEY, name TEXT NOT NULL, checksum TEXT NOT NULL, applied_at TEXT NOT NULL) STRICT`); err != nil {
		return nil, fmt.Errorf("read schema version: %w", err)
	}
	rows, err := s.db.QueryContext(ctx, "SELECT version, checksum FROM schema_migration ORDER BY version")
	if err != nil {
		return nil, fmt.Errorf("read schema version: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var version int
		var checksum string
		if err := rows.Scan(&version, &checksum); err != nil {
			return nil, err
		}
		if version != len(out)+1 {
			return nil, errors.New("the migration history has a gap")
		}
		out = append(out, checksum)
	}
	return out, rows.Err()
}

func apply(ctx context.Context, conn *sql.Conn, m migration) error {
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, m.sql); err != nil {
		return err
	}
	var broken int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM pragma_foreign_key_check").Scan(&broken); err != nil {
		return err
	}
	if broken > 0 {
		return fmt.Errorf("%d broken references", broken)
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO schema_migration VALUES (?, ?, ?, ?)",
		m.version, m.name, m.checksum, now()); err != nil {
		return err
	}
	return tx.Commit()
}
