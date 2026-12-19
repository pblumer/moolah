// Package space separates finances into private and shared spaces and decides
// who may do what in them. See ADR-0004.
package space

import (
	"context"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
	"uuid"

	"github.com/pblumer/moolah/internal/money"
)

const maxNameLength = 64

var (
	// ErrNotFound deliberately also covers spaces of other people.
	ErrNotFound  = errors.New("no such space")
	ErrForbidden = errors.New("the role in this space does not allow this")
	ErrInvalid   = errors.New("the space needs a name, kind, currency and first month")
	ErrConflict  = errors.New("the space was changed meanwhile")
	ErrMember    = errors.New("not possible for this space, person or role")
)

// Kind says whether a space can have several members.
type Kind string

const (
	Private Kind = "private"
	Shared  Kind = "shared"
)

// Role is what a member is in one space.
type Role string

const (
	Owner    Role = "owner"
	Editor   Role = "editor"
	Reviewer Role = "reviewer"
	Viewer   Role = "viewer"
)

// Capability is what a use case needs.
type Capability int

const (
	View    Capability = iota + 1
	Prepare            // prepare an import for somebody who may book it
	Post               // record and reverse entries
	Manage
)

var capabilities = map[Role][]Capability{
	Owner:    {View, Prepare, Post, Manage},
	Editor:   {View, Prepare, Post},
	Reviewer: {View, Prepare},
	Viewer:   {View},
}

func (r Role) can(c Capability) bool {
	for _, granted := range capabilities[r] {
		if granted == c {
			return true
		}
	}
	return false
}

// Scope proves that a person has access to a space. Only this package can
// create one, so storage that asks for a Scope cannot be reached without a
// decision. The zero value matches no space.
type Scope struct {
	spaceID, personID string
	role              Role
}

func (s Scope) SpaceID() string  { return s.spaceID }
func (s Scope) PersonID() string { return s.personID }
func (s Scope) Role() Role       { return s.role }

// Can reports whether the role includes a capability. Use cases check it again,
// because a Scope may have been granted for something else.
func (s Scope) Can(c Capability) bool { return s.role.can(c) }

// Details are what the owner may change.
type Details struct {
	Name                 string `json:"name"`
	Currency             string `json:"currency"`
	FiscalYearStartMonth int    `json:"fiscal_year_start_month"`
	// KeepOriginals says whether the files of new imports are stored.
	KeepOriginals bool `json:"keep_originals"`
}

func (d Details) normalize() (Details, error) {
	d.Name = strings.TrimSpace(d.Name)
	n := utf8.RuneCountInString(d.Name)
	if n == 0 || n > maxNameLength || !utf8.ValidString(d.Name) ||
		strings.ContainsFunc(d.Name, func(r rune) bool { return !unicode.IsPrint(r) }) ||
		!money.Supported(d.Currency) || d.FiscalYearStartMonth < 1 || d.FiscalYearStartMonth > 12 {
		return Details{}, ErrInvalid
	}
	return d, nil
}

// Space is one space as seen by a member.
type Space struct {
	ID   string `json:"id"`
	Kind Kind   `json:"kind"`
	Details
	Version int64 `json:"version"`
	Role    Role  `json:"role"` // of the person who asks
}

// New checks the input for a new space. The creator becomes its owner.
func New(kind Kind, d Details) (Space, error) {
	d, err := d.normalize()
	if err != nil {
		return Space{}, err
	}
	if kind != Private && kind != Shared {
		return Space{}, ErrInvalid
	}
	return Space{ID: uuid.NewV7().String(), Kind: kind, Details: d, Version: 1, Role: Owner}, nil
}

// Store persists spaces. Changes record an audit event in the same transaction.
type Store interface {
	// Role returns ErrNotFound if the person is not a member.
	Role(ctx context.Context, personID, spaceID string) (Role, error)
	// Spaces returns those of one person only.
	Spaces(ctx context.Context, personID string) ([]Space, error)
	CreateSpace(ctx context.Context, personID string, s Space) error
	Space(ctx context.Context, scope Scope) (Space, error)
	// UpdateSpace returns ErrConflict if the version is no longer current.
	UpdateSpace(ctx context.Context, scope Scope, version int64, d Details) error
	// AddMember returns ErrMember if the person is unknown or already a member.
	AddMember(ctx context.Context, scope Scope, personID string, role Role) error
}

// Service implements the use cases.
type Service struct{ store Store }

// NewService returns a service on a store.
func NewService(store Store) *Service { return &Service{store} }

// Authorize is the only way to get a Scope.
func (s *Service) Authorize(ctx context.Context, personID, spaceID string, c Capability) (Scope, error) {
	role, err := s.store.Role(ctx, personID, spaceID)
	if err != nil {
		return Scope{}, err
	}
	if !role.can(c) {
		return Scope{}, ErrForbidden
	}
	return Scope{spaceID, personID, role}, nil
}

// List returns the spaces of a person, oldest first.
func (s *Service) List(ctx context.Context, personID string) ([]Space, error) {
	return s.store.Spaces(ctx, personID)
}

// Create adds a space with the person as its owner.
func (s *Service) Create(ctx context.Context, personID string, kind Kind, d Details) (Space, error) {
	created, err := New(kind, d)
	if err != nil {
		return Space{}, err
	}
	return created, s.store.CreateSpace(ctx, personID, created)
}

// Get returns one space.
func (s *Service) Get(ctx context.Context, scope Scope) (Space, error) {
	return s.store.Space(ctx, scope)
}

// Update changes the details if version is still current.
func (s *Service) Update(ctx context.Context, scope Scope, version int64, d Details) (Space, error) {
	if !scope.Can(Manage) {
		return Space{}, ErrForbidden
	}
	d, err := d.normalize()
	if err != nil {
		return Space{}, err
	}
	if err := s.store.UpdateSpace(ctx, scope, version, d); err != nil {
		return Space{}, err
	}
	return s.store.Space(ctx, scope)
}

// AddMember lets another person into a shared space. Nothing calls it outside
// of tests yet; invitations follow in M6.
func (s *Service) AddMember(ctx context.Context, scope Scope, personID string, role Role) error {
	if !scope.Can(Manage) {
		return ErrForbidden
	}
	if capabilities[role] == nil {
		return ErrMember
	}
	return s.store.AddMember(ctx, scope, personID, role)
}
