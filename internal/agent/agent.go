// Package agent lets the owner of spaces give a program of their choice, such
// as an assistant that speaks MCP, access with a token of its own. An agent
// acts for its person and never has more rights than that person has at the
// moment of a call. See ADR-0015.
package agent

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
	"uuid"

	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/money"
	"github.com/pblumer/moolah/internal/space"
)

const (
	// DefaultDays is how long a token lasts unless the person chooses.
	DefaultDays = 90
	MaxDays     = 365
	// MaxPerDay bounds the bookings a day a person can allow.
	MaxPerDay     = 1000
	maxNameLength = 64
	// ReadPage is the most rows a read tool returns at once, ReadPerDay the most
	// an agent reads in one space a day, so that a ledger cannot be copied
	// quickly (ADR-0015).
	ReadPage   = 100
	ReadPerDay = 2000
	// touchInterval avoids one write per call.
	touchInterval = time.Minute
)

var (
	ErrNotFound = errors.New("no such agent")
	ErrInvalid  = fmt.Errorf("an agent needs a name of 1 to %d characters, 1 to %d days and at least one grant; "+
		"booking needs accounts, categories, a largest amount and 1 to %d a day", maxNameLength, MaxDays, MaxPerDay)
	ErrConflict = errors.New("the agent was changed meanwhile")
	ErrRevoked  = errors.New("the agent was revoked")
	// ErrRefused says nothing about why, so that a caller learns nothing about
	// tokens.
	ErrRefused = errors.New("the token is unknown, expired or revoked")
	// ErrReadLimit ends reading in a space until the next day (UTC).
	ErrReadLimit = fmt.Errorf("the agent has read %d rows in this space today", ReadPerDay)
)

// Level is what an agent may do in one space.
type Level string

const (
	Read    Level = "read"
	Propose Level = "propose"
	Book    Level = "book"
)

// capabilities maps a level to the most it can get in a space. Proposing
// reads, too; what it proposes is checked by approvals (M5.5).
var capabilities = map[Level][]space.Capability{
	Read:    {space.View},
	Propose: {space.View},
	Book:    {space.View, space.Post},
}

// Grant is what an agent may do in one space.
type Grant struct {
	SpaceID string `json:"space_id"`
	Level   Level  `json:"level"`
	// Accounts and Categories it may book on, Max the largest amount of one
	// transaction and PerDay how many a day: for Book only.
	Accounts   []string     `json:"accounts"`
	Categories []string     `json:"categories"`
	Max        money.Amount `json:"-"`
	PerDay     int          `json:"per_day,omitempty"`
}

// Agent is a principal of its own that belongs to one person.
type Agent struct {
	ID       string    `json:"id"`
	PersonID string    `json:"-"`
	Name     string    `json:"name"`
	Created  time.Time `json:"created"`
	Expires  time.Time `json:"expires"`
	// Revoked and LastUsed are zero if not.
	Revoked  time.Time `json:"-"`
	LastUsed time.Time `json:"-"`
	Version  int64     `json:"version"`
	Grants   []Grant   `json:"grants"`
}

// Active reports whether its token works at a moment.
func (a Agent) Active(now time.Time) bool { return a.Revoked.IsZero() && now.Before(a.Expires) }

// Grant returns the grant for a space.
func (a Agent) Grant(spaceID string) (Grant, bool) {
	for _, g := range a.Grants {
		if g.SpaceID == spaceID {
			return g, true
		}
	}
	return Grant{}, false
}

// TokenHash is what the store knows of a token.
type TokenHash = [sha256.Size]byte

// HashToken needs no salt or cost: tokens are random and 256 bits long.
func HashToken(token string) TokenHash { return sha256.Sum256([]byte(token)) }

// Store persists agents. Methods that change something record an audit event
// in the same transaction.
type Store interface {
	CreateAgent(ctx context.Context, a Agent, token TokenHash) error
	// Agents returns those of one person, revoked ones included.
	Agents(ctx context.Context, personID string) ([]Agent, error)
	// Agent returns ErrNotFound for an agent of somebody else.
	Agent(ctx context.Context, personID, id string) (Agent, error)
	// ChangeAgent replaces the name and the grants. It returns ErrConflict if
	// the version is no longer current.
	ChangeAgent(ctx context.Context, a Agent) error
	RenewAgent(ctx context.Context, a Agent, token TokenHash) error
	RevokeAgent(ctx context.Context, a Agent) error
	AgentByToken(ctx context.Context, token TokenHash) (Agent, error)
	TouchAgent(ctx context.Context, id string, at time.Time) error
	// CountReads adds rows to what the agent read in the space on a day, or
	// returns ErrReadLimit and adds nothing if that would exceed the limit.
	CountReads(ctx context.Context, agentID, spaceID, day string, rows, limit int) error
	// AuditAgent records a call or a refusal. The agent is "" if the token is
	// unknown. Amounts and texts never go there.
	AuditAgent(ctx context.Context, agentID, spaceID, action, outcome string) error
}

// Spaces decides about the person and the agent in a space.
type Spaces interface {
	Authorize(ctx context.Context, personID, spaceID string, c space.Capability) (space.Scope, error)
	AuthorizeAgent(ctx context.Context, agentID, personID, spaceID string, granted []space.Capability, c space.Capability) (space.Scope, error)
	Get(ctx context.Context, scope space.Scope) (space.Space, error)
}

// Accounts lists the accounts and categories of a space and converts amounts
// into its currency.
type Accounts interface {
	Accounts(ctx context.Context, scope space.Scope) ([]ledger.Account, error)
	Converted(ctx context.Context, scope space.Scope, a money.Amount, day ledger.Date, currency string) (money.Amount, bool, error)
}

// Service implements the use cases.
type Service struct {
	store    Store
	spaces   Spaces
	accounts Accounts
	now      func() time.Time
}

// NewService returns a service on a store.
func NewService(store Store, spaces Spaces, accounts Accounts) *Service {
	return &Service{store: store, spaces: spaces, accounts: accounts, now: time.Now}
}

// Input is what a person chooses.
type Input struct {
	Name string `json:"name"`
	// Days until the token expires, for a new token only; 0 means DefaultDays.
	Days   int          `json:"days"`
	Grants []GrantInput `json:"grants"`
}

// GrantInput is a grant as a person enters it.
type GrantInput struct {
	SpaceID    string   `json:"space_id"`
	Level      Level    `json:"level"`
	Accounts   []string `json:"accounts"`
	Categories []string `json:"categories"`
	// Max is a decimal in the currency of the space.
	Max    string `json:"max"`
	PerDay int    `json:"per_day"`
}

// Create adds an agent and returns its token. The token is shown once.
func (s *Service) Create(ctx context.Context, personID string, in Input) (Agent, string, error) {
	name, err := normalize(in.Name)
	if err != nil {
		return Agent{}, "", err
	}
	expires, err := s.expiry(in.Days)
	if err != nil {
		return Agent{}, "", err
	}
	grants, err := s.grants(ctx, personID, in.Grants)
	if err != nil {
		return Agent{}, "", err
	}
	token, hash := newToken()
	a := Agent{ID: uuid.NewV7().String(), PersonID: personID, Name: name, Created: s.now(), Expires: expires, Version: 1, Grants: grants}
	if err := s.store.CreateAgent(ctx, a, hash); err != nil {
		return Agent{}, "", err
	}
	return a, token, nil
}

// List returns the agents of a person, revoked ones included.
func (s *Service) List(ctx context.Context, personID string) ([]Agent, error) {
	return s.store.Agents(ctx, personID)
}

// Change replaces the name and the grants. The token stays.
func (s *Service) Change(ctx context.Context, personID, id string, version int64, in Input) (Agent, error) {
	a, err := s.current(ctx, personID, id, version)
	if err != nil {
		return Agent{}, err
	}
	if a.Name, err = normalize(in.Name); err != nil {
		return Agent{}, err
	}
	if a.Grants, err = s.grants(ctx, personID, in.Grants); err != nil {
		return Agent{}, err
	}
	if err := s.store.ChangeAgent(ctx, a); err != nil {
		return Agent{}, err
	}
	return s.store.Agent(ctx, personID, id)
}

// Renew gives the agent a new token, which ends the old one at once.
func (s *Service) Renew(ctx context.Context, personID, id string, version int64, days int) (Agent, string, error) {
	a, err := s.current(ctx, personID, id, version)
	if err != nil {
		return Agent{}, "", err
	}
	if a.Expires, err = s.expiry(days); err != nil {
		return Agent{}, "", err
	}
	token, hash := newToken()
	if err := s.store.RenewAgent(ctx, a, hash); err != nil {
		return Agent{}, "", err
	}
	a, err = s.store.Agent(ctx, personID, id)
	return a, token, err
}

// Revoke ends the token for good.
func (s *Service) Revoke(ctx context.Context, personID, id string, version int64) (Agent, error) {
	a, err := s.current(ctx, personID, id, version)
	if err != nil {
		return Agent{}, err
	}
	a.Revoked = s.now()
	if err := s.store.RevokeAgent(ctx, a); err != nil {
		return Agent{}, err
	}
	return s.store.Agent(ctx, personID, id)
}

func (s *Service) current(ctx context.Context, personID, id string, version int64) (Agent, error) {
	a, err := s.store.Agent(ctx, personID, id)
	if err != nil {
		return Agent{}, err
	}
	if !a.Revoked.IsZero() {
		return Agent{}, ErrRevoked
	}
	if a.Version != version {
		return Agent{}, ErrConflict
	}
	return a, nil
}

// Authenticate returns the agent behind the hash of a token. Every refusal
// is audited.
func (s *Service) Authenticate(ctx context.Context, token TokenHash) (Agent, error) {
	a, err := s.store.AgentByToken(ctx, token)
	if errors.Is(err, ErrNotFound) {
		return Agent{}, errors.Join(ErrRefused, s.store.AuditAgent(context.WithoutCancel(ctx), "", "", "agent.refused", "denied"))
	}
	if err != nil {
		return Agent{}, err
	}
	now := s.now()
	if !a.Active(now) {
		return Agent{}, errors.Join(ErrRefused, s.store.AuditAgent(context.WithoutCancel(ctx), a.ID, "", "agent.refused", "denied"))
	}
	if now.Sub(a.LastUsed) >= touchInterval {
		if err := s.store.TouchAgent(ctx, a.ID, now); err != nil {
			return Agent{}, err
		}
		a.LastUsed = now
	}
	return a, nil
}

// Scope gives an authenticated agent a Scope for one space, if its grant and
// the current role of its person both allow c. A refusal is audited and does
// not tell whether the space exists.
func (s *Service) Scope(ctx context.Context, a Agent, spaceID string, c space.Capability) (space.Scope, Grant, error) {
	g, ok := a.Grant(spaceID)
	if !ok || !a.Active(s.now()) {
		return space.Scope{}, Grant{}, errors.Join(space.ErrNotFound, s.store.AuditAgent(context.WithoutCancel(ctx), a.ID, "", "agent.scope", "denied"))
	}
	scope, err := s.spaces.AuthorizeAgent(ctx, a.ID, a.PersonID, spaceID, capabilities[g.Level], c)
	if errors.Is(err, space.ErrNotFound) || errors.Is(err, space.ErrForbidden) {
		return space.Scope{}, Grant{}, errors.Join(err, s.store.AuditAgent(context.WithoutCancel(ctx), a.ID, spaceID, "agent.scope", "denied"))
	}
	if err != nil {
		return space.Scope{}, Grant{}, err
	}
	return scope, g, nil
}

// Allow checks entries that an agent is about to book against its grant as it
// is now: the accounts and categories it names, and the largest amount on an
// account, converted into the currency of the space with the rate of the day
// of the entry. Without a rate it is beyond the limit. "Not categorized" is
// no category and always allowed. The store counts the bookings of a day.
func (s *Service) Allow(ctx context.Context, scope space.Scope, entries []ledger.Entry) (int, error) {
	a, err := s.store.Agent(ctx, scope.PersonID(), scope.AgentID())
	if err != nil {
		return 0, err
	}
	g, ok := a.Grant(scope.SpaceID())
	if !ok || !a.Active(s.now()) || g.Level != Book {
		return 0, ledger.Refusal{Reason: "level"}
	}
	reasons, err := s.beyond(ctx, scope, g, entries)
	if err != nil {
		return 0, err
	}
	if len(reasons) > 0 {
		return 0, ledger.Refusal{Reason: reasons[0]}
	}
	return g.PerDay, nil
}

// Beyond returns the limits of the grant that entries exceed, as Allow checks
// them, for a proposal and its approval. The agent needs a grant to propose
// or book in the space of scope, and its person the role for it now. A grant
// to propose has no accounts, categories or amount, so every entry is beyond
// them.
func (s *Service) Beyond(ctx context.Context, scope space.Scope, personID, agentID string, entries []ledger.Entry) ([]string, error) {
	a, err := s.store.Agent(ctx, personID, agentID)
	if errors.Is(err, ErrNotFound) {
		return nil, ledger.Refusal{Reason: "level"}
	}
	if err != nil {
		return nil, err
	}
	g, ok := a.Grant(scope.SpaceID())
	if !ok || !a.Active(s.now()) || (g.Level != Propose && g.Level != Book) {
		return nil, ledger.Refusal{Reason: "level"}
	}
	_, err = s.spaces.AuthorizeAgent(ctx, a.ID, a.PersonID, scope.SpaceID(), capabilities[g.Level], space.View)
	if errors.Is(err, space.ErrNotFound) || errors.Is(err, space.ErrForbidden) {
		return nil, ledger.Refusal{Reason: "level"}
	}
	if err != nil {
		return nil, err
	}
	return s.beyond(ctx, scope, g, entries)
}

// beyond returns each limit that entries exceed once, in the order account,
// category, amount, rate.
func (s *Service) beyond(ctx context.Context, scope space.Scope, g Grant, entries []ledger.Entry) ([]string, error) {
	all, err := s.accounts.Accounts(ctx, scope)
	if err != nil {
		return nil, err
	}
	byID := map[string]ledger.Account{}
	for _, one := range all {
		byID[one.ID] = one
	}
	found := map[string]bool{}
	for _, e := range entries {
		for _, p := range e.Postings {
			account, known := byID[p.AccountID]
			switch {
			case !known:
				found["account"] = true
				continue
			case account.Kind == ledger.Category:
				if !account.Uncategorized && !slices.Contains(g.Categories, p.AccountID) {
					found["category"] = true
				}
				continue
			case !slices.Contains(g.Accounts, p.AccountID):
				found["account"] = true
			}
			if g.Level != Book {
				found["amount"] = true
				continue
			}
			size := p.Amount
			if size.Sign() < 0 {
				size = size.Neg()
			}
			converted, ok, err := s.accounts.Converted(ctx, scope, size, e.Date, g.Max.Currency())
			if err != nil {
				return nil, err
			}
			if !ok {
				found["rate"] = true
				continue
			}
			beyond, err := converted.Compare(g.Max)
			if err != nil {
				return nil, err
			}
			if beyond > 0 {
				found["amount"] = true
			}
		}
	}
	reasons := []string{}
	for _, r := range []string{"account", "category", "amount", "rate"} {
		if found[r] {
			reasons = append(reasons, r)
		}
	}
	return reasons, nil
}

// Read counts the rows a tool returns in a space. A page that would exceed
// the daily limit is refused whole.
func (s *Service) Read(ctx context.Context, a Agent, spaceID string, rows int) error {
	if rows == 0 {
		return nil
	}
	return s.store.CountReads(ctx, a.ID, spaceID, s.now().UTC().Format(time.DateOnly), rows, ReadPerDay)
}

// Called records a call of a tool with its outcome: "success", "denied" or
// "failure".
func (s *Service) Called(ctx context.Context, a Agent, spaceID, tool, outcome string) error {
	return s.store.AuditAgent(context.WithoutCancel(ctx), a.ID, spaceID, "agent.call."+tool, outcome)
}

func (s *Service) expiry(days int) (time.Time, error) {
	if days == 0 {
		days = DefaultDays
	}
	if days < 1 || days > MaxDays {
		return time.Time{}, ErrInvalid
	}
	return s.now().AddDate(0, 0, days), nil
}

// grants checks the input: one grant per space, each for a space the person
// owns, with limits that fit the level.
func (s *Service) grants(ctx context.Context, personID string, in []GrantInput) ([]Grant, error) {
	if len(in) == 0 {
		return nil, ErrInvalid
	}
	out := make([]Grant, 0, len(in))
	for _, one := range in {
		if _, dup := (Agent{Grants: out}).Grant(one.SpaceID); dup {
			return nil, ErrInvalid
		}
		scope, err := s.spaces.Authorize(ctx, personID, one.SpaceID, space.Manage)
		if err != nil {
			return nil, err
		}
		g := Grant{SpaceID: one.SpaceID, Level: one.Level, Accounts: []string{}, Categories: []string{}}
		switch one.Level {
		case Read, Propose:
			if len(one.Accounts) > 0 || len(one.Categories) > 0 || one.Max != "" || one.PerDay != 0 {
				return nil, ErrInvalid
			}
		case Book:
			if g, err = s.limits(ctx, scope, g, one); err != nil {
				return nil, err
			}
		default:
			return nil, ErrInvalid
		}
		out = append(out, g)
	}
	return out, nil
}

func (s *Service) limits(ctx context.Context, scope space.Scope, g Grant, in GrantInput) (Grant, error) {
	sp, err := s.spaces.Get(ctx, scope)
	if err != nil {
		return Grant{}, err
	}
	if g.Max, err = money.Parse(in.Max, sp.Currency); err != nil || g.Max.Sign() <= 0 || g.Max.Minor() > ledger.MaxMinor {
		return Grant{}, ErrInvalid
	}
	if in.PerDay < 1 || in.PerDay > MaxPerDay {
		return Grant{}, ErrInvalid
	}
	g.PerDay = in.PerDay
	all, err := s.accounts.Accounts(ctx, scope)
	if err != nil {
		return Grant{}, err
	}
	pick := func(ids []string, fits func(ledger.Account) bool) ([]string, error) {
		out := []string{}
		for _, id := range ids {
			i := slices.IndexFunc(all, func(a ledger.Account) bool { return a.ID == id })
			if i < 0 || all[i].Closed || !fits(all[i]) {
				return nil, ErrInvalid
			}
			if !slices.Contains(out, id) {
				out = append(out, id)
			}
		}
		if len(out) == 0 {
			return nil, ErrInvalid
		}
		return out, nil
	}
	if g.Accounts, err = pick(in.Accounts, func(a ledger.Account) bool {
		return a.Kind == ledger.Bank || a.Kind == ledger.Cash || a.Kind == ledger.Card
	}); err != nil {
		return Grant{}, err
	}
	g.Categories, err = pick(in.Categories, func(a ledger.Account) bool { return a.Kind == ledger.Category })
	return g, err
}

func normalize(name string) (string, error) {
	name = strings.TrimSpace(name)
	if n := utf8.RuneCountInString(name); n == 0 || n > maxNameLength || !utf8.ValidString(name) ||
		strings.ContainsFunc(name, func(r rune) bool { return !unicode.IsPrint(r) }) {
		return "", ErrInvalid
	}
	return name, nil
}

func newToken() (string, TokenHash) {
	raw := make([]byte, 32)
	_, _ = rand.Read(raw) // never fails; see crypto/rand
	token := base64.RawURLEncoding.EncodeToString(raw)
	return token, HashToken(token)
}

// MarshalJSON adds the largest amount as a decimal.
func (g Grant) MarshalJSON() ([]byte, error) {
	type plain Grant
	out := struct {
		plain
		Max string `json:"max,omitempty"`
	}{plain: plain(g)}
	if g.Max.Currency() != "" {
		out.Max = g.Max.Decimal()
	}
	return json.Marshal(out)
}

// MarshalJSON adds the moments that may be missing.
func (a Agent) MarshalJSON() ([]byte, error) {
	type plain Agent
	out := struct {
		plain
		Revoked  *time.Time `json:"revoked,omitempty"`
		LastUsed *time.Time `json:"last_used,omitempty"`
	}{plain: plain(a)}
	if !a.Revoked.IsZero() {
		out.Revoked = &a.Revoked
	}
	if !a.LastUsed.IsZero() {
		out.LastUsed = &a.LastUsed
	}
	return json.Marshal(out)
}
