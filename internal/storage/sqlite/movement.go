package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"uuid"

	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/money"
	"github.com/pblumer/moolah/internal/space"
)

// linked joins the newest link l of entry e that was not ended, and the entry o
// on its other side. active tells whether both sides are current.
const (
	linked = `movement_link l JOIN entry o ON o.id = CASE WHEN l.sent_id = e.id THEN l.received_id ELSE l.sent_id END
		WHERE (l.sent_id = e.id OR l.received_id = e.id) AND l.ended_at IS NULL`
	active = "NOT EXISTS (SELECT 1 FROM entry r WHERE r.reverses_id IN (l.sent_id, l.received_id))"
)

// PostPair changes two spaces at once. before is an active link that ends,
// after a new one; either can be nil. The operation belongs to the own space.
func (s *Store) PostPair(ctx context.Context, op ledger.Operation, action string, own, other ledger.Change, before, after *ledger.Pair) (string, error) {
	pair := after
	if pair == nil {
		pair = before
	}
	return s.once(ctx, own.Scope, op, action, pair.Own, func(tx *sql.Tx) error {
		if before != nil {
			res, err := tx.ExecContext(ctx, `UPDATE movement_link AS l SET ended_by = ?, ended_at = ?
				WHERE ended_at IS NULL AND ((sent_id = ? AND received_id = ?) OR (sent_id = ? AND received_id = ?)) AND `+active,
				own.Scope.PersonID(), now(), before.Own, before.Other, before.Other, before.Own)
			if err := expectOne(res, err, ledger.ErrReversed); err != nil {
				return err
			}
		}
		for i, change := range []ledger.Change{own, other} {
			for j, e := range change.Entries {
				if err := insertEntry(ctx, tx, change.Scope, e); err != nil {
					return err
				}
				a := action
				if j < len(change.Entries)-1 {
					a = "entry.reversed"
				} else if i == 0 {
					break // once adds its event
				}
				if err := insertEvent(ctx, tx, event{person: change.Scope.PersonID(), agent: change.Scope.AgentID(), action: a, space: change.Scope.SpaceID(), subject: e.ID}); err != nil {
					return err
				}
			}
		}
		if len(other.Entries) == 0 {
			if err := insertEvent(ctx, tx, event{person: other.Scope.PersonID(), agent: other.Scope.AgentID(), action: action, space: other.Scope.SpaceID(), subject: pair.Other}); err != nil {
				return err
			}
		}
		if after == nil {
			return nil
		}
		return insertLink(ctx, tx, own.Scope, other.Scope, *after)
	})
}

func insertLink(ctx context.Context, tx *sql.Tx, own, other space.Scope, p ledger.Pair) error {
	var kind ledger.EntryKind
	var current, taken bool
	for _, side := range []struct {
		scope space.Scope
		id    string
	}{{other, p.Other}, {own, p.Own}} { // ends with the own kind
		if err := tx.QueryRowContext(ctx, "SELECT e.kind, "+currentEntry+", EXISTS (SELECT 1 FROM "+linked+" AND "+active+
			") FROM entry e WHERE e.space_id = ? AND e.id = ?", side.scope.SpaceID(), side.id).Scan(&kind, &current, &taken); err != nil {
			return noEntry(err)
		}
		if !current || taken {
			return ledger.ErrReversed
		}
	}
	sent, received := p.Own, p.Other
	if kind == ledger.Received {
		sent, received = received, sent
	}
	_, err := tx.ExecContext(ctx, "INSERT INTO movement_link (id, sent_id, received_id, created_by, created_at) VALUES (?, ?, ?, ?, ?)",
		uuid.NewV7().String(), sent, received, own.PersonID(), now())
	return err
}

// Link returns nil if there is none. It tells about another space, so the
// service must ask for access before passing anything on.
func (s *Store) Link(ctx context.Context, scope space.Scope, entryID string) (*ledger.Link, error) {
	var l ledger.Link
	err := s.db.QueryRowContext(ctx, "SELECT o.space_id, o.id, "+active+" FROM entry e, "+linked+
		" AND e.space_id = ? AND e.id = ? ORDER BY l.created_at DESC, l.id DESC LIMIT 1", scope.SpaceID(), entryID).
		Scan(&l.SpaceID, &l.EntryID, &l.Active)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &l, nil
}

// OpenMovements returns current movements without an active link, first those
// with the same amount, then the closest dates.
func (s *Store) OpenMovements(ctx context.Context, scope space.Scope, kind ledger.EntryKind, near ledger.Date, amount money.Amount, limit int) ([]ledger.Entry, error) {
	return s.entriesWhere(ctx, scope, `SELECT e.id FROM entry e JOIN posting p ON p.entry_id = e.id AND p.position = 0
		WHERE e.space_id = ? AND e.kind = ? AND `+currentEntry+" AND NOT EXISTS (SELECT 1 FROM "+linked+" AND "+active+`)
		ORDER BY abs(p.minor) = ? AND p.currency = ? DESC, abs(julianday(e.date) - julianday(?)), e.id LIMIT ?`,
		scope.SpaceID(), kind, amount.Minor(), amount.Currency(), near, limit)
}

// MovementSums adds up a period by kind: what was sent is positive.
func (s *Store) MovementSums(ctx context.Context, scope space.Scope, from, to ledger.Date) (map[string][]money.Amount, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT e.kind, sum(p.minor), p.currency, p.scale
		FROM entry e CROSS JOIN posting p ON p.entry_id = e.id JOIN account a ON a.id = p.account_id
		WHERE e.space_id = ? AND e.date BETWEEN ? AND ? AND a.kind = 'clearing' AND e.kind IN ('sent', 'received')
		GROUP BY e.kind, p.currency, p.scale ORDER BY p.currency`, scope.SpaceID(), from, to)
	return collectAmounts(rows, err)
}

func (s *Store) InnerMovements(ctx context.Context, scope space.Scope, among []space.Scope, from, to ledger.Date) ([]ledger.DatedPosting, error) {
	spaces := make([]string, len(among))
	for i, one := range among {
		spaces[i] = one.SpaceID()
	}
	ids, err := json.Marshal(spaces)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT p.account_id, p.minor, p.currency, p.scale, e.kind, e.date
		FROM entry e CROSS JOIN posting p ON p.entry_id = e.id JOIN account a ON a.id = p.account_id
		WHERE e.space_id = ? AND e.date BETWEEN ? AND ? AND a.kind = 'clearing' AND e.kind IN ('sent', 'received')
		AND `+currentEntry+` AND EXISTS (SELECT 1 FROM `+linked+" AND "+active+`
			AND o.date BETWEEN ? AND ? AND o.space_id IN (SELECT value FROM json_each(?))
			AND EXISTS (SELECT 1 FROM posting q JOIN account b ON b.id = q.account_id
				WHERE q.entry_id = o.id AND b.kind = 'clearing' AND q.minor = -p.minor AND q.currency = p.currency))
		ORDER BY e.date, e.id`, scope.SpaceID(), from, to, from, to, string(ids))
	return datedPostings(rows, err)
}
