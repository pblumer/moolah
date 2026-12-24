package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
	"uuid"

	"github.com/pblumer/moolah/internal/activity"
	"github.com/pblumer/moolah/internal/identity"
	"github.com/pblumer/moolah/internal/settings"
	"github.com/pblumer/moolah/internal/space"
)

var _ identity.Store = (*Store)(nil)

const timeFormat = "2006-01-02T15:04:05.000000Z" // fixed width: text order is time order

func stamp(t time.Time) string { return t.UTC().Format(timeFormat) }

// event describes a change for the audit trail. Without a person, the program
// itself is the actor.
type event struct {
	person, action string
	agent          string // acts for its person if set
	outcome        string // "success" if empty
	space, subject string // IDs, if any
}

func (s *Store) change(ctx context.Context, personID, action, outcome string, f func(tx *sql.Tx) error) error {
	return s.record(ctx, event{person: personID, action: action, outcome: outcome}, f)
}

// record runs f in a transaction and adds the audit event to it.
func (s *Store) record(ctx context.Context, e event, f func(tx *sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := f(tx); err != nil {
		return err
	}
	if err := insertEvent(ctx, tx, e); err != nil {
		return err
	}
	return tx.Commit()
}

func insertEvent(ctx context.Context, tx *sql.Tx, e event) error {
	kind, actor := "system", e.person
	if e.person != "" {
		kind = "person"
	}
	if e.agent != "" {
		kind, actor = "agent", e.agent
	}
	if e.outcome == "" {
		e.outcome = "success"
	}
	if !activity.Known(e.action, e.outcome) {
		return fmt.Errorf("the pages have no text for %s with the outcome %s", e.action, e.outcome)
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO audit_event
		(id, occurred_at, actor_kind, actor_id, action, outcome, space_id, subject_id)
		VALUES (?, ?, ?, nullif(?, ''), ?, ?, nullif(?, ''), nullif(?, ''))`,
		uuid.NewV7().String(), stamp(time.Now()), kind, actor, e.action, e.outcome, e.space, e.subject)
	return err
}

func (s *Store) HasPerson(ctx context.Context) (exists bool, err error) {
	err = s.db.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM person)").Scan(&exists)
	return exists, err
}

func (s *Store) CreateFirstPerson(ctx context.Context, p identity.Person, session identity.Session, chosen settings.Settings, first space.Space) error {
	return s.record(ctx, event{person: p.ID, action: "person.owner_created", space: first.ID}, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `INSERT INTO person (id, login_name, password_hash, created_at, locale, time_zone)
			SELECT ?, ?, ?, ?, ?, ? WHERE NOT EXISTS (SELECT 1 FROM person)`,
			p.ID, p.LoginName, p.PasswordHash, stamp(session.Created), p.Locale, p.TimeZone)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n == 0 {
			return identity.ErrOwnerExists
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO administrator (singleton, person_id) VALUES (1, ?)", p.ID); err != nil {
			return err
		}
		if err := saveDefaults(ctx, tx, settings.Defaults{Currency: chosen.Currency, FiscalYearStartMonth: chosen.FiscalYearStartMonth}); err != nil {
			return err
		}
		if err := insertSpace(ctx, tx, p.ID, first); err != nil {
			return err
		}
		return insertSession(ctx, tx, session)
	})
}

func (s *Store) CreateInvited(ctx context.Context, p identity.Person, session identity.Session, first space.Space, invitation space.InvitationHash) error {
	return s.record(ctx, event{person: p.ID, action: "person.created", space: first.ID}, func(tx *sql.Tx) error {
		if err := insertPerson(ctx, tx, p, session.Created); err != nil {
			return err
		}
		if err := insertSpace(ctx, tx, p.ID, first); err != nil {
			return err
		}
		if _, err := join(ctx, tx, p.ID, invitation, session.Created); err != nil {
			return err
		}
		return insertSession(ctx, tx, session)
	})
}

func insertPerson(ctx context.Context, tx *sql.Tx, p identity.Person, at time.Time) error {
	res, err := tx.ExecContext(ctx, `INSERT INTO person (id, login_name, password_hash, created_at, locale, time_zone)
		VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT (login_name) DO NOTHING`,
		p.ID, p.LoginName, p.PasswordHash, stamp(at), p.Locale, p.TimeZone)
	return expectOne(res, err, identity.ErrNameTaken)
}

func (s *Store) PersonByLogin(ctx context.Context, loginName string) (p identity.Person, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT id, login_name, password_hash, locale, time_zone, theme, scheme,
		EXISTS (SELECT 1 FROM administrator WHERE person_id = person.id) FROM person WHERE login_name = ?`, loginName).
		Scan(&p.ID, &p.LoginName, &p.PasswordHash, &p.Locale, &p.TimeZone, &p.Appearance.Theme, &p.Appearance.Scheme, &p.Administrator)
	return p, notFound(err)
}

func (s *Store) PersonByID(ctx context.Context, id string) (p identity.Person, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT id, login_name, password_hash, locale, time_zone, theme, scheme,
		EXISTS (SELECT 1 FROM administrator WHERE person_id = person.id) FROM person WHERE id = ?`, id).
		Scan(&p.ID, &p.LoginName, &p.PasswordHash, &p.Locale, &p.TimeZone, &p.Appearance.Theme, &p.Appearance.Scheme, &p.Administrator)
	return p, notFound(err)
}

func (s *Store) CreateSession(ctx context.Context, session identity.Session, passwordHash string, replaced identity.TokenHash, idleSince time.Time) error {
	return s.record(ctx, event{person: session.PersonID, action: "session.created", subject: session.ID}, func(tx *sql.Tx) error {
		var current, blocked bool
		if err := tx.QueryRowContext(ctx, `SELECT p.password_hash = ?, s.blocked_at IS NOT NULL
			FROM person p LEFT JOIN person_state s ON s.person_id = p.id WHERE p.id = ?`, passwordHash, session.PersonID).Scan(&current, &blocked); err != nil {
			return err
		}
		if !current {
			return identity.ErrCredentials
		}
		if blocked {
			return identity.ErrBlocked
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM session WHERE token_hash = ? OR expires_at <= ? OR last_seen_at <= ?",
			replaced[:], stamp(session.Created), stamp(idleSince)); err != nil {
			return err
		}
		return insertSession(ctx, tx, session)
	})
}

func insertSession(ctx context.Context, tx *sql.Tx, s identity.Session) error {
	if _, err := tx.ExecContext(ctx, `INSERT INTO session (token_hash, person_id, created_at, last_seen_at, expires_at, id, device, door)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, s.Token[:], s.PersonID, stamp(s.Created), stamp(s.LastSeen), stamp(s.Until), s.ID, s.Device, s.Door); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO person_state (person_id, signed_in_at) VALUES (?, ?)
		ON CONFLICT (person_id) DO UPDATE SET signed_in_at = excluded.signed_in_at`, s.PersonID, stamp(s.Created))
	return err
}

func (s *Store) SessionByToken(ctx context.Context, t identity.TokenHash) (identity.Session, identity.Person, error) {
	var p identity.Person
	session := identity.Session{Token: t}
	var created, seen, until string
	err := s.db.QueryRowContext(ctx, `SELECT p.id, p.login_name, p.password_hash, p.locale, p.time_zone, p.theme, p.scheme,
		EXISTS (SELECT 1 FROM administrator WHERE person_id = p.id), s.id, s.device, s.door, s.created_at, s.last_seen_at, s.expires_at
		FROM session s JOIN person p ON p.id = s.person_id WHERE s.token_hash = ?`, t[:]).
		Scan(&p.ID, &p.LoginName, &p.PasswordHash, &p.Locale, &p.TimeZone, &p.Appearance.Theme, &p.Appearance.Scheme,
			&p.Administrator, &session.ID, &session.Device, &session.Door, &created, &seen, &until)
	if err != nil {
		return identity.Session{}, identity.Person{}, notFound(err)
	}
	session.PersonID = p.ID
	if err := parseTimes(timeText{created, &session.Created}, timeText{seen, &session.LastSeen}, timeText{until, &session.Until}); err != nil {
		return identity.Session{}, identity.Person{}, err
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
	return s.record(ctx, event{action: "person.password_reset", subject: personID}, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "UPDATE person SET password_hash = ? WHERE id = ?", hash, personID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM session WHERE person_id = ?", personID)
		return err
	})
}

func (s *Store) Settings(ctx context.Context, personID string) (out settings.Settings, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT p.locale, p.time_zone, coalesce(d.currency, ''), coalesce(d.fiscal_year_start_month, 0)
		FROM person p LEFT JOIN instance_default d ON d.singleton = 1 WHERE p.id = ?`, personID).
		Scan(&out.Locale, &out.TimeZone, &out.Currency, &out.FiscalYearStartMonth)
	return out, notFound(err)
}

func (s *Store) SaveSettings(ctx context.Context, personID string, chosen settings.Personal) error {
	return s.change(ctx, personID, "settings.changed", "success", func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE person SET locale = ?, time_zone = ? WHERE id = ?", chosen.Locale, chosen.TimeZone, personID)
		return err
	})
}

func (s *Store) SaveAppearance(ctx context.Context, personID string, chosen settings.Appearance) error {
	return s.change(ctx, personID, "appearance.changed", "success", func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE person SET theme = ?, scheme = ? WHERE id = ?", chosen.Theme, chosen.Scheme, personID)
		return err
	})
}

func saveDefaults(ctx context.Context, tx *sql.Tx, chosen settings.Defaults) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO instance_default (singleton, currency, fiscal_year_start_month) VALUES (1, ?, ?)
		ON CONFLICT (singleton) DO UPDATE SET currency = excluded.currency, fiscal_year_start_month = excluded.fiscal_year_start_month`,
		chosen.Currency, chosen.FiscalYearStartMonth)
	return err
}

func (s *Store) AuditRefusedSignIn(ctx context.Context, personID string) error {
	return s.record(ctx, event{action: "session.created", outcome: "denied", subject: personID}, func(*sql.Tx) error { return nil })
}

func notFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return identity.ErrNotFound
	}
	return err
}
