package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/pblumer/moolah/internal/identity"
	"github.com/pblumer/moolah/internal/settings"
)

// asAdministrator records a change that only the administrator may make. The
// check is part of the transaction, so handing over ends the right at once.
func (s *Store) asAdministrator(ctx context.Context, by, action, subject string, f func(tx *sql.Tx) error) error {
	return s.record(ctx, event{person: by, action: action, subject: subject}, func(tx *sql.Tx) error {
		if err := isAdministrator(ctx, tx, by); err != nil {
			return err
		}
		return f(tx)
	})
}

func isAdministrator(ctx context.Context, q querier, personID string) error {
	var one int
	err := q.QueryRowContext(ctx, "SELECT 1 FROM administrator WHERE person_id = ?", personID).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return identity.ErrNotAdministrator
	}
	return err
}

func (s *Store) SaveDefaults(ctx context.Context, by string, chosen settings.Defaults) error {
	return s.asAdministrator(ctx, by, "defaults.changed", "", func(tx *sql.Tx) error { return saveDefaults(ctx, tx, chosen) })
}

func (s *Store) People(ctx context.Context, by string) ([]identity.Member, error) {
	if err := isAdministrator(ctx, s.db, by); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT p.id, p.login_name, a.person_id IS NOT NULL, p.created_at,
		coalesce(s.signed_in_at, ''), coalesce(s.blocked_at, '')
		FROM person p LEFT JOIN administrator a ON a.person_id = p.id LEFT JOIN person_state s ON s.person_id = p.id
		ORDER BY p.created_at, p.id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []identity.Member{}
	for rows.Next() {
		var m identity.Member
		var created, signedIn, blocked string
		if err := rows.Scan(&m.ID, &m.LoginName, &m.Administrator, &created, &signedIn, &blocked); err != nil {
			return nil, err
		}
		if err := parseTimes(timeText{created, &m.Created}, timeText{signedIn, &m.SignedIn}, timeText{blocked, &m.Blocked}); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// timeText is a stored time and where it goes; an empty one stays zero.
type timeText struct {
	text   string
	target *time.Time
}

func parseTimes(all ...timeText) (err error) {
	for _, t := range all {
		if t.text == "" {
			continue
		}
		if *t.target, err = time.Parse(timeFormat, t.text); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) BlockPerson(ctx context.Context, by, id string, at time.Time) error {
	return s.asAdministrator(ctx, by, "person.blocked", id, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `INSERT INTO person_state (person_id, blocked_at)
			SELECT id, ? FROM person WHERE id = ? AND NOT EXISTS (SELECT 1 FROM administrator WHERE person_id = person.id)
			ON CONFLICT (person_id) DO UPDATE SET blocked_at = excluded.blocked_at WHERE blocked_at IS NULL`, stamp(at), id)
		if err := expectOne(res, err, identity.ErrPerson); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM session WHERE person_id = ?", id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE invitation SET ended_at = ? WHERE invited_by = ? AND ended_at IS NULL", stamp(at), id); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "UPDATE agent SET revoked_at = ?, version = version + 1 WHERE person_id = ? AND revoked_at IS NULL", stamp(at), id)
		return err
	})
}

func (s *Store) UnblockPerson(ctx context.Context, by, id string) error {
	return s.asAdministrator(ctx, by, "person.unblocked", id, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, "UPDATE person_state SET blocked_at = NULL WHERE person_id = ? AND blocked_at IS NOT NULL", id)
		return expectOne(res, err, identity.ErrPerson)
	})
}

func (s *Store) HandOver(ctx context.Context, by, id string) error {
	return s.asAdministrator(ctx, by, "administrator.changed", id, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE administrator SET person_id = ?1 WHERE person_id <> ?1
			AND EXISTS (SELECT 1 FROM person WHERE id = ?1)
			AND NOT EXISTS (SELECT 1 FROM person_state WHERE person_id = ?1 AND blocked_at IS NOT NULL)`, id)
		return expectOne(res, err, identity.ErrPerson)
	})
}

func (s *Store) Sessions(ctx context.Context, personID string, now, idleSince time.Time) ([]identity.Session, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, token_hash, device, door, created_at, last_seen_at, expires_at FROM session
		WHERE person_id = ? AND expires_at > ? AND last_seen_at > ? ORDER BY last_seen_at DESC, id`, personID, stamp(now), stamp(idleSince))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []identity.Session{}
	for rows.Next() {
		one := identity.Session{PersonID: personID}
		var hash []byte
		var created, seen, until string
		if err := rows.Scan(&one.ID, &hash, &one.Device, &one.Door, &created, &seen, &until); err != nil {
			return nil, err
		}
		copy(one.Token[:], hash)
		if err := parseTimes(timeText{created, &one.Created}, timeText{seen, &one.LastSeen}, timeText{until, &one.Until}); err != nil {
			return nil, err
		}
		out = append(out, one)
	}
	return out, rows.Err()
}

func (s *Store) EndSession(ctx context.Context, personID, id string) error {
	return s.change(ctx, personID, "session.ended", "success", func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, "DELETE FROM session WHERE id = ? AND person_id = ?", id, personID)
		return expectOne(res, err, identity.ErrUnknownSession)
	})
}

func (s *Store) ChangePassword(ctx context.Context, personID, oldHash, newHash string, keep identity.TokenHash) error {
	return s.change(ctx, personID, "person.password_changed", "success", func(tx *sql.Tx) error {
		// Of two changes at the same time, the second no longer knows the password.
		res, err := tx.ExecContext(ctx, "UPDATE person SET password_hash = ? WHERE id = ? AND password_hash = ?", newHash, personID, oldHash)
		if err := expectOne(res, err, identity.ErrCurrentPassword); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "DELETE FROM session WHERE person_id = ? AND token_hash <> ?", personID, keep[:])
		return err
	})
}

func (s *Store) AuditRefusedPassword(ctx context.Context, personID string) error {
	return s.change(ctx, personID, "person.password_changed", "denied", func(*sql.Tx) error { return nil })
}
