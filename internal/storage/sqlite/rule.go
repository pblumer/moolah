package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/money"
	"github.com/pblumer/moolah/internal/space"
)

func (s *Store) Rules(ctx context.Context, scope space.Scope) ([]ledger.Rule, error) {
	return listRules(ctx, s.db, scope)
}

func listRules(ctx context.Context, q querier, scope space.Scope) ([]ledger.Rule, error) {
	rows, err := q.QueryContext(ctx, `SELECT r.id, r.enabled, r.counterparty, r.text, r.min_minor, r.max_minor, coalesce(r.currency, ''),
		coalesce(r.scale, 0), coalesce(r.account_id, ''), coalesce(r.category_id, ''), r.set_counterparty, r.tags, r.version, p.login_name, r.changed_at
		FROM rule r JOIN person p ON p.id = r.changed_by WHERE r.space_id = ? ORDER BY r.position, r.id`, scope.SpaceID())
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []ledger.Rule
	for rows.Next() {
		var r ledger.Rule
		var lower, upper sql.NullInt64
		var currency, tags, changed string
		var scale int
		if err := rows.Scan(&r.ID, &r.Enabled, &r.Counterparty, &r.Text, &lower, &upper, &currency, &scale, &r.AccountID, &r.CategoryID,
			&r.SetCounterparty, &tags, &r.Version, &r.ChangedBy, &changed); err != nil {
			return nil, err
		}
		for _, limit := range []struct {
			from sql.NullInt64
			to   *money.Amount
		}{{lower, &r.Min}, {upper, &r.Max}} {
			if limit.from.Valid {
				if *limit.to, err = money.Restore(limit.from.Int64, currency, scale); err != nil {
					return nil, err
				}
			}
		}
		if err := json.Unmarshal([]byte(tags), &r.Tags); err != nil {
			return nil, err
		}
		if r.ChangedAt, err = time.Parse(timeFormat, changed); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ruleColumns are the values from enabled to tags.
func ruleColumns(r ledger.Rule) ([]any, error) {
	if r.Tags == nil {
		r.Tags = []string{}
	}
	tags, err := json.Marshal(r.Tags)
	if err != nil {
		return nil, err
	}
	lower, currency, scale := amountColumns(r.Min)
	upper, currency2, scale2 := amountColumns(r.Max)
	if currency == nil {
		currency, scale = currency2, scale2
	}
	return []any{r.Enabled, r.Counterparty, r.Text, lower, upper, currency, scale, r.AccountID, r.CategoryID, r.SetCounterparty, string(tags)}, nil
}

func (s *Store) AddRule(ctx context.Context, scope space.Scope, op ledger.Operation, r ledger.Rule, most int) (string, error) {
	columns, err := ruleColumns(r)
	if err != nil {
		return "", err
	}
	return s.once(ctx, scope, op, "rule.added", r.ID, func(tx *sql.Tx) error {
		var count, first int
		if err := tx.QueryRowContext(ctx, "SELECT count(*), coalesce(min(position), 0) FROM rule WHERE space_id = ?", scope.SpaceID()).Scan(&count, &first); err != nil {
			return err
		}
		if count >= most {
			return ledger.ErrRulesFull
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO rule (id, space_id, position, changed_by, changed_at, enabled, counterparty, text, min_minor,
			max_minor, currency, scale, account_id, category_id, set_counterparty, tags)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, nullif(?, ''), nullif(?, ''), ?, ?)`,
			append([]any{r.ID, scope.SpaceID(), first - 1, scope.PersonID(), now()}, columns...)...)
		return err
	})
}

// changeRule runs a statement for one version of a rule.
func (s *Store) changeRule(ctx context.Context, scope space.Scope, action, id, statement string, args ...any) error {
	return s.record(ctx, event{person: scope.PersonID(), agent: scope.AgentID(), action: action, space: scope.SpaceID(), subject: id}, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, statement, args...)
		if err := expectOne(res, err, ledger.ErrConflict); !errors.Is(err, ledger.ErrConflict) {
			return err
		}
		var exists bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM rule WHERE space_id = ? AND id = ?)", scope.SpaceID(), id).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return ledger.ErrNoRule
		}
		return ledger.ErrConflict
	})
}

func (s *Store) ChangeRule(ctx context.Context, scope space.Scope, r ledger.Rule) error {
	columns, err := ruleColumns(r)
	if err != nil {
		return err
	}
	return s.changeRule(ctx, scope, "rule.changed", r.ID, `UPDATE rule SET enabled = ?, counterparty = ?, text = ?, min_minor = ?, max_minor = ?,
		currency = ?, scale = ?, account_id = nullif(?, ''), category_id = nullif(?, ''), set_counterparty = ?, tags = ?, version = version + 1,
		changed_by = ?, changed_at = ? WHERE space_id = ? AND id = ? AND version = ?`,
		append(columns, scope.PersonID(), now(), scope.SpaceID(), r.ID, r.Version)...)
}

func (s *Store) DeleteRule(ctx context.Context, scope space.Scope, id string, version int64) error {
	return s.changeRule(ctx, scope, "rule.deleted", id, "DELETE FROM rule WHERE space_id = ? AND id = ? AND version = ?", scope.SpaceID(), id, version)
}

func (s *Store) OrderRules(ctx context.Context, scope space.Scope, ids []string) error {
	return s.record(ctx, event{person: scope.PersonID(), agent: scope.AgentID(), action: "rule.ordered", space: scope.SpaceID(), subject: scope.SpaceID()}, func(tx *sql.Tx) error {
		seen := map[string]bool{}
		for i, id := range ids {
			res, err := tx.ExecContext(ctx, "UPDATE rule SET position = ? WHERE space_id = ? AND id = ?", i, scope.SpaceID(), id)
			if err := expectOne(res, err, ledger.ErrConflict); err != nil {
				return err
			}
			seen[id] = true
		}
		var count int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM rule WHERE space_id = ?", scope.SpaceID()).Scan(&count); err != nil {
			return err
		}
		if count != len(ids) || count != len(seen) {
			return ledger.ErrConflict // somebody added or deleted one
		}
		return nil
	})
}

func (s *Store) Frequencies(ctx context.Context, scope space.Scope, counterparties []string) ([]ledger.Frequency, error) {
	return frequencies(ctx, s.db, scope, counterparties)
}

// frequencies counts the current categories; only the last labels count.
func frequencies(ctx context.Context, q querier, scope space.Scope, counterparties []string) ([]ledger.Frequency, error) {
	if len(counterparties) == 0 {
		return nil, nil
	}
	keys, err := json.Marshal(counterparties)
	if err != nil {
		return nil, err
	}
	rows, err := q.QueryContext(ctx, `SELECT n.key, p.account_id, count(*)
		FROM json_each(?2) j CROSS JOIN label_name n ON n.space_id = ?1 AND n.kind = 'counterparty' AND n.key = j.value
		CROSS JOIN label l ON l.space_id = ?1 AND l.counterparty_id = n.id
		CROSS JOIN entry e ON e.transaction_id = l.transaction_id
		CROSS JOIN posting p ON p.entry_id = e.id CROSS JOIN account a ON a.id = p.account_id
		WHERE l.revision = (SELECT max(revision) FROM label WHERE transaction_id = l.transaction_id)
			AND e.kind IN ('expense', 'income') AND a.kind = 'category' AND a.uncategorized = 0 AND `+currentEntry+`
		GROUP BY n.key, p.account_id ORDER BY n.key, p.account_id`, scope.SpaceID(), string(keys))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []ledger.Frequency
	for rows.Next() {
		var f ledger.Frequency
		if err := rows.Scan(&f.Counterparty, &f.CategoryID, &f.Count); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (s *Store) Categorize(ctx context.Context, scope space.Scope, op ledger.Operation, choices []ledger.Categorized,
	change func(old ledger.Entry, categoryID string) (reversal, next ledger.Entry, err error)) error {
	_, err := s.once(ctx, scope, op, "inbox.categorized", op.ID, func(tx *sql.Tx) error {
		p := prepare(tx)
		defer p.close()
		for _, c := range choices {
			old, err := currentVersion(ctx, p, scope, c.TransactionID)
			if errors.Is(err, ledger.ErrConflict) || err == nil && old.ID != c.Version {
				return ledger.ErrReversed
			}
			if err != nil {
				return err
			}
			reversal, next, err := change(old, c.CategoryID)
			if err != nil {
				return err
			}
			for _, e := range []ledger.Entry{reversal, next} {
				if err := insertEntry(ctx, p, scope, e); err != nil {
					return err
				}
			}
			if err := insertEvent(ctx, tx, event{person: scope.PersonID(), agent: scope.AgentID(), action: "entry.corrected", space: scope.SpaceID(), subject: next.ID}); err != nil {
				return err
			}
			if err := checkRules(ctx, tx, scope, next); err != nil {
				return err
			}
		}
		return nil
	})
	return err
}
