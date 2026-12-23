package sqlite

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"uuid"

	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/vault"
)

func newStore(t *testing.T) (*Store, string, vault.DatabaseKey) {
	t.Helper()
	return makeStore(t, true)
}

// newVolumeStore is for tests of volume or quality: it does not wait for the
// disk after each commit, which takes minutes on Windows. Tests of
// durability, crashes and reopening use newStore.
func newVolumeStore(t *testing.T) *Store {
	t.Helper()
	s, _, _ := makeStore(t, false)
	return s
}

func makeStore(t *testing.T, durable bool) (*Store, string, vault.DatabaseKey) {
	t.Helper()
	// The name checks that special characters are escaped.
	path := filepath.Join(t.TempDir(), "a #1%20ü&x.db")
	key := vault.NewDatabaseKey()
	s, err := create(t.Context(), path, key, durable)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, path, key
}

func TestCreateReopen(t *testing.T) {
	t.Parallel()
	s, path, key := newStore(t)
	id := uuid.New()
	if err := s.SetInstanceID(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	if err := s.SetInstanceID(t.Context(), uuid.New()); err == nil {
		t.Error("second instance row accepted")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := Create(t.Context(), path, key); !errors.Is(err, os.ErrExist) {
		t.Errorf("create over an existing file: %v", err)
	}
	if _, err := Open(t.Context(), path, vault.NewDatabaseKey()); !errors.Is(err, ErrWrongKey) {
		t.Errorf("wrong key: %v", err)
	}
	if _, err := Open(t.Context(), path+".missing", key); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing file: %v", err)
	}
	s, err := Open(t.Context(), path, key)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if got, err := s.InstanceID(t.Context()); err != nil || got != id.String() {
		t.Fatalf("id %q %v", got, err)
	}
	if err := s.Check(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestFileURI(t *testing.T) {
	t.Parallel()
	for path, want := range map[string]string{
		"/a b/c#?%.db":        "file:/a%20b/c%23%3F%25.db?vfs=adiantum",
		"C:/Users/a/data.db":  "file:C:/Users/a/data.db?vfs=adiantum",
		"//server/share/a.db": "file:////server/share/a.db?vfs=adiantum",
	} {
		if got := fileURI(path, nil); got != want {
			t.Errorf("%s: got %s, want %s", path, got, want)
		}
	}
}

func TestNoPlaintext(t *testing.T) {
	t.Parallel()
	s, path, _ := newStore(t)
	const marker = "synthetic.marker"
	for range 50 {
		if err := s.AuditSystem(t.Context(), marker); err != nil {
			t.Fatal(err)
		}
	}
	files, _ := filepath.Glob(filepath.Join(filepath.Dir(path), "*"))
	if len(files) < 2 {
		t.Fatalf("expected database and WAL, got %v", files)
	}
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Logf("skipped %s: %v", filepath.Base(f), err) // locked on Windows
			continue
		}
		if bytes.Contains(data, []byte(marker)) || bytes.Contains(data, []byte("CREATE TABLE")) {
			t.Errorf("plaintext in %s", f)
		}
	}
}

func TestAuditIsAppendOnly(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	if err := s.AuditSystem(t.Context(), "test"); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"UPDATE audit_event SET action='x'", "DELETE FROM audit_event"} {
		if _, err := s.db.Exec(q); err == nil {
			t.Errorf("%s succeeded", q)
		}
	}
}

func TestCopyTo(t *testing.T) {
	t.Parallel()
	s, path, key := newStore(t)
	if err := s.SetInstanceID(t.Context(), uuid.New()); err != nil {
		t.Fatal(err)
	}
	other := vault.NewDatabaseKey()
	target := path + ".copy"
	if err := s.CopyTo(t.Context(), target, other); err != nil {
		t.Fatal(err)
	}
	if err := s.CopyTo(t.Context(), target, other); err == nil {
		t.Error("existing file overwritten")
	}
	if _, err := Open(t.Context(), target, key); !errors.Is(err, ErrWrongKey) {
		t.Errorf("copy opens with the original key: %v", err)
	}
	c, err := Open(t.Context(), target, other)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	want, _ := s.InstanceID(t.Context())
	if got, err := c.InstanceID(t.Context()); err != nil || got != want {
		t.Fatalf("%q %v", got, err)
	}
	err = s.CopyTo(t.Context(), filepath.Join(path, "impossible"), other)
	if err == nil || strings.Contains(err.Error(), "hexkey=") && !strings.Contains(err.Error(), "[redacted]") {
		t.Errorf("error may reveal the key: %v", err)
	}
}

func TestMigrate(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	base, err := loadMigrations(migrationFiles)
	if err != nil {
		t.Fatal(err)
	}
	next := func(sql string) []migration {
		return append(base[:len(base):len(base)], migration{len(base) + 1, "next", sql, "checksum"})
	}
	count := func(table string) (n int) {
		_ = s.db.QueryRow("SELECT count(*) FROM sqlite_schema WHERE name=?", table).Scan(&n)
		return n
	}
	calls := 0
	before := func() error { calls++; return nil }

	if err := s.migrate(t.Context(), base, before); err != nil || calls != 0 {
		t.Fatalf("nothing pending: %v, %d backups", err, calls)
	}
	if err := s.migrate(t.Context(), next("CREATE TABLE a(x)"), func() error { return errors.New("disk full") }); err == nil || count("a") != 0 {
		t.Fatalf("migrated without a backup: %v", err)
	}
	if err := s.migrate(t.Context(), next("CREATE TABLE a(x); SELECT broken"), before); err == nil || count("a") != 0 {
		t.Fatalf("failed step left traces: %v", err)
	}
	if err := s.migrate(t.Context(), next(`CREATE TABLE a(x INTEGER PRIMARY KEY);
		CREATE TABLE b(y REFERENCES a(x)); INSERT INTO b VALUES (1)`), before); err == nil || count("a") != 0 {
		t.Fatalf("broken reference accepted: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := s.migrate(ctx, next("CREATE TABLE a(x)"), before); err == nil || count("a") != 0 {
		t.Fatalf("cancelled: %v", err)
	}
	calls = 0
	if err := s.migrate(t.Context(), next("CREATE TABLE a(x)"), before); err != nil || calls != 1 || count("a") != 1 {
		t.Fatalf("%v, %d backups", err, calls)
	}
	if err := s.migrate(t.Context(), base, before); !errors.Is(err, ErrNewerSchema) {
		t.Fatalf("newer schema: %v", err)
	}
	changed := next("CREATE TABLE a(x)")
	changed[0].checksum = "other"
	if err := s.migrate(t.Context(), changed, before); err == nil {
		t.Fatal("changed migration accepted")
	}
	var on int
	for range 10 {
		if err := s.db.QueryRow("PRAGMA foreign_keys").Scan(&on); err != nil || on != 1 {
			t.Fatalf("foreign keys stayed off: %d %v", on, err)
		}
	}
}

func TestLoadMigrationsRejectsGaps(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"0002_a.sql", "1_a.sql", "0001.sql", "x_a.sql"} {
		if _, err := loadMigrations(fstest.MapFS{"migrations/" + name: {}}); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

// TestMigrateFormat changes the table of imports while there are some.
func TestMigrateFormat(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "x.db")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(t.Context(), path, vault.NewDatabaseKey())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	all, err := loadMigrations(migrationFiles)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.migrate(t.Context(), all[:15], nil); err != nil {
		t.Fatal(err)
	}
	b := newBook(t, s, "anna")
	bank := b.account(t, ledger.Asset, "CHF")
	before := b.prepare(t, bank, file(payment{"2026-01-01", "-1", "X", ""}), columns(false))
	if _, err := s.db.Exec("UPDATE statement_import SET format = 'camt.053'"); err == nil {
		t.Fatal("the format changed")
	}
	if err := s.migrate(t.Context(), all, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	after, err := b.Import(t.Context(), b.scope, before.ID)
	if err != nil || after.Format != "csv" || after.Token != before.Token || len(after.Rows) != 1 {
		t.Errorf("%+v %v", after, err)
	}
	for _, change := range []string{"format = 'pdf'", "source = 'x'"} {
		if _, err := s.db.Exec("UPDATE statement_import SET " + change); err == nil {
			t.Error(change)
		}
	}
	var columns int
	if err := s.db.QueryRow("SELECT count(*) FROM pragma_table_info('statement_import') WHERE name LIKE '%format'").Scan(&columns); err != nil || columns != 1 {
		t.Error(columns, err)
	}
}

// withoutRace skips a test that measures quality or volume, not sharing
// between goroutines, under the race detector.
func withoutRace(t *testing.T) {
	t.Helper()
	if raceDetector {
		t.Skip("measures quality or volume; runs without the race detector")
	}
}

// rounds is n, or a quarter of it under the race detector.
func rounds(n int) int {
	if raceDetector {
		return max(1, n/4)
	}
	return n
}

// The app waits for the disk after each commit; only the store for tests of
// volume or quality does not.
func TestSynchronous(t *testing.T) {
	t.Parallel()
	mode := func(s *Store) int {
		t.Helper()
		var n int
		if err := s.db.QueryRowContext(t.Context(), "PRAGMA synchronous").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	s, path, key := newStore(t)
	if got := mode(s); got != 2 {
		t.Errorf("created: synchronous %d, want 2 (FULL)", got)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(t.Context(), path, key)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	if got := mode(reopened); got != 2 {
		t.Errorf("opened: synchronous %d, want 2 (FULL)", got)
	}
	if got := mode(newVolumeStore(t)); got != 0 {
		t.Errorf("volume store: synchronous %d, want 0 (OFF)", got)
	}
}

// TestMigratePeople upgrades an instance with two people and a session.
func TestMigratePeople(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "x.db")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(t.Context(), path, vault.NewDatabaseKey())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	all, err := loadMigrations(migrationFiles)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.migrate(t.Context(), all[:29], nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO person (id, login_name, password_hash, created_at) VALUES ('a', 'late', '', '2026-02'), ('z', 'first', '', '2026-01');
		INSERT INTO session (token_hash, person_id, created_at, last_seen_at, expires_at)
			VALUES (randomblob(32), 'a', '', '', ''), (randomblob(32), 'z', '', '', '');
		INSERT INTO audit_event (id, occurred_at, actor_kind, actor_id, action, outcome) VALUES
			('1', '2026-01', 'person', 'z', 'person.owner_created', 'success'), ('2', '2026-03', 'person', 'z', 'session.created', 'success'),
			('3', '2026-04', 'person', 'z', 'settings.changed', 'success')`); err != nil {
		t.Fatal(err)
	}
	if err := s.migrate(t.Context(), all, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	var administrator, states string
	var ids int
	if err := s.db.QueryRow(`SELECT (SELECT group_concat(person_id) FROM administrator),
		(SELECT group_concat(person_id || signed_in_at) FROM person_state), (SELECT count(DISTINCT id) FROM session WHERE length(id) = 32 AND door = 'local')`).
		Scan(&administrator, &states, &ids); err != nil || administrator != "z" || states != "z2026-03" || ids != 2 {
		t.Errorf("%q %q %d %v", administrator, states, ids, err)
	}
	for _, change := range []string{
		"DELETE FROM administrator",
		"INSERT INTO administrator VALUES (2, 'a')",
		"UPDATE person_state SET blocked_at = '2026' WHERE person_id = 'z'",
		"INSERT INTO person_state (person_id, blocked_at) VALUES ('z', '2026')",
		`INSERT INTO person_state (person_id, blocked_at) VALUES ('a', '2026'); UPDATE administrator SET person_id = 'a'`,
		`INSERT INTO session (token_hash, person_id, created_at, last_seen_at, expires_at, id) VALUES (randomblob(32), 'a', '', '', '', 'new')`,
		"UPDATE session SET door = 'remote'",
		`INSERT INTO agent (id, person_id, name, token_hash, expires_at, created_at) VALUES ('g', 'a', 'A', randomblob(32), '', '')`,
	} {
		if _, err := s.db.Exec(change); err == nil {
			t.Error("accepted:", change)
		}
	}
}
