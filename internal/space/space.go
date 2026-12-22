// Package space separates finances into private and shared spaces and decides
// who may do what in them. See ADR-0004.
package space

import (
	"context"
	"errors"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
	"uuid"

	"github.com/pblumer/moolah/internal/localmodel"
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
	ErrModel     = errors.New("a language model needs an address such as http://127.0.0.1:11434 and a name")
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

// Scope proves that a person, or an agent of a person, has access to a
// space. Only this package can create one, so storage that asks for a Scope
// cannot be reached without a decision. The zero value matches no space.
type Scope struct {
	spaceID, personID string
	role              Role
	// agentID is set if an agent acts for the person; granted then limits
	// what the role allows (ADR-0015).
	agentID string
	granted uint // one bit per Capability
}

func (s Scope) SpaceID() string  { return s.spaceID }
func (s Scope) PersonID() string { return s.personID }
func (s Scope) Role() Role       { return s.role }

// AgentID is "" if the person acts themselves.
func (s Scope) AgentID() string { return s.agentID }

// Can reports whether the role includes a capability, and for an agent also
// its grant. Use cases check it again, because a Scope may have been granted
// for something else.
func (s Scope) Can(c Capability) bool {
	if s.agentID != "" && s.granted&(1<<c) == 0 {
		return false
	}
	return s.role.can(c)
}

// CanAsPerson is Can for what only a person may do, such as changing
// accounts, rules, budgets or goals, or reading exports and statement files.
func (s Scope) CanAsPerson(c Capability) bool { return s.agentID == "" && s.Can(c) }

// Details are what the owner may change.
type Details struct {
	Name                 string `json:"name"`
	Currency             string `json:"currency"`
	FiscalYearStartMonth int    `json:"fiscal_year_start_month"`
	// KeepOriginals says whether the files of new imports are stored.
	KeepOriginals bool `json:"keep_originals"`
	// ModelAddress and ModelName name a language model on this computer
	// that may suggest categories; both are empty when it is off.
	ModelAddress string `json:"model_address"`
	ModelName    string `json:"model_name"`
}

func (d Details) normalize() (Details, error) {
	d.Name = strings.TrimSpace(d.Name)
	n := utf8.RuneCountInString(d.Name)
	if n == 0 || n > maxNameLength || !utf8.ValidString(d.Name) ||
		strings.ContainsFunc(d.Name, func(r rune) bool { return !unicode.IsPrint(r) }) ||
		!money.Supported(d.Currency) || d.FiscalYearStartMonth < 1 || d.FiscalYearStartMonth > 12 {
		return Details{}, ErrInvalid
	}
	d.ModelAddress, d.ModelName = strings.TrimSpace(d.ModelAddress), strings.TrimSpace(d.ModelName)
	if d.ModelAddress != "" || d.ModelName != "" {
		address, err := localmodel.Address(d.ModelAddress)
		if err != nil || localmodel.CheckName(d.ModelName) != nil {
			return Details{}, ErrModel
		}
		d.ModelAddress = address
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
	// ChangeRole returns ErrMember if the person is no member or the space
	// would have no owner left.
	ChangeRole(ctx context.Context, scope Scope, personID string, role Role) error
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
	return Scope{spaceID: spaceID, personID: personID, role: role}, nil
}

// AgentCapabilities are all an agent can be granted: never Prepare, which is
// for imports and budgets, nor Manage.
var AgentCapabilities = []Capability{View, Post}

// AuthorizeAgent gives an agent of a person a Scope. It needs both the
// capability in its grant and the current role of the person, so an agent
// loses what its person loses at once.
func (s *Service) AuthorizeAgent(ctx context.Context, agentID, personID, spaceID string, granted []Capability, c Capability) (Scope, error) {
	if agentID == "" {
		return Scope{}, ErrForbidden
	}
	var allowed uint
	for _, g := range granted {
		if slices.Contains(AgentCapabilities, g) {
			allowed |= 1 << g
		}
	}
	scope, err := s.Authorize(ctx, personID, spaceID, View)
	if err != nil {
		return Scope{}, err
	}
	scope.agentID, scope.granted = agentID, allowed
	if !scope.Can(c) {
		return Scope{}, ErrForbidden
	}
	return scope, nil
}

// AuthorizeOther gives the person of a scope a Scope for another space, as
// a movement between two spaces needs. An agent never reaches a second space
// this way: its grant is for one space at a time.
func (s *Service) AuthorizeOther(ctx context.Context, from Scope, spaceID string, c Capability) (Scope, error) {
	if from.agentID != "" || from.personID == "" {
		return Scope{}, ErrForbidden
	}
	return s.Authorize(ctx, from.personID, spaceID, c)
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

// ChangeRole gives a member another role; agents of the member lose what the
// member loses at once. Nothing calls it outside of tests yet; managing
// members follows in M6.
func (s *Service) ChangeRole(ctx context.Context, scope Scope, personID string, role Role) error {
	if !scope.CanAsPerson(Manage) {
		return ErrForbidden
	}
	if capabilities[role] == nil {
		return ErrMember
	}
	return s.store.ChangeRole(ctx, scope, personID, role)
}
