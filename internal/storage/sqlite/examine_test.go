package sqlite

import (
	"compress/gzip"
	"encoding/hex"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/ncruces/go-sqlite3/driver"

	"github.com/pblumer/moolah/internal/vault"
)

// recordedHousehold returns a store with an invented household that has something in
// almost every table: the newest data recorded by test/history. It has a
// single connection, so that a test can change it and take that back.
func recordedHousehold(t *testing.T) (*Store, string, vault.DatabaseKey) {
	t.Helper()
	files, err := filepath.Glob("../../instance/testdata/history/schema-*.db.gz")
	if err != nil || len(files) == 0 {
		t.Fatal(files, err)
	}
	in, err := os.Open(slices.Max(files))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = in.Close() }()
	r, err := gzip.NewReader(in)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	plain, path, key := filepath.Join(dir, "plain.db"), filepath.Join(dir, "data.db"), vault.NewDatabaseKey()
	out, err := os.Create(plain)
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.Copy(out, r)
	if err := errors.Join(err, out.Close()); err != nil {
		t.Fatal(err)
	}
	db, err := driver.Open("file:" + filepath.ToSlash(plain))
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec("VACUUM INTO ?", fileURI(path, url.Values{"vfs": {"adiantum"}, "hexkey": {hex.EncodeToString(key[:])}}))
	if err := errors.Join(err, db.Close()); err != nil {
		t.Fatal(err)
	}
	s, err := open(t.Context(), path, key, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if err := s.Migrate(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	s.db.SetMaxOpenConns(1)
	return s, path, key
}

func (s *Store) must(t *testing.T, statement string, args ...any) {
	t.Helper()
	if _, err := s.db.Exec(statement, args...); err != nil {
		t.Fatalf("%s: %v", statement, err)
	}
}

// unprotected runs f while no trigger, reference or check protects the data;
// afterwards everything is as before. restore brings the triggers back earlier.
func (s *Store) unprotected(t *testing.T, f func(restore func())) {
	t.Helper()
	triggers := map[string]string{}
	rows, err := s.db.Query("SELECT name, sql FROM sqlite_schema WHERE type = 'trigger'")
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var name, text string
		if err := rows.Scan(&name, &text); err != nil {
			t.Fatal(err)
		}
		triggers[name] = text
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		t.Fatal(err)
	}
	s.must(t, "PRAGMA foreign_keys=OFF; PRAGMA ignore_check_constraints=ON; BEGIN")
	for name := range triggers {
		s.must(t, "DROP TRIGGER "+name)
	}
	f(func() {
		for _, text := range triggers {
			s.must(t, text)
		}
	})
	s.must(t, "ROLLBACK; PRAGMA ignore_check_constraints=OFF; PRAGMA foreign_keys=ON")
}

// TestExamine breaks every rule that Examine checks.
func TestExamine(t *testing.T) {
	t.Parallel()
	if raceDetector {
		t.Skip("one goroutine; runs without the race detector")
	}
	s, _, _ := recordedHousehold(t)
	good, err := s.Examine(t.Context())
	if err != nil || len(good.Problems) > 0 || good.Version != good.Current || len(good.Counts) != 5 || good.Counts[3].Number < 60 {
		t.Fatalf("%+v %v", good, err)
	}
	const (
		one     = "(SELECT id FROM entry WHERE kind = 'expense' AND reverses_id IS NULL ORDER BY id LIMIT 1)"
		reverse = "(SELECT id FROM entry WHERE reverses_id IS NOT NULL ORDER BY id LIMIT 1)"
		refund  = "(SELECT id FROM entry WHERE kind = 'refund' LIMIT 1)"
		private = "(SELECT id FROM space WHERE kind = 'private' LIMIT 1)"
	)
	broken := map[string]bool{}
	for _, c := range []struct {
		change string
		want   []string
	}{
		{"UPDATE entry SET sealed = 0 WHERE id = " + one, []string{"entries that were never finished"}},
		{"DELETE FROM posting WHERE entry_id = " + one, []string{"entries with fewer than two postings"}},
		{"UPDATE posting SET minor = minor + 1 WHERE position = 0 AND entry_id = " + one, []string{"entries that do not balance"}},
		{"UPDATE posting SET scale = 3 WHERE position = 0 AND entry_id = " + one, []string{"entries that do not balance"}},
		{"UPDATE posting SET date = '2024-01-01' WHERE position = 0 AND entry_id = " + one, []string{"postings with another day than their entry"}},
		{"UPDATE posting SET currency = 'EUR' WHERE entry_id = " + one, []string{"postings with another currency than their account"}},
		{"UPDATE posting SET minor = minor * 2 WHERE entry_id = " + reverse, []string{"reversals that are not the exact opposite"}},
		{"UPDATE entry SET transaction_id = 'x' WHERE id = " + refund, []string{"entries whose transaction does not exist"}},
		{"UPDATE entry SET reverses_id = NULL WHERE id = " + reverse, []string{"transactions with two current versions"}},
		{"UPDATE entry SET refunds_id = 'x' WHERE id = " + refund, []string{"refunds without their expense"}},
		{"UPDATE entry SET kind = 'journal', refunds_id = NULL WHERE id = " + refund + "; UPDATE entry SET kind = 'refund' WHERE id = " + one, []string{"refunds without their expense"}},
		{"UPDATE entry SET kind = 'transfer' WHERE kind = 'exchange'", []string{"movements or exchanges on the wrong accounts"}},
		{"UPDATE movement_link SET sent_id = received_id", []string{"links that do not join two sides of a movement"}},
		{"DELETE FROM account WHERE kind = 'exchange' AND space_id <> " + private, []string{"spaces without their own accounts"}},
		{"UPDATE account SET type = 'income' WHERE parent_id IS NOT NULL AND type = 'expense'", []string{"categories below something else than a category"}},
		{"UPDATE membership SET role = 'viewer' WHERE space_id = " + private, []string{"spaces without an owner"}},
		{"INSERT INTO membership SELECT " + private + ", id, 'viewer', '' FROM person", nil},
		{"DELETE FROM administrator", []string{"people without exactly one administrator who can sign in"}},
		{"UPDATE person_state SET blocked_at = 'x'", []string{"people without exactly one administrator who can sign in"}},
		{"UPDATE label SET revision = 7 WHERE revision = 2; UPDATE label_tag SET revision = 7 WHERE revision = 2", []string{"gaps in the history of notes"}},
		{"DELETE FROM budget_line WHERE revision_id = (SELECT id FROM budget_revision WHERE state = 'adopted')", []string{"adopted budgets without content"}},
		{"UPDATE statement_row SET released = 0 WHERE released = 1", []string{"undone imports that still hold transactions"}},
		{"UPDATE proposal SET operation_id = 'x' WHERE decision = 'approved'", []string{"approved proposals without their result"}},
		{`UPDATE scenario SET changes = replace(changes, '"category_id":"', '"category_id":"x')`, []string{"plans or forecasts for a missing category"}},
		{"INSERT INTO audit_event (id, occurred_at, actor_kind, actor_id, action, outcome) VALUES ('x', '', 'agent', 'x', 'x', 'success')", []string{"audit events of somebody unknown"}},
		{"UPDATE posting SET account_id = 'x' WHERE position = 0 AND entry_id = " + one, []string{"references to a missing record"}},
		{"DROP INDEX entry_date; CREATE TABLE other (x)", []string{"tables, indexes or triggers that are not as they should be"}},
	} {
		if c.want == nil { // the key of a membership allows this only for the second person
			c.change = strings.Replace(c.change, "INSERT", "INSERT OR IGNORE", 1)
			c.want = []string{"private spaces with several members"}
		}
		s.unprotected(t, func(restore func()) {
			s.must(t, c.change)
			restore()
			found, err := s.Examine(t.Context())
			if err != nil {
				t.Fatalf("%s: %v", c.change, err)
			}
			var got []string
			for _, p := range found.Problems {
				got = append(got, p.What)
				if p.Count == 0 || len(p.Examples) == 0 || len(p.Examples) > maxExamples {
					t.Errorf("%+v", p)
				}
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("%s:\n got %q\nwant %q", c.change, got, c.want)
			}
		})
		broken[c.want[0]] = true
	}
	for _, c := range contentChecks {
		if !broken[c.what] {
			t.Errorf("nothing breaks %q", c.what)
		}
	}
	if again, err := s.Examine(t.Context()); err != nil || !reflect.DeepEqual(again, good) {
		t.Errorf("%+v %v", again, err)
	}
}

// TestExamineFile damages the file itself.
func TestExamineFile(t *testing.T) {
	t.Parallel()
	s, path, key := recordedHousehold(t)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	good, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	look := func() []Problem {
		t.Helper()
		r, err := OpenToRead(t.Context(), path, key)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = r.Close() }()
		found, err := r.Examine(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return found.Problems
	}
	if p := look(); len(p) > 0 {
		t.Fatal(p)
	}
	if same, err := os.ReadFile(path); err != nil || !slices.Equal(same, good) {
		t.Errorf("looking changed the file: %v", err)
	}
	for _, part := range []int{3, 5, 9} {
		bad := slices.Clone(good)
		bad[len(bad)*part/10] ^= 1
		if err := os.WriteFile(path, bad, 0o600); err != nil {
			t.Fatal(err)
		}
		if p := look(); len(p) != 1 || p[0].What != "damage to the file" {
			t.Errorf("%d tenths into the file: %+v", part, p)
		}
	}
}

func TestOpenToRead(t *testing.T) {
	t.Parallel()
	s, path, key := newStore(t)
	r, err := OpenToRead(t.Context(), path, key)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	if err := r.AuditSystem(t.Context(), "instance.created"); err == nil {
		t.Error("a store to read was changed")
	}
	if err := s.AuditSystem(t.Context(), "instance.created"); err != nil {
		t.Fatal(err)
	}
}

// TestCompare changes every field of every table and removes a row of each.
func TestCompare(t *testing.T) {
	t.Parallel()
	if raceDetector {
		t.Skip("one goroutine; runs without the race detector")
	}
	first, path, key := recordedHousehold(t)
	other := path + ".copy"
	if err := first.CopyTo(t.Context(), other, key); err != nil {
		t.Fatal(err)
	}
	second, err := open(t.Context(), other, key, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = second.Close() })
	second.db.SetMaxOpenConns(1)
	compare := func() map[string]Difference {
		t.Helper()
		all, err := Compare(t.Context(), first, second)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]Difference{}
		for _, d := range all {
			if !d.Same() {
				out[d.Table] = d
			}
		}
		return out
	}
	// What making and restoring a backup adds is no difference.
	if err := errors.Join(first.AuditSystem(t.Context(), "backup.made"), second.MarkRestored(t.Context())); err != nil {
		t.Fatal(err)
	}
	if got := compare(); len(got) != 0 {
		t.Fatal(got)
	}

	tables, err := tableNames(t.Context(), first.db)
	if err != nil {
		t.Fatal(err)
	}
	compared := 0
	trying := func(change string, look func()) {
		second.must(t, "SAVEPOINT one; "+change)
		look()
		second.must(t, "ROLLBACK TO one; RELEASE one")
	}
	second.unprotected(t, func(func()) {
		for _, table := range tables {
			var rows int
			if err := second.db.QueryRow("SELECT count(*) FROM " + table).Scan(&rows); err != nil {
				t.Fatal(err)
			}
			if notCompared[table] != "" {
				continue
			}
			if rows == 0 {
				t.Logf("no rows in %s", table)
				continue
			}
			compared++
			names, keys, err := fieldsOf(t.Context(), second.db, table)
			if err != nil {
				t.Fatal(err)
			}
			// One row, named by its key.
			of := make([]string, keys)
			for i, name := range names[:keys] {
				of[i] = `"` + name + `"`
			}
			which := " WHERE (" + strings.Join(of, ", ") + ") = (SELECT " + strings.Join(of, ", ") + " FROM " + table + " LIMIT 1)"
			if table == "audit_event" {
				which = " WHERE id = (SELECT id FROM audit_event WHERE " + apart + " LIMIT 1)"
			}
			trying("DELETE FROM "+table+which, func() {
				got := compare()
				if d := got[table]; len(got) != 1 || d.OnlyFirst != 1 || d.OnlySecond+d.Changed != 0 || d.First != d.Second+1 || len(d.Examples) != 1 {
					t.Errorf("a row of %s is missing: %+v", table, got)
				}
			})
			for i, name := range names {
				change := `UPDATE ` + table + ` SET "` + name + `" = CASE typeof("` + name + `") WHEN 'integer' THEN "` + name + `" + 1000
				WHEN 'text' THEN "` + name + `" || 'x' WHEN 'blob' THEN zeroblob(32)
				ELSE (SELECT CASE type WHEN 'INTEGER' THEN 1 ELSE 'x' END FROM pragma_table_info('` + table + `') WHERE name = '` + name + `') END` + which
				trying(change, func() {
					d, err := compareTable(t.Context(), first.db, second.db, table)
					if err != nil {
						t.Fatal(err)
					}
					if i < keys {
						if d.OnlyFirst != 1 || d.OnlySecond != 1 || d.Changed != 0 {
							t.Errorf("%s has another %s: %+v", table, name, d)
						}
					} else if d.Changed != 1 || d.OnlyFirst+d.OnlySecond != 0 || !strings.HasSuffix(d.Examples[0], ": different "+name) {
						t.Errorf("%s has another %s: %+v", table, name, d)
					}
				})
			}
		}
	})
	if compared < 40 {
		t.Errorf("only %d tables have rows to compare", compared)
	}
	if got := compare(); len(got) != 0 {
		t.Error(got)
	}

	second.must(t, "DELETE FROM schema_migration WHERE version = (SELECT max(version) FROM schema_migration)")
	if _, err := Compare(t.Context(), first, second); !errors.Is(err, ErrOlderSchema) {
		t.Error(err)
	}
}
