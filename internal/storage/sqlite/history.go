package sqlite

import (
	"context"
	"encoding/json"

	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/money"
	"github.com/pblumer/moolah/internal/space"
)

// HistoryParts uses current versions and the last labels.
func (s *Store) HistoryParts(ctx context.Context, scope space.Scope, from, to ledger.Date) ([]ledger.HistoryPart, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT coalesce(e.refunds_id, e.transaction_id), e.date, e.kind,
			coalesce((SELECT m.account_id FROM posting m CROSS JOIN account b ON b.id = m.account_id
				WHERE m.entry_id = e.id AND b.kind IN ('bank', 'cash', 'card') ORDER BY m.position LIMIT 1), ''),
			CASE a.kind WHEN 'category' THEN a.id ELSE '' END,
			coalesce((SELECT n.name FROM label l CROSS JOIN label_name n ON n.id = l.counterparty_id
				WHERE l.transaction_id = e.transaction_id AND l.revision = (SELECT max(revision) FROM label WHERE transaction_id = e.transaction_id)), ''),
			CASE WHEN a.type = 'income' OR e.kind = 'received' THEN -p.minor ELSE p.minor END, p.currency, p.scale
		FROM entry e CROSS JOIN posting p ON p.entry_id = e.id CROSS JOIN account a ON a.id = p.account_id
		WHERE e.space_id = ? AND e.date BETWEEN ? AND ? AND (a.kind = 'category' OR a.kind = 'clearing' AND e.kind IN ('sent', 'received'))
			AND `+currentEntry+" ORDER BY e.date, e.transaction_id, p.position", scope.SpaceID(), from, to)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []ledger.HistoryPart
	for rows.Next() {
		var p ledger.HistoryPart
		var minor int64
		var currency string
		var scale int
		if err := rows.Scan(&p.TransactionID, &p.Date, &p.Kind, &p.AccountID, &p.CategoryID, &p.Counterparty, &minor, &currency, &scale); err != nil {
			return nil, err
		}
		if p.Amount, err = money.Restore(minor, currency, scale); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// Records leaves out what was reversed. Periods are as the files state them.
func (s *Store) Records(ctx context.Context, scope space.Scope) (map[string]ledger.Records, error) {
	out := map[string]ledger.Records{}
	rows, err := s.db.QueryContext(ctx, `SELECT p.account_id, substr(p.date, 1, 7), min(p.date), max(p.date)
		FROM posting p CROSS JOIN entry e ON e.id = p.entry_id
		WHERE p.space_id = ? AND p.account_id IN (SELECT id FROM account WHERE space_id = ? AND kind IN ('bank', 'cash', 'card'))
			AND `+currentEntry+" GROUP BY 1, 2 ORDER BY 1, 2", scope.SpaceID(), scope.SpaceID())
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id, month string
		var first, last ledger.Date
		if err := rows.Scan(&id, &month, &first, &last); err != nil {
			return nil, err
		}
		r, known := out[id]
		if !known {
			r = ledger.Records{First: first, Months: map[string]bool{}}
		}
		r.Last, r.Months[month] = last, true
		out[id] = r
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	imports, err := s.db.QueryContext(ctx, "SELECT account_id, statements FROM statement_import WHERE space_id = ? AND state = 'booked' ORDER BY id", scope.SpaceID())
	if err != nil {
		return nil, err
	}
	defer func() { _ = imports.Close() }()
	for imports.Next() {
		var id, content string
		if err := imports.Scan(&id, &content); err != nil {
			return nil, err
		}
		var statements []ledger.StatementInfo
		if err := json.Unmarshal([]byte(content), &statements); err != nil {
			return nil, err
		}
		r := out[id]
		for _, info := range statements {
			if p, stated := info.StatedPeriod(); stated {
				r.Statements = append(r.Statements, p)
			}
		}
		out[id] = r
	}
	return out, imports.Err()
}
