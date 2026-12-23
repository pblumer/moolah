package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/pblumer/moolah/internal/space"
)

func (s *Store) Members(ctx context.Context, scope space.Scope) ([]space.Member, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT p.id, p.login_name, m.role, m.created_at FROM membership m JOIN person p ON p.id = m.person_id
		WHERE m.space_id = ? ORDER BY m.created_at, p.id`, scope.SpaceID())
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []space.Member{}
	for rows.Next() {
		var m space.Member
		var since string
		if err := rows.Scan(&m.PersonID, &m.LoginName, &m.Role, &since); err != nil {
			return nil, err
		}
		if err := parseTimes(timeText{since, &m.Since}); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// asMember records a change by somebody who still has the role now. The first
// statement changes nothing, but it makes other changes wait, so that what
// follows sees the result of the one before.
func (s *Store) asMember(ctx context.Context, scope space.Scope, needsOwner bool, action, subject string, f func(tx *sql.Tx) error) error {
	return s.record(ctx, event{person: scope.PersonID(), action: action, space: scope.SpaceID(), subject: subject}, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, "UPDATE membership SET created_at = created_at WHERE space_id = ? AND person_id = ? AND (role = 'owner' OR NOT ?)",
			scope.SpaceID(), scope.PersonID(), needsOwner)
		if err := expectOne(res, err, space.ErrForbidden); err != nil {
			return err
		}
		return f(tx)
	})
}

// losesRole checks that a member can lose their role, or get another.
func losesRole(ctx context.Context, tx *sql.Tx, spaceID, personID string) error {
	var last bool
	err := tx.QueryRowContext(ctx, `SELECT m.role = 'owner' AND NOT EXISTS (SELECT 1 FROM membership o
		LEFT JOIN person_state s ON s.person_id = o.person_id
		WHERE o.space_id = m.space_id AND o.person_id <> m.person_id AND o.role = 'owner' AND s.blocked_at IS NULL)
		FROM membership m WHERE m.space_id = ? AND m.person_id = ?`, spaceID, personID).Scan(&last)
	if errors.Is(err, sql.ErrNoRows) {
		return space.ErrNoMember
	}
	if err == nil && last {
		return space.ErrLastOwner
	}
	return err
}

func (s *Store) ChangeRole(ctx context.Context, scope space.Scope, personID string, role space.Role, at time.Time) error {
	return s.asMember(ctx, scope, true, "space.role_changed", personID, func(tx *sql.Tx) error {
		if role != space.Owner {
			if err := losesRole(ctx, tx, scope.SpaceID(), personID); err != nil {
				return err
			}
			if err := endInvitations(ctx, tx, scope.SpaceID(), personID, at); err != nil {
				return err
			}
		}
		res, err := tx.ExecContext(ctx, "UPDATE membership SET role = ? WHERE space_id = ? AND person_id = ?", role, scope.SpaceID(), personID)
		return expectOne(res, err, space.ErrNoMember)
	})
}

func (s *Store) RemoveMember(ctx context.Context, scope space.Scope, personID string, at time.Time) error {
	self := personID == scope.PersonID()
	action := "space.member_removed"
	if self {
		action = "space.left"
	}
	return s.asMember(ctx, scope, !self, action, personID, func(tx *sql.Tx) error {
		if err := losesRole(ctx, tx, scope.SpaceID(), personID); err != nil {
			return err
		}
		if err := endInvitations(ctx, tx, scope.SpaceID(), personID, at); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE proposal SET decision = 'refused', decided_by = ?1, decided_at = ?2
			WHERE space_id = ?3 AND agent_id IN (SELECT id FROM agent WHERE person_id = ?4) AND decision IS NULL AND expires_at > ?2
			AND NOT EXISTS (SELECT 1 FROM operation o WHERE o.space_id = proposal.space_id AND o.id = proposal.operation_id)`,
			scope.PersonID(), stamp(at), scope.SpaceID(), personID); err != nil {
			return err
		}
		// Without this, their agents would be back if the person ever joined again.
		for _, statement := range []string{
			`UPDATE agent SET version = version + 1 WHERE person_id = ?2 AND revoked_at IS NULL
				AND EXISTS (SELECT 1 FROM agent_grant g WHERE g.agent_id = agent.id AND g.space_id = ?1)`,
			"DELETE FROM agent_grant_account WHERE space_id = ?1 AND agent_id IN (SELECT id FROM agent WHERE person_id = ?2)",
			"DELETE FROM agent_grant WHERE space_id = ?1 AND agent_id IN (SELECT id FROM agent WHERE person_id = ?2)",
			"DELETE FROM membership WHERE space_id = ?1 AND person_id = ?2",
		} {
			if _, err := tx.ExecContext(ctx, statement, scope.SpaceID(), personID); err != nil {
				return err
			}
		}
		return nil
	})
}

func endInvitations(ctx context.Context, tx *sql.Tx, spaceID, personID string, at time.Time) error {
	_, err := tx.ExecContext(ctx, "UPDATE invitation SET ended_at = ? WHERE space_id = ? AND invited_by = ? AND ended_at IS NULL",
		stamp(at), spaceID, personID)
	return err
}

func (s *Store) CreateInvitation(ctx context.Context, scope space.Scope, i space.Invitation, hash space.InvitationHash) error {
	return s.asMember(ctx, scope, true, "invitation.created", i.ID, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `INSERT INTO invitation (id, space_id, role, token_hash, invited_by, created_at, expires_at)
			SELECT ?, id, ?, ?, ?, ?, ? FROM space WHERE id = ? AND kind = 'shared'`,
			i.ID, i.Role, hash[:], scope.PersonID(), stamp(i.Created), stamp(i.Expires), scope.SpaceID())
		return expectOne(res, err, space.ErrMember)
	})
}

// openInvitation needs the time as its only parameter. Whoever invited must
// still be an owner who can sign in.
const openInvitation = ` invitation.ended_at IS NULL AND invitation.expires_at > ?
	AND EXISTS (SELECT 1 FROM membership m LEFT JOIN person_state s ON s.person_id = m.person_id
		WHERE m.space_id = invitation.space_id AND m.person_id = invitation.invited_by AND m.role = 'owner' AND s.blocked_at IS NULL)`

func (s *Store) Invitations(ctx context.Context, scope space.Scope, at time.Time) ([]space.Invitation, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT invitation.id, invitation.role, p.login_name, invitation.created_at, invitation.expires_at
		FROM invitation JOIN person p ON p.id = invitation.invited_by
		WHERE`+openInvitation+" AND invitation.space_id = ? ORDER BY invitation.created_at, invitation.id", stamp(at), scope.SpaceID())
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []space.Invitation{}
	for rows.Next() {
		var i space.Invitation
		var created, expires string
		if err := rows.Scan(&i.ID, &i.Role, &i.InvitedBy, &created, &expires); err != nil {
			return nil, err
		}
		if err := parseTimes(timeText{created, &i.Created}, timeText{expires, &i.Expires}); err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

func (s *Store) WithdrawInvitation(ctx context.Context, scope space.Scope, id string, at time.Time) error {
	return s.asMember(ctx, scope, true, "invitation.withdrawn", id, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, "UPDATE invitation SET ended_at = ? WHERE id = ? AND space_id = ? AND ended_at IS NULL",
			stamp(at), id, scope.SpaceID())
		return expectOne(res, err, space.ErrInvitation)
	})
}

func (s *Store) Offer(ctx context.Context, hash space.InvitationHash, at time.Time) (o space.Offer, err error) {
	var expires string
	err = s.db.QueryRowContext(ctx, `SELECT invitation.id, sp.name, invitation.role, p.login_name, invitation.expires_at,
		coalesce(d.currency, ''), coalesce(d.fiscal_year_start_month, 0)
		FROM invitation JOIN space sp ON sp.id = invitation.space_id JOIN person p ON p.id = invitation.invited_by
		LEFT JOIN instance_default d ON d.singleton = 1
		WHERE`+openInvitation+" AND invitation.token_hash = ?", stamp(at), hash[:]).
		Scan(&o.InvitationID, &o.SpaceName, &o.Role, &o.InvitedBy, &expires, &o.Currency, &o.FiscalYearStartMonth)
	if errors.Is(err, sql.ErrNoRows) {
		return space.Offer{}, space.ErrInvitation
	}
	if err != nil {
		return space.Offer{}, err
	}
	return o, parseTimes(timeText{expires, &o.Expires})
}

func (s *Store) Join(ctx context.Context, personID string, hash space.InvitationHash, at time.Time) (spaceID string, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()
	if spaceID, err = join(ctx, tx, personID, hash, at); err != nil {
		return "", err
	}
	return spaceID, tx.Commit()
}

// join uses up the invitation, records it and returns the space. Of two at
// the same time, the second finds it ended.
func join(ctx context.Context, tx *sql.Tx, personID string, hash space.InvitationHash, at time.Time) (string, error) {
	var id, spaceID string
	var role space.Role
	err := tx.QueryRowContext(ctx, "UPDATE invitation SET ended_at = ?, joined_by = ? WHERE"+openInvitation+
		" AND token_hash = ? RETURNING id, space_id, role", stamp(at), personID, stamp(at), hash[:]).Scan(&id, &spaceID, &role)
	if errors.Is(err, sql.ErrNoRows) {
		return "", space.ErrInvitation
	}
	if err != nil {
		return "", err
	}
	res, err := tx.ExecContext(ctx, "INSERT INTO membership (space_id, person_id, role, created_at) VALUES (?, ?, ?, ?) ON CONFLICT DO NOTHING",
		spaceID, personID, role, stamp(at))
	if err := expectOne(res, err, space.ErrAlreadyMember); err != nil {
		return "", err
	}
	return spaceID, insertEvent(ctx, tx, event{person: personID, action: "space.joined", space: spaceID, subject: id})
}
