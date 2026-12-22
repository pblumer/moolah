package identity

import (
	"context"
	"errors"
	"time"
	"unicode/utf8"

	"github.com/pblumer/moolah/internal/settings"
)

var (
	// ErrNotAdministrator refuses what only the administrator may do.
	ErrNotAdministrator = errors.New("only the administrator may do this")
	// ErrPerson also covers that the administrator cannot be blocked.
	ErrPerson = errors.New("not possible for this person")
	// ErrBlocked is told only to somebody who knows the password.
	ErrBlocked = errors.New("the administrator blocked this person")
	// ErrUnknownSession also covers sessions of other people.
	ErrUnknownSession = errors.New("no such session")
	// ErrCurrentPassword means that the old password is wrong.
	ErrCurrentPassword = errors.New("the current password is wrong")
)

// Member is a person as the administrator sees them: nothing about their
// spaces. See ADR-0017.
type Member struct {
	ID            string
	LoginName     string
	Administrator bool
	Created       time.Time
	SignedIn      time.Time // zero if never
	Blocked       time.Time // zero if not
}

// Sessions returns the sessions of a person that are still valid, the last
// used first.
func (s *Service) Sessions(ctx context.Context, p Person) ([]Session, error) {
	now := s.now()
	return s.store.Sessions(ctx, p.ID, now, now.Add(-SessionIdle))
}

// IsCurrent reports whether a token belongs to a session.
func (s Session) IsCurrent(token string) bool { return s.Token == hashToken(token) }

// EndSession ends one session of the person.
func (s *Service) EndSession(ctx context.Context, p Person, id string) error {
	return s.store.EndSession(ctx, p.ID, id)
}

// ChangePassword needs the current password and ends all other sessions of the
// person. Guesses count like those at the sign-in, so that an open browser is
// no way around the limit.
func (s *Service) ChangePassword(ctx context.Context, p Person, token, current, next string) error {
	if err := checkPassword(next); err != nil {
		return err
	}
	if wait := s.limiter.Take(p.LoginName, s.now()); wait > 0 {
		return RateError{wait}
	}
	if utf8.RuneCountInString(current) > maxPasswordLength {
		current = ""
	}
	match, err := verifyPassword(p.PasswordHash, current)
	if err != nil {
		return err
	}
	if !match {
		return errors.Join(ErrCurrentPassword, s.store.AuditRefusedPassword(context.WithoutCancel(ctx), p.ID))
	}
	if err := s.store.ChangePassword(ctx, p.ID, p.PasswordHash, hashPassword(next), hashToken(token)); err != nil {
		return err
	}
	s.limiter.Clear(p.LoginName)
	return nil
}

// SaveDefaults changes what is suggested for new spaces and people.
func (s *Service) SaveDefaults(ctx context.Context, by Person, chosen settings.Defaults) error {
	if err := chosen.Validate(); err != nil {
		return err
	}
	return s.store.SaveDefaults(ctx, by.ID, chosen)
}

// People returns everybody, oldest first.
func (s *Service) People(ctx context.Context, by Person) ([]Member, error) {
	return s.store.People(ctx, by.ID)
}

// Block ends the sessions and agents of a person, and they cannot sign in.
// Nothing is deleted. The agents stay revoked after Unblock.
func (s *Service) Block(ctx context.Context, by Person, id string) error {
	return s.store.BlockPerson(ctx, by.ID, id, s.now())
}

// Unblock lets the person sign in again.
func (s *Service) Unblock(ctx context.Context, by Person, id string) error {
	return s.store.UnblockPerson(ctx, by.ID, id)
}

// HandOver makes somebody else the administrator.
func (s *Service) HandOver(ctx context.Context, by Person, id string) error {
	return s.store.HandOver(ctx, by.ID, id)
}
