package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"time"
	"uuid"

	"github.com/pblumer/moolah/internal/identity"
)

var _ identity.Store = (*Store)(nil)

const timeFormat = "2006-01-02T15:04:05.000000Z" // fixed width: text order is time order

func stamp(t time.Time) string { return t.UTC().Format(timeFormat) }

// change runs f in a transaction and records one audit event with it.
func (s *Store) change(ctx context.Context, personID, action, outcome string, f func(tx *sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := f(tx); err != nil {
		return err
	}
	kind, actor := "system", sql.NullString{}
	if personID != "" {
		kind, actor = "person", sql.NullString{String: personID, Valid: true}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO audit_event (id, occurred_at, actor_kind, actor_id, action, outcome)
		VALUES (?, ?, ?, ?, ?, ?)`, uuid.NewV7().String(), stamp(time.Now()), kind, actor, action, outcome); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) HasPerson(ctx context.Context) (exists bool, err error) {
	err = s.db.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM person)").Scan(&exists)
	return exists, err
}

func (s *Store) CreateFirstPerson(ctx context.Context, p identity.Person, session identity.Session) error {
	return s.change(ctx, p.ID, "person.owner_created", "success", func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `INSERT INTO person (id, login_name, password_hash, created_at)
			SELECT ?, ?, ?, ? WHERE NOT EXISTS (SELECT 1 FROM person)`,
			p.ID, p.LoginName, p.PasswordHash, stamp(session.Created))
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n == 0 {
			return identity.ErrOwnerExists
		}
		return insertSession(ctx, tx, session)
	})
}

func (s *Store) PersonByLogin(ctx context.Context, loginName string) (p identity.Person, err error) {
	err = s.db.QueryRowContext(ctx, "SELECT id, login_name, password_hash FROM person WHERE login_name = ?", loginName).
		Scan(&p.ID, &p.LoginName, &p.PasswordHash)
	return p, notFound(err)
}

func (s *Store) CreateSession(ctx context.Context, session identity.Session, replaced identity.TokenHash, idleSince time.Time) error {
	return s.change(ctx, session.PersonID, "session.created", "success", func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM session WHERE token_hash = ? OR expires_at <= ? OR last_seen_at <= ?",
			replaced[:], stamp(session.Created), stamp(idleSince)); err != nil {
			return err
		}
		return insertSession(ctx, tx, session)
	})
}

func insertSession(ctx context.Context, tx *sql.Tx, s identity.Session) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO session (token_hash, person_id, created_at, last_seen_at, expires_at)
		VALUES (?, ?, ?, ?, ?)`, s.Token[:], s.PersonID, stamp(s.Created), stamp(s.LastSeen), stamp(s.Until))
	return err
}

func (s *Store) SessionByToken(ctx context.Context, t identity.TokenHash) (identity.Session, identity.Person, error) {
	var p identity.Person
	var created, seen, until string
	err := s.db.QueryRowContext(ctx, `SELECT p.id, p.login_name, p.password_hash, s.created_at, s.last_seen_at, s.expires_at
		FROM session s JOIN person p ON p.id = s.person_id WHERE s.token_hash = ?`, t[:]).
		Scan(&p.ID, &p.LoginName, &p.PasswordHash, &created, &seen, &until)
	if err != nil {
		return identity.Session{}, identity.Person{}, notFound(err)
	}
	session := identity.Session{Token: t, PersonID: p.ID}
	for _, v := range []struct {
		text   string
		target *time.Time
	}{{created, &session.Created}, {seen, &session.LastSeen}, {until, &session.Until}} {
		if *v.target, err = time.Parse(timeFormat, v.text); err != nil {
			return identity.Session{}, identity.Person{}, err
		}
	}
	return session, p, nil
}

func (s *Store) TouchSession(ctx context.Context, t identity.TokenHash, seen time.Time) error {
	_, err := s.db.ExecContext(ctx, "UPDATE session SET last_seen_at = ? WHERE token_hash = ?", stamp(seen), t[:])
	return err
}

func (s *Store) DeleteSession(ctx context.Context, t identity.TokenHash, personID string) error {
	return s.change(ctx, personID, "session.ended", "success", func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "DELETE FROM session WHERE token_hash = ? AND person_id = ?", t[:], personID)
		return err
	})
}

func (s *Store) DeleteSessions(ctx context.Context, personID string) error {
	return s.change(ctx, personID, "session.all_ended", "success", func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "DELETE FROM session WHERE person_id = ?", personID)
		return err
	})
}

func (s *Store) SetPassword(ctx context.Context, personID, hash string) error {
	return s.change(ctx, "", "person.password_reset", "success", func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "UPDATE person SET password_hash = ? WHERE id = ?", hash, personID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM session WHERE person_id = ?", personID)
		return err
	})
}

func (s *Store) AuditRefusedSignIn(ctx context.Context) error {
	return s.change(ctx, "", "session.created", "denied", func(*sql.Tx) error { return nil })
}

func notFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return identity.ErrNotFound
	}
	return err
}
