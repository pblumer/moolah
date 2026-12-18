// Package spike compares two CGO-free SQLite drivers with encryption at rest.
// It is evidence for ADR-0007, not production code.
package spike

import (
	"context"
	"database/sql"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"testing"

	sqlite3 "github.com/ncruces/go-sqlite3"
	"github.com/ncruces/go-sqlite3/driver"
	_ "github.com/ncruces/go-sqlite3/vfs/adiantum"
	_ "modernc.org/sqlite"
	"modernc.org/sqlite/vfs/xts"
)

type engine struct {
	name, journal string
	encrypted     bool
	// open returns a pool; key is ignored by the plain control.
	open func(path string, key []byte) (*sql.DB, func(), error)
	// snapshotTarget is the URI for an encrypted VACUUM INTO from db.
	snapshotTarget func(db *sql.DB, path string, key []byte) (string, error)
}

func uri(path string) string { return "file:" + filepath.ToSlash(path) }

func openNcruces(path string, key []byte) (*sql.DB, func(), error) {
	dsn, encrypted := uri(path), key != nil
	if encrypted {
		dsn += "?vfs=adiantum"
	}
	db, err := driver.Open(dsn, func(c *sqlite3.Conn) error {
		if encrypted { // set on the connection, so the key is not part of the DSN
			if err := c.Exec("PRAGMA hexkey='" + hex.EncodeToString(key) + "'"); err != nil {
				return err
			}
		}
		return c.Exec("PRAGMA busy_timeout=5000; PRAGMA foreign_keys=ON; PRAGMA synchronous=FULL; PRAGMA journal_mode=WAL")
	})
	if err != nil {
		return nil, nil, err
	}
	return db, func() { _ = db.Close() }, nil
}

func openModernc(path string, key []byte) (*sql.DB, func(), error) {
	name, closer, err := xts.Register("", key)
	if err != nil {
		return nil, nil, err
	}
	db, err := sql.Open("sqlite", uri(path)+"?vfs="+name+
		"&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=synchronous(FULL)&_txlock=immediate")
	if err != nil {
		return nil, nil, err
	}
	return db, func() { _ = db.Close(); _ = closer.Close() }, nil
}

var engines = []engine{
	{
		name: "ncruces-adiantum", journal: "wal", encrypted: true, open: openNcruces,
		snapshotTarget: func(_ *sql.DB, path string, key []byte) (string, error) {
			return uri(path) + "?vfs=adiantum&hexkey=" + hex.EncodeToString(key), nil
		},
	},
	{
		name: "modernc-xts", journal: "delete", encrypted: true, open: openModernc,
		// The copy goes through the encrypting VFS of the source connection.
		snapshotTarget: func(_ *sql.DB, path string, _ []byte) (string, error) { return uri(path), nil },
	},
}

// plain is the positive control for the plaintext search.
var plain = engine{
	name: "plain-control", journal: "wal",
	open: func(path string, _ []byte) (*sql.DB, func(), error) { return openNcruces(path, nil) },
}

func engineByName(name string) engine {
	for _, e := range append(engines, plain) {
		if e.name == name {
			return e
		}
	}
	panic("unknown engine " + name)
}

var testKey = []byte("0123456789abcdef0123456789abcdef")

const marker = "SYNTHETIC-MERCHANT-MARKER"

const schema = `
CREATE TABLE entry(id INTEGER PRIMARY KEY, memo TEXT NOT NULL);
CREATE TABLE posting(entry_id INTEGER NOT NULL REFERENCES entry(id), amount INTEGER NOT NULL);
PRAGMA user_version=1;`

// post writes one balanced entry with two postings in one transaction.
func post(ctx context.Context, db *sql.DB, amount int) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.Exec("INSERT INTO entry(memo) VALUES (?)", fmt.Sprintf("%s-%d", marker, amount))
	if err != nil {
		return err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return err
	}
	for _, a := range []int{amount, -amount} {
		if _, err := tx.Exec("INSERT INTO posting VALUES (?, ?)", id, a); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// verify checks file integrity and the ledger invariant; it returns the entry count.
func verify(t *testing.T, db *sql.DB) int {
	t.Helper()
	var ok string
	if err := db.QueryRow("PRAGMA integrity_check").Scan(&ok); err != nil || ok != "ok" {
		t.Fatalf("integrity: %q %v", ok, err)
	}
	var entries, broken int
	if err := db.QueryRow("SELECT count(*) FROM entry").Scan(&entries); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT count(*) FROM (SELECT e.id FROM entry e LEFT JOIN posting p ON p.entry_id=e.id
		GROUP BY e.id HAVING count(p.amount)<>2 OR sum(p.amount)<>0)`).Scan(&broken); err != nil {
		t.Fatal(err)
	}
	if broken != 0 {
		t.Fatalf("%d entries are incomplete or unbalanced", broken)
	}
	return entries
}

func create(t *testing.T, e engine, path string) (*sql.DB, func()) {
	t.Helper()
	db, done, err := e.open(path, testKey)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(schema); err != nil {
		done()
		t.Fatal(err)
	}
	return db, done
}

func reopen(t *testing.T, e engine, path string) (*sql.DB, func()) {
	t.Helper()
	db, done, err := e.open(path, testKey)
	if err != nil {
		t.Fatal(err)
	}
	return db, done
}
