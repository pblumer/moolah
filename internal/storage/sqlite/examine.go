package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	sqlite3 "github.com/ncruces/go-sqlite3"
	"github.com/ncruces/go-sqlite3/driver"
)

// Problem is a rule that the data breaks. It names records only by their IDs,
// so that it can be shown to somebody who helps.
type Problem struct {
	What     string
	Count    int
	Examples []string // at most maxExamples
}

const maxExamples = 5

// Examination is what Examine found.
type Examination struct {
	Version, Current int // of the schema
	Counts           []Count
	Problems         []Problem
}

// Count says how many records of a kind there are.
type Count struct {
	Name   string
	Number int
}

// Examine looks for everything that the program itself never writes. It does
// not change anything. With an older schema it checks only the structure and
// the references between records.
func (s *Store) Examine(ctx context.Context) (Examination, error) {
	all, err := loadMigrations(migrationFiles)
	if err != nil {
		return Examination{}, err
	}
	out := Examination{Current: len(all)}
	damage, err := s.examples(ctx, "damage to the file", "SELECT integrity_check FROM pragma_integrity_check(100) WHERE integrity_check <> 'ok'")
	if errors.Is(err, sqlite3.CORRUPT) || errors.Is(err, sqlite3.NOTADB) || errors.Is(err, sqlite3.IOERR) {
		err, damage = nil, &Problem{What: "damage to the file", Count: 1}
	}
	if err != nil {
		return out, err
	}
	if damage != nil { // what else can be read is not reliable
		out.Problems = append(out.Problems, *damage)
		return out, nil
	}
	if out.Version, err = s.SchemaVersion(ctx); err != nil {
		return out, err
	}
	if out.Version > out.Current {
		return out, ErrNewerSchema
	}
	for _, c := range [][2]string{{"people", "person"}, {"spaces", "space"}, {"accounts and categories", "account"},
		{"entries", "entry"}, {"audit events", "audit_event"}} {
		n := Count{Name: c[0]}
		err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM "+c[1]).Scan(&n.Number)
		if out.Version < out.Current && err != nil { // there was no such table yet
			continue
		}
		if err != nil {
			return out, err
		}
		out.Counts = append(out.Counts, n)
	}
	checks := []check{{"references to a missing record", `SELECT "table" || ' to ' || parent FROM pragma_foreign_key_check`}}
	if out.Version == out.Current {
		if err := s.examineSchema(ctx, &out); err != nil {
			return out, err
		}
		checks = append(checks, contentChecks...)
	}
	for _, c := range checks {
		p, err := s.examples(ctx, c.what, c.query)
		if err != nil {
			return out, fmt.Errorf("%s: %w", c.what, err)
		}
		if p != nil {
			out.Problems = append(out.Problems, *p)
		}
	}
	return out, nil
}

// examples runs a query that returns one text for each problem.
func (s *Store) examples(ctx context.Context, what, query string) (*Problem, error) {
	rows, err := s.db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	p := Problem{What: what}
	for rows.Next() {
		var one string
		if err := rows.Scan(&one); err != nil {
			return nil, err
		}
		p.Count++
		if len(p.Examples) < maxExamples && !slices.Contains(p.Examples, one) {
			p.Examples = append(p.Examples, one)
		}
	}
	if err := rows.Err(); err != nil || p.Count == 0 {
		return nil, err
	}
	return &p, nil
}

// examineSchema compares tables, indexes and triggers with those of a new
// database. The triggers protect posted entries, so a missing one matters.
func (s *Store) examineSchema(ctx context.Context, out *Examination) error {
	want, err := currentSchema()
	if err != nil {
		return err
	}
	got, err := schemaOf(ctx, s.db)
	if err != nil {
		return err
	}
	p := Problem{What: "tables, indexes or triggers that are not as they should be"}
	names := map[string]bool{}
	for name := range want {
		names[name] = true
	}
	for name := range got {
		names[name] = true
	}
	for name := range names {
		if want[name] != got[name] {
			p.Count++
			p.Examples = append(p.Examples, name)
		}
	}
	if p.Count > 0 {
		slices.Sort(p.Examples)
		p.Examples = p.Examples[:min(maxExamples, len(p.Examples))]
		out.Problems = append(out.Problems, p)
	}
	return nil
}

// currentSchema creates a database in memory to see what is in a new one.
var currentSchema = sync.OnceValues(func() (map[string]string, error) {
	ctx := context.Background()
	all, err := loadMigrations(migrationFiles)
	if err != nil {
		return nil, err
	}
	db, err := driver.Open(":memory:")
	if err != nil {
		return nil, err
	}
	defer func() { _ = db.Close() }()
	db.SetMaxOpenConns(1) // each connection would have a database of its own
	if _, err := (&Store{db: db}).applied(ctx); err != nil {
		return nil, err
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	for _, m := range all {
		if err := apply(ctx, conn, m); err != nil {
			return nil, errors.Join(err, conn.Close())
		}
	}
	if err := conn.Close(); err != nil {
		return nil, err
	}
	return schemaOf(ctx, db)
})

func schemaOf(ctx context.Context, db *sql.DB) (map[string]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT type || ' ' || name, coalesce(sql, '') FROM sqlite_schema
		WHERE name NOT LIKE 'sqlite_stat%'`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]string{}
	for rows.Next() {
		var name, text string
		if err := rows.Scan(&name, &text); err != nil {
			return nil, err
		}
		out[name] = strings.ReplaceAll(text, "\r\n", "\n")
	}
	return out, rows.Err()
}

type check struct{ what, query string }

// contentChecks repeat what the triggers guarantee when something is written,
// and what only the application guarantees. TestExamine breaks each of them.
var contentChecks = []check{
	{"entries that were never finished", "SELECT id FROM entry WHERE sealed <> 1"},
	{"entries with fewer than two postings", `SELECT e.id FROM entry e LEFT JOIN posting p ON p.entry_id = e.id
		GROUP BY e.id HAVING count(p.entry_id) < 2`},
	{"entries that do not balance", `SELECT DISTINCT entry_id FROM (SELECT entry_id FROM posting
		GROUP BY entry_id, currency HAVING sum(minor) <> 0 OR min(scale) <> max(scale))`},
	{"postings with another day than their entry", "SELECT e.id FROM posting p JOIN entry e ON e.id = p.entry_id WHERE p.date <> e.date"},
	{"postings with another currency than their account", `SELECT p.entry_id FROM posting p JOIN account a ON a.id = p.account_id
		WHERE a.currency <> p.currency`},
	{"reversals that are not the exact opposite", `SELECT r.id FROM entry r JOIN entry o ON o.id = r.reverses_id
		WHERE o.reverses_id IS NOT NULL OR o.date <> r.date OR o.transaction_id <> r.transaction_id
		OR (SELECT count(*) FROM posting WHERE entry_id = r.id) <> (SELECT count(*) FROM posting WHERE entry_id = o.id)
		OR EXISTS (SELECT 1 FROM posting a LEFT JOIN posting b ON b.entry_id = o.id AND b.position = a.position
			WHERE a.entry_id = r.id AND (b.account_id, b.minor, b.currency, b.scale) IS NOT (a.account_id, -a.minor, a.currency, a.scale))`},
	{"entries whose transaction does not exist", `SELECT e.id FROM entry e LEFT JOIN entry f ON f.id = e.transaction_id
		WHERE e.transaction_id <> e.id AND (f.transaction_id IS NOT f.id OR f.space_id IS NOT e.space_id OR f.refunds_id IS NOT e.refunds_id
			OR NOT (f.kind = e.kind OR f.kind IN ('expense', 'income') AND e.kind = 'transfer'))`},
	{"transactions with two current versions", `SELECT e.transaction_id FROM entry e LEFT JOIN entry r ON r.reverses_id = e.id
		WHERE e.reverses_id IS NULL AND r.id IS NULL GROUP BY e.transaction_id HAVING count(*) > 1`},
	{"refunds without their expense", `SELECT e.id FROM entry e LEFT JOIN entry f ON f.id = e.refunds_id
		WHERE (e.kind = 'refund') <> (e.refunds_id IS NOT NULL)
		OR e.refunds_id IS NOT NULL AND (f.transaction_id IS NOT f.id OR f.space_id IS NOT e.space_id OR f.kind IS NOT 'expense')`},
	{"movements or exchanges on the wrong accounts", `SELECT e.id FROM entry e JOIN posting p ON p.entry_id = e.id JOIN account a ON a.id = p.account_id
		WHERE e.kind <> 'journal' GROUP BY e.id
		HAVING (e.kind IN ('sent', 'received')) <> max(a.kind = 'clearing') OR (e.kind = 'exchange') <> max(a.kind = 'exchange')`},
	{"links that do not join two sides of a movement", `SELECT l.id FROM movement_link l JOIN entry s ON s.id = l.sent_id JOIN entry r ON r.id = l.received_id
		WHERE s.kind <> 'sent' OR r.kind <> 'received' OR s.space_id = r.space_id`},
	{"spaces without their own accounts", `SELECT s.id FROM space s WHERE (SELECT count(*) FROM account
		WHERE space_id = s.id AND kind IN ('opening', 'clearing', 'exchange')) <> 3`},
	{"categories below something else than a category", `SELECT a.id FROM account a JOIN account p ON p.id = a.parent_id
		WHERE p.space_id <> a.space_id OR p.type <> a.type OR p.kind <> 'category' OR a.kind <> 'category' OR p.parent_id IS NOT NULL`},
	{"spaces without an owner", `SELECT id FROM space WHERE NOT EXISTS (SELECT 1 FROM membership WHERE space_id = space.id AND role = 'owner')`},
	{"private spaces with several members", `SELECT s.id FROM space s JOIN membership m ON m.space_id = s.id
		WHERE s.kind = 'private' GROUP BY s.id HAVING count(*) > 1`},
	{"people without exactly one administrator who can sign in", `SELECT 'administrator' WHERE EXISTS (SELECT 1 FROM person) AND 1 <> (
		SELECT count(*) FROM administrator a LEFT JOIN person_state s ON s.person_id = a.person_id WHERE s.blocked_at IS NULL)`},
	{"gaps in the history of notes", `SELECT transaction_id FROM label GROUP BY transaction_id HAVING max(revision) <> count(*)`},
	{"adopted budgets without content", `SELECT r.id FROM budget_revision r WHERE r.state <> 'draft'
		AND NOT EXISTS (SELECT 1 FROM budget_line WHERE revision_id = r.id)`},
	{"undone imports that still hold transactions", `SELECT DISTINCT i.id FROM statement_import i JOIN statement_row r ON r.import_id = i.id
		WHERE i.state = 'undone' AND r.transaction_id IS NOT NULL AND r.released = 0`},
	{"approved proposals without their result", `SELECT p.id FROM proposal p WHERE p.decision = 'approved'
		AND NOT EXISTS (SELECT 1 FROM operation WHERE space_id = p.space_id AND id = p.operation_id)`},
	{"plans or forecasts for a missing category", `SELECT DISTINCT r.id FROM (
			SELECT id, space_id, changes AS content FROM scenario
			UNION ALL SELECT id, space_id, content FROM kept_forecast
			UNION ALL SELECT revision_id, space_id, content FROM budget_proposal) r, json_tree(r.content) j
		WHERE j.key = 'category_id' AND j.value <> '' AND NOT EXISTS (SELECT 1 FROM account WHERE id = j.value AND space_id = r.space_id)`},
	{"audit events of somebody unknown", `SELECT id FROM audit_event e WHERE actor_kind = 'person' AND NOT EXISTS (SELECT 1 FROM person WHERE id = e.actor_id)
		OR actor_kind = 'agent' AND NOT EXISTS (SELECT 1 FROM agent WHERE id = e.actor_id)`},
}
