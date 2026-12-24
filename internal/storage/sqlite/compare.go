package sqlite

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
)

// ErrOlderSchema means that the program has to be started with the data once.
var ErrOlderSchema = errors.New("the data was written by an older version of this program and has to be opened with this one first")

// Difference says how the records of one table differ in two stores.
type Difference struct {
	Table                 string
	First, Second         int // number of records
	OnlyFirst, OnlySecond int
	Changed               int
	// Examples name records by their key, and the fields that differ, but not
	// what is in them.
	Examples []string
}

// Same reports whether there is no difference.
func (d Difference) Same() bool { return d.OnlyFirst+d.OnlySecond+d.Changed == 0 }

// notCompared are tables that say how an instance is used, not what is in it.
var notCompared = map[string]string{
	"schema_migration": "when the program was updated; the versions are compared before",
	"session":          "who is signed in",
	"agent_read":       "how much agents read today",
	"backup_plan":      "a restored instance starts without",
	"backup_file":      "belongs to the plan",
}

// notComparedFields are fields of the same kind.
var notComparedFields = map[string][]string{
	"person_state": {"signed_in_at"},
	"agent":        {"last_used_at"},
}

// apart is what the program itself adds to the audit trail while a backup is
// made and restored. It is on one side only, and no difference.
const apart = "action NOT IN ('backup.made', 'instance.restored')"

// Compare reads all tables of two stores with the current schema and returns
// how they differ, for each table that is not empty.
func Compare(ctx context.Context, first, second *Store) ([]Difference, error) {
	all, err := loadMigrations(migrationFiles)
	if err != nil {
		return nil, err
	}
	for _, s := range []*Store{first, second} {
		switch version, err := s.SchemaVersion(ctx); {
		case err != nil:
			return nil, err
		case version > len(all):
			return nil, ErrNewerSchema
		case version < len(all):
			return nil, ErrOlderSchema
		}
	}
	tables, err := tableNames(ctx, first.db)
	if err != nil {
		return nil, err
	}
	var out []Difference
	for _, table := range tables {
		if notCompared[table] != "" {
			continue
		}
		d, err := compareTable(ctx, first.db, second.db, table)
		if err != nil {
			return nil, fmt.Errorf("compare %s: %w", table, err)
		}
		if d.First+d.Second > 0 {
			out = append(out, d)
		}
	}
	return out, nil
}

func tableNames(ctx context.Context, db *sql.DB) ([]string, error) {
	rows, err := db.QueryContext(ctx, "SELECT name FROM sqlite_schema WHERE type = 'table' AND name NOT LIKE 'sqlite_%' ORDER BY name")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out = append(out, name)
	}
	return out, rows.Err()
}

// fieldsOf returns those of the key first, and how many these are.
func fieldsOf(ctx context.Context, db *sql.DB, table string) (names []string, keys int, err error) {
	rows, err := db.QueryContext(ctx, "SELECT name, pk FROM pragma_table_info(?) ORDER BY pk = 0, pk, cid", table)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var name string
		var pk int
		if err := rows.Scan(&name, &pk); err != nil {
			return nil, 0, err
		}
		if pk > 0 {
			keys++
		}
		if !slices.Contains(notComparedFields[table], name) {
			names = append(names, name)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	if keys == 0 {
		return nil, 0, errors.New("the table has no key")
	}
	return names, keys, nil
}

// compareTable reads both sides in the order of the key, side by side, so that
// the size does not matter.
func compareTable(ctx context.Context, first, second *sql.DB, table string) (d Difference, err error) {
	d.Table = table
	names, keys, err := fieldsOf(ctx, first, table)
	if err != nil {
		return d, err
	}
	quoted := make([]string, len(names))
	for i, name := range names {
		quoted[i] = `"` + name + `"`
	}
	query := "SELECT " + strings.Join(quoted, ", ") + " FROM " + table
	if table == "audit_event" {
		query += " WHERE " + apart
	}
	query += " ORDER BY " + strings.Join(quoted[:keys], ", ")
	a, err := readSide(ctx, first, query, len(names), &d.First)
	if err != nil {
		return d, err
	}
	defer func() { err = errors.Join(err, a.rows.Close()) }()
	b, err := readSide(ctx, second, query, len(names), &d.Second)
	if err != nil {
		return d, err
	}
	defer func() { err = errors.Join(err, b.rows.Close()) }()
	example := func(row []any, about string) {
		if len(d.Examples) >= maxExamples {
			return
		}
		parts := make([]string, keys)
		for i, v := range row[:keys] {
			if blob, ok := v.([]byte); ok {
				v = hex.EncodeToString(blob)
			}
			parts[i] = fmt.Sprint(v)
		}
		d.Examples = append(d.Examples, strings.Join(parts, "/")+": "+about)
	}
	for a.row != nil || b.row != nil {
		order := 0
		switch {
		case a.row == nil:
			order = 1
		case b.row == nil:
			order = -1
		default:
			order = slices.CompareFunc(a.row[:keys], b.row[:keys], compareValues)
		}
		switch {
		case order < 0:
			d.OnlyFirst++
			example(a.row, "only in the first")
		case order > 0:
			d.OnlySecond++
			example(b.row, "only in the second")
		default:
			var differs []string
			for i, name := range names {
				if !reflect.DeepEqual(a.row[i], b.row[i]) {
					differs = append(differs, name)
				}
			}
			if len(differs) > 0 {
				d.Changed++
				example(a.row, "different "+strings.Join(differs, ", "))
			}
		}
		if order <= 0 {
			if err := a.next(); err != nil {
				return d, err
			}
		}
		if order >= 0 {
			if err := b.next(); err != nil {
				return d, err
			}
		}
	}
	return d, nil
}

// side reads one of the two tables.
type side struct {
	rows  *sql.Rows
	width int
	count *int
	row   []any // nil at the end
}

func readSide(ctx context.Context, db *sql.DB, query string, width int, count *int) (*side, error) {
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	s := &side{rows: rows, width: width, count: count}
	if err := s.next(); err != nil {
		return nil, errors.Join(err, rows.Close())
	}
	return s, nil
}

func (s *side) next() error {
	s.row = nil
	if !s.rows.Next() {
		return s.rows.Err()
	}
	row, into := make([]any, s.width), make([]any, s.width)
	for i := range row {
		into[i] = &row[i]
	}
	if err := s.rows.Scan(into...); err != nil {
		return err
	}
	*s.count++
	s.row = row
	return nil
}

// compareValues has the order of SQLite for the types that keys have.
func compareValues(a, b any) int {
	switch a := a.(type) {
	case int64:
		if b, ok := b.(int64); ok {
			return cmp.Compare(a, b)
		}
	case string:
		if b, ok := b.(string); ok {
			return strings.Compare(a, b)
		}
	case []byte:
		if b, ok := b.([]byte); ok {
			return bytes.Compare(a, b)
		}
	}
	// The tables are strict, so both sides have the same type.
	return strings.Compare(fmt.Sprintf("%T", a), fmt.Sprintf("%T", b))
}
