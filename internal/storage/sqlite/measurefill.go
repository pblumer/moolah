//go:build measure

package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"strings"
	"time"
	"uuid"

	"github.com/pblumer/moolah/internal/space"
)

// FillForMeasure writes about entries expenses into a space directly, as if
// recorded over ten years until the end of 2025, on banks (the fourth in EUR)
// and the spent categories. It exists only in builds with the tag measure,
// for "make measure", and returns how many entries it wrote.
func (s *Store) FillForMeasure(ctx context.Context, scope space.Scope, entries int, banks []string, spent []string) (int, error) {
	random := rand.New(rand.NewPCG(1, 2))
	first := time.Date(2016, 1, 1, 0, 0, 0, 0, time.UTC)
	type line struct {
		ID, Version, Reversal, Day, Account, Category, Currency, Note, Counterparty, Tag string
		Minor                                                                            int64
	}
	names := func(tx *sql.Tx, kind string, count int) (ids []string, err error) {
		for i := range count {
			id, err := labelName(ctx, tx, scope, kind, fmt.Sprintf("%s %d", kind, i))
			if err != nil {
				return nil, err
			}
			ids = append(ids, id)
		}
		return ids, nil
	}
	n := 0
	err := s.change(ctx, "", "instance.created", "success", func(tx *sql.Tx) error {
		// Building these indexes once at the end is faster.
		indexes := map[string]string{"posting_account": "", "posting_amount": ""}
		for name := range indexes {
			var statement string
			if err := tx.QueryRowContext(ctx, "SELECT sql FROM sqlite_schema WHERE name = ?", name).Scan(&statement); err != nil {
				return err
			}
			indexes[name] = statement
			if _, err := tx.ExecContext(ctx, "DROP INDEX "+name); err != nil {
				return err
			}
		}
		shops, err := names(tx, "counterparty", 400)
		if err != nil {
			return err
		}
		tags, err := names(tx, "tag", 30)
		if err != nil {
			return err
		}
		for i := 0; n < entries; {
			var lines []line
			for range 1000 {
				l := line{ID: uuid.NewV7().String(), Day: first.AddDate(0, 0, min(n, entries-1)*3652/entries).Format(time.DateOnly),
					Account: banks[max(0, random.IntN(6)-2)], Category: spent[i%len(spent)], Currency: "CHF", Minor: int64(1 + random.IntN(50000))}
				if l.Account == banks[3] {
					l.Currency = "EUR"
				}
				if i%2 == 0 {
					l.Note, l.Counterparty, l.Tag = fmt.Sprintf("something bought on trip %d", i), shops[i%400], tags[i%30]
				}
				n++
				if i%10 == 0 {
					l.Reversal, l.Version = uuid.NewV7().String(), uuid.NewV7().String()
					n += 2
				}
				lines = append(lines, l)
				i++
			}
			content, err := json.Marshal(lines)
			if err != nil {
				return err
			}
			// All triggers check this, too.
			const from = " FROM (SELECT value AS l FROM json_each(?1) WHERE ?2 <> ?3) "
			const entry = "INSERT INTO entry (id, space_id, date, reverses_id, created_by, created_at, kind, transaction_id) SELECT "
			const posting = "INSERT INTO posting (entry_id, position, space_id, account_id, minor, currency, scale, date) SELECT "
			statements := []string{}
			for _, v := range []struct{ id, reverses, sign, where string }{{"ID", "NULL", "1", ""}, {"Reversal", "l->>'ID'", "-1", "WHERE l->>'Reversal' <> ''"},
				{"Version", "NULL", "1", "WHERE l->>'Version' <> ''"}} {
				statements = append(statements,
					entry+"l->>'"+v.id+"', ?2, l->>'Day', "+v.reverses+", ?4, ?3, 'expense', l->>'ID'"+from+v.where,
					posting+"l->>'"+v.id+"', 0, ?2, l->>'Account', -1 * "+v.sign+" * (l->>'Minor'), l->>'Currency', 2, l->>'Day'"+from+v.where,
					posting+"l->>'"+v.id+"', 1, ?2, l->>'Category', "+v.sign+" * (l->>'Minor'), l->>'Currency', 2, l->>'Day'"+from+v.where,
					"UPDATE entry SET sealed = 1 WHERE id IN (SELECT l->>'"+v.id+"'"+from+")")
			}
			statements = append(statements, "INSERT INTO label_tag SELECT l->>'ID', 1, l->>'Tag', ?2"+from+"WHERE l->>'Tag' <> ''",
				"INSERT INTO label SELECT l->>'ID', 1, ?2, l->>'Note', l->>'Counterparty', l->>'Note', ?4, ?3"+from+"WHERE l->>'Note' <> ''")
			for _, statement := range statements {
				args := []any{string(content), scope.SpaceID(), now()}
				if strings.Contains(statement, "?4") { // the person who recorded them
					args = append(args, scope.PersonID())
				}
				if _, err := tx.ExecContext(ctx, statement, args...); err != nil {
					return fmt.Errorf("%s: %w", statement, err)
				}
			}
		}
		for _, statement := range indexes {
			if _, err := tx.ExecContext(ctx, statement); err != nil {
				return err
			}
		}
		// The audit trail that comes with them.
		_, err = tx.ExecContext(ctx, `INSERT INTO audit_event (id, occurred_at, actor_kind, actor_id, action, outcome, space_id, subject_id)
			SELECT 'measured-' || id, created_at, 'person', created_by, CASE WHEN reverses_id IS NOT NULL THEN 'entry.reversed'
				WHEN id <> transaction_id THEN 'entry.corrected' ELSE 'entry.posted' END, 'success', space_id, id
			FROM entry WHERE space_id = ?`, scope.SpaceID())
		return err
	})
	return n, err
}
