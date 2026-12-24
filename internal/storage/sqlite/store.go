// Package sqlite stores data in one encrypted SQLite file.
package sqlite

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
	"uuid"

	sqlite3 "github.com/ncruces/go-sqlite3"
	"github.com/ncruces/go-sqlite3/driver"
	_ "github.com/ncruces/go-sqlite3/vfs/adiantum" // registers the encrypting file system

	"github.com/pblumer/moolah/internal/vault"
)

var (
	// ErrWrongKey also covers files that are not an encrypted database at all.
	ErrWrongKey = errors.New("the database cannot be read with this key")
	// ErrDamaged means that the file has lost its structure.
	ErrDamaged = errors.New("the database is damaged")
	ErrFull    = errors.New("the disk is full")
)

// Store is an open database.
type Store struct {
	db *sql.DB
}

// Create makes a new database with the current schema.
func Create(ctx context.Context, path string, key vault.DatabaseKey) (*Store, error) {
	return create(ctx, path, key, true)
}

// create leaves out waiting for the disk after each commit unless durable.
// Only tests of volume or quality do that, to run in a reasonable time on
// Windows, where this wait is slow; a commit can then be lost when the power
// fails, which no such test checks.
func create(ctx context.Context, path string, key vault.DatabaseKey, durable bool) (*Store, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	s, err := open(ctx, path, key, durable)
	if err != nil {
		return nil, err
	}
	if err := s.Migrate(ctx, nil); err != nil {
		return nil, errors.Join(err, s.Close())
	}
	return s, nil
}

// Open opens an existing database. It does not change the schema.
func Open(ctx context.Context, path string, key vault.DatabaseKey) (*Store, error) {
	return open(ctx, path, key, true)
}

// OpenToRead opens an existing database that no statement can change.
func OpenToRead(ctx context.Context, path string, key vault.DatabaseKey) (*Store, error) {
	return openWith(ctx, path, key, "PRAGMA query_only=ON;")
}

func open(ctx context.Context, path string, key vault.DatabaseKey, durable bool) (*Store, error) {
	if durable {
		return openWith(ctx, path, key, "PRAGMA synchronous=FULL;")
	}
	return openWith(ctx, path, key, "PRAGMA synchronous=OFF;")
}

func openWith(ctx context.Context, path string, key vault.DatabaseKey, pragma string) (*Store, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	db, err := driver.Open(fileURI(path, nil), func(c *sqlite3.Conn) error {
		// Set here, so that the key is not part of the data source name.
		if err := c.Exec("PRAGMA hexkey='" + hex.EncodeToString(key[:]) + "'"); err != nil {
			return ErrWrongKey
		}
		// Every statement with triggers keeps a journal of its own. In memory it
		// needs no file, which would have to be encrypted.
		// Booking a large import can block other changes for some seconds.
		return c.Exec(`PRAGMA busy_timeout=60000;
			PRAGMA trusted_schema=OFF;
			PRAGMA foreign_keys=ON;
			PRAGMA journal_mode=WAL;
			PRAGMA temp_store=MEMORY;` + pragma)
	})
	if err != nil {
		return nil, openError(err)
	}
	db.SetMaxOpenConns(8)
	var n int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema").Scan(&n); err != nil {
		return nil, errors.Join(openError(err), db.Close())
	}
	return &Store{db: db}, nil
}

func openError(err error) error {
	if errors.Is(err, sqlite3.NOTADB) {
		return ErrWrongKey
	}
	return fmt.Errorf("open database: %w", err)
}

// Close releases the file.
func (s *Store) Close() error { return s.db.Close() }

// Check verifies the structure of the whole database.
func (s *Store) Check(ctx context.Context) error {
	var result string
	if err := s.db.QueryRowContext(ctx, "PRAGMA integrity_check(1)").Scan(&result); err != nil {
		return fmt.Errorf("check database: %w", err)
	}
	if result != "ok" {
		return ErrDamaged
	}
	return nil
}

// CopyTo writes a consistent copy under another key to a new file. Other
// connections may keep writing.
func (s *Store) CopyTo(ctx context.Context, path string, key vault.DatabaseKey) error {
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%s already exists", path)
	}
	hexKey := hex.EncodeToString(key[:])
	target := fileURI(path, url.Values{"vfs": {"adiantum"}, "hexkey": {hexKey}})
	if _, err := s.db.ExecContext(ctx, "VACUUM INTO ?", target); err != nil {
		if errors.Is(err, sqlite3.FULL) {
			return fmt.Errorf("copy database: %w", ErrFull)
		}
		// SQLite may quote the target, which contains the key.
		return fmt.Errorf("copy database: %s", strings.ReplaceAll(err.Error(), hexKey, "[redacted]"))
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}

// fileURI escapes characters that have a meaning in SQLite file names.
func fileURI(path string, query url.Values) string {
	if query == nil {
		query = url.Values{"vfs": {"adiantum"}}
	}
	p := filepath.ToSlash(path)
	if strings.HasPrefix(p, "//") {
		p = "//" + p // otherwise a network share would be read as a URI host
	}
	return "file:" + (&url.URL{Path: p}).EscapedPath() + "?" + query.Encode()
}

// SetInstanceID records the identity of a new instance.
func (s *Store) SetInstanceID(ctx context.Context, id uuid.UUID) error {
	_, err := s.db.ExecContext(ctx, "INSERT INTO instance VALUES (1, ?, ?)", id.String(), now())
	return err
}

// InstanceID returns the identity of the instance.
func (s *Store) InstanceID(ctx context.Context) (string, error) {
	var id string
	err := s.db.QueryRowContext(ctx, "SELECT id FROM instance").Scan(&id)
	return id, err
}

// AuditSystem records an action of the program itself.
func (s *Store) AuditSystem(ctx context.Context, action string) error {
	return s.change(ctx, "", action, "success", func(*sql.Tx) error { return nil })
}

func now() string { return stamp(time.Now()) }
