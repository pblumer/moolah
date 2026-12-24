package instance

import (
	"compress/gzip"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/ncruces/go-sqlite3/driver"

	"github.com/pblumer/moolah/internal/activity"
	"github.com/pblumer/moolah/internal/storage/sqlite"
)

// firstSchema is the first of M1, when the program began to keep finances.
const firstSchema = 4

// historyDatabase unpacks what the program of that time wrote. See test/history.
func historyDatabase(t *testing.T, schema int) string {
	t.Helper()
	in, err := os.Open(filepath.Join("testdata", "history", fmt.Sprintf("schema-%02d.db.gz", schema)))
	if errors.Is(err, os.ErrNotExist) {
		t.Fatalf("there is no data with schema %d: run \"make history\" with the program before the new migration", schema)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = in.Close() }()
	r, err := gzip.NewReader(in)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "plain.db")
	out, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.Copy(out, r)
	if err := errors.Join(err, out.Close()); err != nil {
		t.Fatal(err)
	}
	return path
}

func openPlain(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := driver.Open("file:" + filepath.ToSlash(path))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// historyDir makes a data directory of it, encrypted with new keys.
func historyDir(t *testing.T, plain *sql.DB) *Dir {
	t.Helper()
	d := acquire(t, filepath.Join(t.TempDir(), "data"))
	v := newVault(t)
	if err := d.build(func(stage string) error {
		key := v.DatabaseKey()
		target := "file:" + filepath.ToSlash(filepath.Join(stage, databaseName)) + "?" +
			url.Values{"vfs": {"adiantum"}, "hexkey": {hex.EncodeToString(key[:])}}.Encode()
		if _, err := plain.Exec("VACUUM INTO ?", target); err != nil {
			return err
		}
		return writeKeys(stage, v)
	}); err != nil {
		t.Fatal(err)
	}
	return d
}

type row map[string]any

// content reads every table, each row by the text of its key.
func content(t *testing.T, db *sql.DB) map[string]map[string]row {
	t.Helper()
	list := func(query string, args ...any) (out []row) {
		rows, err := db.Query(query, args...)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rows.Close() }()
		names, err := rows.Columns()
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			values, into := make([]any, len(names)), make([]any, len(names))
			for i := range values {
				into[i] = &values[i]
			}
			if err := rows.Scan(into...); err != nil {
				t.Fatal(err)
			}
			one := row{}
			for i, name := range names {
				one[name] = values[i]
			}
			out = append(out, one)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return out
	}
	out := map[string]map[string]row{}
	for _, table := range list("SELECT name FROM sqlite_schema WHERE type = 'table' AND name NOT LIKE 'sqlite_%'") {
		name := table["name"].(string)
		keys := list("SELECT name FROM pragma_table_info(?) WHERE pk > 0 ORDER BY pk", name)
		out[name] = map[string]row{}
		for _, one := range list("SELECT * FROM " + name) {
			key := ""
			for _, k := range keys {
				key += fmt.Sprint(one[k["name"].(string)], "/")
			}
			out[name][key] = one
		}
	}
	return out
}

// TestEveryEarlierSchema updates what each earlier version of the program
// wrote: nothing gets lost or changed, and the result is what the program
// writes today. The backup made before is worth the same.
func TestEveryEarlierSchema(t *testing.T) {
	t.Parallel()
	fresh, err := sqlite.Create(t.Context(), filepath.Join(t.TempDir(), "x.db"), newVault(t).DatabaseKey())
	if err != nil {
		t.Fatal(err)
	}
	current, err := fresh.SchemaVersion(t.Context())
	if err := errors.Join(err, fresh.Close()); err != nil {
		t.Fatal(err)
	}
	for schema := firstSchema; schema < current; schema++ {
		if raceDetector && schema != 11 && schema != current-1 {
			continue
		}
		t.Run(fmt.Sprint(schema), func(t *testing.T) {
			t.Parallel()
			path := historyDatabase(t, schema)
			plain := openPlain(t, path)
			before := content(t, plain)
			if got := len(before["schema_migration"]); got != schema || len(before["space"]) < 2 {
				t.Fatalf("the file has schema %d and %d spaces", got, len(before["space"]))
			}
			for _, event := range before["audit_event"] {
				if !activity.Known(event["action"].(string), event["outcome"].(string)) {
					t.Errorf("the pages have no text for %s %s", event["action"], event["outcome"])
				}
			}
			d := historyDir(t, plain)
			i, err := d.Open(t.Context(), pass)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = i.Close() })
			found, err := i.Store().Examine(t.Context())
			if err != nil || len(found.Problems) > 0 || found.Version != current {
				t.Fatalf("%+v %v", found, err)
			}

			// Read the result like the original.
			v := i.vault.DatabaseKey()
			copied := filepath.Join(t.TempDir(), "after.db")
			db, err := driver.Open("file:" + filepath.ToSlash(d.file(instanceName, databaseName)) + "?" +
				url.Values{"vfs": {"adiantum"}, "hexkey": {hex.EncodeToString(v[:])}}.Encode())
			if err != nil {
				t.Fatal(err)
			}
			_, err = db.Exec("VACUUM INTO ?", "file:"+filepath.ToSlash(copied)+"?vfs=os")
			if err := errors.Join(err, db.Close()); err != nil {
				t.Fatal(err)
			}
			after := content(t, openPlain(t, copied))
			for table, rows := range before {
				if after[table] == nil {
					t.Errorf("the table %s is gone", table)
				}
				for key, old := range rows {
					now := after[table][key]
					if now == nil {
						t.Errorf("%s %s is gone", table, key)
						continue
					}
					for name, value := range old {
						if got, ok := now[name]; !ok || !reflect.DeepEqual(got, value) {
							t.Errorf("%s %s: %s was %v and is %v", table, key, name, value, got)
						}
					}
				}
			}

			// The ends of the milestones; others would only take time.
			if !slices.Contains([]int{11, 16, 19, 24, 29}, schema) {
				return
			}
			names, err := os.ReadDir(d.file(backupsName))
			if err != nil || len(names) != 1 {
				t.Fatal(names, err)
			}
			b, err := os.Open(d.file(backupsName, names[0].Name()))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = b.Close() }()
			second := acquire(t, filepath.Join(t.TempDir(), "restored"))
			if err := second.Restore(t.Context(), b, Secret{Passphrase: pass}); err != nil {
				t.Fatal(err)
			}
			j, err := second.Open(t.Context(), pass)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = j.Close() }()
			same(t, i.Store(), j.Store())
		})
	}
}

func same(t *testing.T, first, second *sqlite.Store) {
	t.Helper()
	all, err := sqlite.Compare(t.Context(), first, second)
	if err != nil || len(all) < 5 {
		t.Fatal(all, err)
	}
	for _, d := range all {
		if !d.Same() {
			t.Errorf("%+v", d)
		}
	}
}
