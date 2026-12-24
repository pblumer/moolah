package sqlite

import (
	"context"
	"database/sql"
	"errors"

	"github.com/pblumer/moolah/internal/activity"
	"github.com/pblumer/moolah/internal/space"
)

var _ activity.Store = (*Store)(nil)

// Every name comes from the space of the event, so an ID from elsewhere finds
// nothing. "unusual.fine" has the kind in front of the transaction.
const spaceActivity = `SELECT e.id, e.occurred_at, e.action, e.outcome, coalesce(p.login_name, ''), coalesce(a.name, ''),
	CASE WHEN e.action IN ('space.role_changed', 'space.member_removed', 'space.member_added')
		THEN coalesce((SELECT login_name FROM person WHERE id = e.subject_id), '')
		ELSE coalesce(
			(SELECT name FROM account WHERE id = e.subject_id AND space_id = e.space_id),
			(SELECT b.name FROM statement_import i JOIN account b ON b.id = i.account_id WHERE i.id = e.subject_id AND i.space_id = e.space_id),
			(SELECT name FROM goal WHERE id = e.subject_id AND space_id = e.space_id),
			(SELECT name FROM scenario WHERE id = e.subject_id AND space_id = e.space_id),
			(SELECT counterparty FROM recurring WHERE id = e.subject_id AND space_id = e.space_id), '') END,
	coalesce((SELECT b.first_month FROM budget_revision r JOIN budget b ON b.id = r.budget_id WHERE r.id = e.subject_id AND r.space_id = e.space_id), ''),
	coalesce(t.transaction_id, ''), coalesce(t.date, ''),
	coalesce((SELECT id FROM statement_import WHERE id = e.subject_id AND space_id = e.space_id), '')
	FROM audit_event e LEFT JOIN agent a ON e.actor_kind = 'agent' AND a.id = e.actor_id
	LEFT JOIN person p ON p.id = coalesce(a.person_id, e.actor_id)
	LEFT JOIN entry t ON t.id = substr(e.subject_id, instr(e.subject_id, ':') + 1) AND t.space_id = e.space_id`

// saidAlready selects events that have another one beside them: the call of a
// tool that booked or proposed something, the refusal inside of a refused
// call, and the opposite entry of a correction. The plus keeps SQLite from
// looking for that entry among all that reverse nothing.
const saidAlready = `(e.action = 'agent.scope'
	OR (e.outcome = 'success' AND e.action IN ('agent.call.record_transaction', 'agent.call.categorize_transaction',
		'agent.call.reverse_transaction', 'agent.call.propose_transaction', 'agent.call.propose_categorization'))
	OR (e.action = 'entry.reversed' AND EXISTS (SELECT 1 FROM entry n WHERE n.transaction_id = t.transaction_id
		AND +n.reverses_id IS NULL AND n.id <> t.reverses_id AND n.created_at >= t.created_at)))`

func (s *Store) SpaceActivity(ctx context.Context, scope space.Scope, after string, limit int) ([]activity.Event, error) {
	return s.activity(ctx, spaceActivity, "e.space_id = ?1", "NOT "+saidAlready, scope.SpaceID(), after, limit)
}

// ownActivity needs the person as ?1.
const (
	ownActivity = `SELECT e.id, e.occurred_at, e.action, e.outcome, coalesce(p.login_name, ''), coalesce(a.name, ''),
	coalesce((SELECT device FROM session WHERE id = e.subject_id AND person_id = ?1),
		(SELECT name FROM agent WHERE id = e.subject_id AND person_id = ?1),
		(SELECT login_name FROM person WHERE id = e.subject_id AND id <> ?1), ''),
	'', '', '', ''
	FROM audit_event e LEFT JOIN agent a ON e.actor_kind = 'agent' AND a.id = e.actor_id
	LEFT JOIN person p ON p.id = coalesce(a.person_id, e.actor_id)`
	ownEvent = `e.space_id IS NULL AND (e.subject_id = ?1 OR e.actor_id = ?1
	OR (e.actor_kind = 'agent' AND e.actor_id IN (SELECT id FROM agent WHERE person_id = ?1)))`
)

func (s *Store) PersonActivity(ctx context.Context, personID, after string, limit int) ([]activity.Event, error) {
	return s.activity(ctx, ownActivity, ownEvent, "TRUE", personID, after, limit)
}

// activity reads a page of the events that belong to a list and are shown.
// belongs and shown are conditions about the event e and the owner ?1.
func (s *Store) activity(ctx context.Context, query, belongs, shown, owner, after string, limit int) ([]activity.Event, error) {
	query += " WHERE " + belongs + " AND " + shown
	args := []any{owner, limit}
	if after != "" {
		// Only an event of the same list, so that nobody learns about others.
		var at string
		err := s.db.QueryRowContext(ctx, "SELECT e.occurred_at FROM audit_event e WHERE "+belongs+" AND e.id = ?2", owner, after).Scan(&at)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, activity.ErrCursor
		}
		if err != nil {
			return nil, err
		}
		query += " AND (e.occurred_at, e.id) < (?3, ?4)"
		args = append(args, at, after)
	}
	rows, err := s.db.QueryContext(ctx, query+" ORDER BY e.occurred_at DESC, e.id DESC LIMIT ?2", args...)
	if err != nil {
		return nil, err
	}
	return collectActivity(rows)
}

func collectActivity(rows *sql.Rows) ([]activity.Event, error) {
	defer func() { _ = rows.Close() }()
	var out []activity.Event
	for rows.Next() {
		var one activity.Event
		var at string
		if err := rows.Scan(&one.ID, &at, &one.Action, &one.Outcome, &one.Person, &one.Agent, &one.Name, &one.Month,
			&one.TransactionID, &one.Date, &one.ImportID); err != nil {
			return nil, err
		}
		if err := parseTimes(timeText{at, &one.At}); err != nil {
			return nil, err
		}
		out = append(out, one)
	}
	return out, rows.Err()
}
