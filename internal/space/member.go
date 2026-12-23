package space

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"time"
	"uuid"
)

// InvitationLifetime is how long somebody can join with a link.
const InvitationLifetime = 7 * 24 * time.Hour

var (
	// ErrInvitation is the same for a link that is invented, used, withdrawn
	// or expired, or whose sender may no longer invite.
	ErrInvitation = errors.New("the invitation is wrong, used, withdrawn or expired")
	// ErrAlreadyMember leaves the invitation open for somebody else.
	ErrAlreadyMember = errors.New("already a member of this space")
	ErrNoMember      = errors.New("no such member")
	// ErrLastOwner keeps every space in the hands of somebody who can sign in.
	ErrLastOwner = errors.New("the space needs another owner first")
)

// Member is somebody in a space, as the other members see them.
type Member struct {
	PersonID, LoginName string
	Role                Role
	Since               time.Time
}

// InvitationHash is what the store knows of the token in a link.
type InvitationHash [sha256.Size]byte

// HashInvitation needs no salt or cost: tokens are random and 256 bits long.
func HashInvitation(token string) InvitationHash { return sha256.Sum256([]byte(token)) }

// Invitation lets one person join a shared space, see ADR-0017.
type Invitation struct {
	ID               string
	Role             Role
	InvitedBy        string // login name
	Created, Expires time.Time
}

// Offer is what somebody with a valid link learns before joining.
type Offer struct {
	InvitationID, SpaceName string
	Role                    Role
	InvitedBy               string // login name
	Expires                 time.Time
	// The suggestions of the instance for a new person; zero if nobody chose.
	Currency             string
	FiscalYearStartMonth int
}

// MemberStore persists members and invitations. Everything that needs an
// owner is checked again in the transaction of the change, because the role
// can have changed since the Scope was granted.
type MemberStore interface {
	Members(ctx context.Context, scope Scope) ([]Member, error)
	// ChangeRole returns ErrNoMember, or ErrLastOwner if no owner who can sign
	// in would be left. Somebody who is no longer an owner has no open
	// invitations.
	ChangeRole(ctx context.Context, scope Scope, personID string, role Role, at time.Time) error
	// RemoveMember also ends what the person left behind in the space: grants
	// and open proposals of their agents, and open invitations. It fails like
	// ChangeRole. Everybody may remove themselves.
	RemoveMember(ctx context.Context, scope Scope, personID string, at time.Time) error

	// CreateInvitation returns ErrMember for a private space.
	CreateInvitation(ctx context.Context, scope Scope, i Invitation, hash InvitationHash) error
	// Invitations returns the open ones.
	Invitations(ctx context.Context, scope Scope, at time.Time) ([]Invitation, error)
	WithdrawInvitation(ctx context.Context, scope Scope, id string, at time.Time) error
	// Offer returns ErrInvitation unless somebody could join at this moment.
	Offer(ctx context.Context, hash InvitationHash, at time.Time) (Offer, error)
	// Join uses up the invitation and returns the ID of the space.
	Join(ctx context.Context, personID string, hash InvitationHash, at time.Time) (string, error)
}

// Members returns everybody in the space, those who joined first at the top.
func (s *Service) Members(ctx context.Context, scope Scope) ([]Member, error) {
	if !scope.CanAsPerson(View) {
		return nil, ErrForbidden
	}
	return s.store.Members(ctx, scope)
}

// ChangeRole gives a member another role; agents of the member lose what the
// member loses at once.
func (s *Service) ChangeRole(ctx context.Context, scope Scope, personID string, role Role) error {
	if !scope.CanAsPerson(Manage) {
		return ErrForbidden
	}
	if capabilities[role] == nil {
		return ErrMember
	}
	return s.store.ChangeRole(ctx, scope, personID, role, s.now())
}

// RemoveMember ends the access of a person and their agents. What they
// recorded stays, with their name.
func (s *Service) RemoveMember(ctx context.Context, scope Scope, personID string) error {
	if !scope.CanAsPerson(Manage) {
		return ErrForbidden
	}
	return s.store.RemoveMember(ctx, scope, personID, s.now())
}

// Leave ends the own membership.
func (s *Service) Leave(ctx context.Context, scope Scope) error {
	if !scope.CanAsPerson(View) {
		return ErrForbidden
	}
	return s.store.RemoveMember(ctx, scope, scope.personID, s.now())
}

// Invite creates an invitation and returns the token for its link, which is
// not stored.
func (s *Service) Invite(ctx context.Context, scope Scope, role Role) (token string, err error) {
	if !scope.CanAsPerson(Manage) {
		return "", ErrForbidden
	}
	if capabilities[role] == nil {
		return "", ErrMember
	}
	raw := make([]byte, 32)
	_, _ = rand.Read(raw) // never fails; see crypto/rand
	token = base64.RawURLEncoding.EncodeToString(raw)
	now := s.now()
	i := Invitation{ID: uuid.NewV7().String(), Role: role, Created: now, Expires: now.Add(InvitationLifetime)}
	if err := s.store.CreateInvitation(ctx, scope, i, HashInvitation(token)); err != nil {
		return "", err
	}
	return token, nil
}

// Invitations returns those that somebody can still use.
func (s *Service) Invitations(ctx context.Context, scope Scope) ([]Invitation, error) {
	if !scope.CanAsPerson(Manage) {
		return nil, ErrForbidden
	}
	return s.store.Invitations(ctx, scope, s.now())
}

// Withdraw ends an open invitation of any owner of the space.
func (s *Service) Withdraw(ctx context.Context, scope Scope, id string) error {
	if !scope.CanAsPerson(Manage) {
		return ErrForbidden
	}
	return s.store.WithdrawInvitation(ctx, scope, id, s.now())
}

// Offer tells whoever has a valid link what it is for.
func (s *Service) Offer(ctx context.Context, token string) (Offer, error) {
	return s.store.Offer(ctx, HashInvitation(token), s.now())
}

// Join lets a person into the space of an invitation and returns its ID.
// Somebody without an account uses identity.Service.Join.
func (s *Service) Join(ctx context.Context, personID, token string) (string, error) {
	return s.store.Join(ctx, personID, HashInvitation(token), s.now())
}
