// Package identity knows who may use the instance: the first owner, password
// sign-in and sessions. See ADR-0008.
package identity

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
	"uuid"

	"github.com/pblumer/moolah/internal/settings"
	"github.com/pblumer/moolah/internal/space"
)

const (
	SessionIdle     = time.Hour
	SessionLifetime = 12 * time.Hour
	SetupLifetime   = 30 * time.Minute

	maxLoginLength = 64
	// touchInterval avoids one write per request.
	touchInterval = time.Minute
)

var (
	ErrLoginName      = fmt.Errorf("the name needs 1 to %d characters without control characters", maxLoginLength)
	ErrPasswordLength = fmt.Errorf("the password needs %d to %d characters", minPasswordLength, maxPasswordLength)
	ErrCredentials    = errors.New("wrong name or password")
	ErrSetupToken     = errors.New("the setup link is wrong, used or expired")
	ErrOwnerExists    = errors.New("an owner already exists")
	ErrNameTaken      = errors.New("the name is already used")
	ErrNoSession      = errors.New("not signed in")
	// ErrNotFound is returned by a Store.
	ErrNotFound = errors.New("not found")
)

// RateError asks the caller to wait.
type RateError struct{ Wait time.Duration }

func (e RateError) Error() string { return "too many attempts" }

// Person is somebody who can sign in.
type Person struct {
	ID, LoginName, PasswordHash string
	Locale, TimeZone            string
	Appearance                  settings.Appearance
	Administrator               bool // looks after the instance, see ADR-0017
}

// TokenHash is what the store knows of a session token.
type TokenHash [sha256.Size]byte

// Door is the way a request came in; see ADR-0016.
type Door string

const (
	Local  Door = "local"  // on the computer itself
	Remote Door = "remote" // from other devices
)

// Session is an entry in the store. It is good for its door only.
type Session struct {
	ID                       string // names it on the page
	Door                     Door
	Token                    TokenHash
	PersonID                 string
	Device                   string // a coarse description of the browser
	Created, LastSeen, Until time.Time
}

// Store persists identities. Methods that change something record an audit
// event in the same transaction.
type Store interface {
	HasPerson(ctx context.Context) (bool, error)
	// CreateFirstPerson also creates the first private space and makes the
	// person the administrator. It fails with ErrOwnerExists if anybody exists.
	CreateFirstPerson(ctx context.Context, p Person, s Session, chosen settings.Settings, first space.Space) error
	// CreateInvited creates a person with a private space, who joins the space
	// of an invitation, all or nothing. It fails with ErrNameTaken if the login
	// name exists, or with space.ErrInvitation.
	CreateInvited(ctx context.Context, p Person, s Session, first space.Space, invitation space.InvitationHash) error
	// Offer returns space.ErrInvitation unless somebody could join now.
	Offer(ctx context.Context, invitation space.InvitationHash, at time.Time) (space.Offer, error)
	PersonByLogin(ctx context.Context, loginName string) (Person, error)
	PersonByID(ctx context.Context, id string) (Person, error)
	// CreateSession also removes the replaced and all expired sessions. It
	// fails with ErrBlocked, or with ErrCredentials if the password was
	// changed since passwordHash was read.
	CreateSession(ctx context.Context, s Session, passwordHash string, replaced TokenHash, idleSince time.Time) error
	SessionByToken(ctx context.Context, t TokenHash) (Session, Person, error)
	TouchSession(ctx context.Context, t TokenHash, seen time.Time) error
	DeleteSession(ctx context.Context, t TokenHash, personID string) error
	DeleteSessions(ctx context.Context, personID string) error
	SetPassword(ctx context.Context, personID, hash string) error
	// Settings returns zero values for instance defaults nobody chose yet.
	Settings(ctx context.Context, personID string) (settings.Settings, error)
	SaveSettings(ctx context.Context, personID string, chosen settings.Personal) error
	SaveAppearance(ctx context.Context, personID string, chosen settings.Appearance) error
	// AuditRefusedSignIn is about the person whose name was used, or "".
	AuditRefusedSignIn(ctx context.Context, personID string) error

	Sessions(ctx context.Context, personID string, now, idleSince time.Time) ([]Session, error)
	// EndSession returns ErrUnknownSession for a session of somebody else.
	EndSession(ctx context.Context, personID, id string) error
	// ChangePassword fails with ErrCurrentPassword if oldHash is no longer
	// stored, and ends all sessions except one.
	ChangePassword(ctx context.Context, personID, oldHash, newHash string, keep TokenHash) error
	AuditRefusedPassword(ctx context.Context, personID string) error

	// The following fail with ErrNotAdministrator, checked in the same
	// transaction, and with ErrPerson if the change makes no sense.
	SaveDefaults(ctx context.Context, by string, chosen settings.Defaults) error
	People(ctx context.Context, by string) ([]Member, error)
	BlockPerson(ctx context.Context, by, id string, at time.Time) error
	UnblockPerson(ctx context.Context, by, id string) error
	HandOver(ctx context.Context, by, id string) error
}

// Service implements the rules for one door.
type Service struct {
	store   Store
	door    Door
	now     func() time.Time
	limiter *Limiter
	decoy   func() string

	mu    sync.Mutex // guards setup
	setup SetupToken
}

// NewService returns a service for the computer itself, without a setup token.
func NewService(store Store) *Service {
	return &Service{
		store: store, door: Local, now: time.Now, limiter: NewLimiter(),
		decoy: sync.OnceValue(func() string { return hashPassword("nobody has this password") }),
	}
}

// Remote returns the service for the door to other devices. It has limits of
// its own, so that guessing there does not delay anybody at the computer.
func (s *Service) Remote() *Service {
	return &Service{store: s.store, door: Remote, now: s.now, limiter: NewLimiter(), decoy: s.decoy}
}

// BeginSetup returns a token for creating the owner, or "" if one exists.
// It replaces an earlier token.
func (s *Service) BeginSetup(ctx context.Context) (string, error) {
	if exists, err := s.store.HasPerson(ctx); exists || err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.setup.Begin(s.now()), nil
}

// NeedsOwner reports whether nobody exists yet.
func (s *Service) NeedsOwner(ctx context.Context) (bool, error) {
	exists, err := s.store.HasPerson(ctx)
	return !exists, err
}

// Owner is the input for creating a person, usually the first one.
type Owner struct {
	LoginName, Password string
	Settings            settings.Settings
	Device              string // for the first session
}

// Validate checks the input without creating anything.
func (o Owner) Validate() error {
	if _, err := normalize(o.LoginName); err != nil {
		return err
	}
	if err := checkPassword(o.Password); err != nil {
		return err
	}
	return o.Settings.Validate()
}

// CreateOwner uses the setup token and signs the new owner in. Invalid input
// does not use up the token.
func (s *Service) CreateOwner(ctx context.Context, setupToken string, o Owner) (token string, p Person, err error) {
	// Held to the end, so that the token works once.
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if wait := s.limiter.Take("", now); wait > 0 {
		return "", Person{}, RateError{wait}
	}
	if !s.setup.Check(setupToken, now) {
		return "", Person{}, ErrSetupToken
	}
	if token, p, err = s.AddOwner(ctx, o); err == nil {
		s.setup.End()
	}
	return token, p, err
}

// AddOwner creates the first person without a setup token. The caller must
// have authorized it.
func (s *Service) AddOwner(ctx context.Context, o Owner) (token string, p Person, err error) {
	p, first, err := s.prepare(o)
	if err != nil {
		return "", Person{}, err
	}
	p.Administrator = true
	token, session := s.newSession(p.ID, o.Device)
	if err := s.store.CreateFirstPerson(ctx, p, session, o.Settings, first); err != nil {
		return "", Person{}, err
	}
	return token, p, nil
}

// Join creates an account for somebody with an invitation, lets them into its
// space and signs them in. Without an invitation nobody gets an account.
func (s *Service) Join(ctx context.Context, invitation string, o Owner) (token string, p Person, err error) {
	hash := space.HashInvitation(invitation)
	offer, err := s.store.Offer(ctx, hash, s.now())
	if err != nil {
		return "", Person{}, err
	}
	if err := o.Validate(); err != nil {
		return "", Person{}, err
	}
	// Answers tell whether a name is taken, and passwords take time to hash.
	// Only invitations that exist get a counter of their own.
	limit := "invitation " + offer.InvitationID
	if wait := s.limiter.Take(limit, s.now()); wait > 0 {
		return "", Person{}, RateError{wait}
	}
	p, first, err := s.prepare(o)
	if err != nil {
		return "", Person{}, err
	}
	token, session := s.newSession(p.ID, o.Device)
	if err := s.store.CreateInvited(ctx, p, session, first, hash); err != nil {
		return "", Person{}, err
	}
	s.limiter.Clear(limit)
	return token, p, nil
}

// firstSpace names the first private space; it can be renamed.
var firstSpace = map[string]string{"en": "Personal", "de": "Privat"}

func (s *Service) prepare(o Owner) (Person, space.Space, error) {
	if err := o.Validate(); err != nil {
		return Person{}, space.Space{}, err
	}
	name, err := normalize(o.LoginName)
	if err != nil {
		return Person{}, space.Space{}, err
	}
	first, err := space.New(space.Private, space.Details{
		Name: firstSpace[o.Settings.Locale], Currency: o.Settings.Currency, FiscalYearStartMonth: o.Settings.FiscalYearStartMonth,
	})
	if err != nil {
		return Person{}, space.Space{}, err
	}
	return Person{
		ID: uuid.NewV7().String(), LoginName: name, PasswordHash: s.hash(o.Password),
		Locale: o.Settings.Locale, TimeZone: o.Settings.TimeZone,
		Appearance: settings.Appearance{Theme: settings.Themes[0], Scheme: settings.Schemes[0]},
	}, first, nil
}

// Person returns somebody by ID, for an agent that acts for them.
func (s *Service) Person(ctx context.Context, id string) (Person, error) {
	return s.store.PersonByID(ctx, id)
}

// Settings returns the choices of a person and the instance defaults.
func (s *Service) Settings(ctx context.Context, p Person) (settings.Settings, error) {
	return s.store.Settings(ctx, p.ID)
}

// SaveSettings replaces the choices of a person; see SaveDefaults for the
// defaults of the instance.
func (s *Service) SaveSettings(ctx context.Context, p Person, chosen settings.Personal) error {
	if err := chosen.Validate(); err != nil {
		return err
	}
	return s.store.SaveSettings(ctx, p.ID, chosen)
}

// SaveAppearance changes how the interface looks for this person only.
func (s *Service) SaveAppearance(ctx context.Context, p Person, chosen settings.Appearance) error {
	if err := chosen.Validate(); err != nil {
		return err
	}
	return s.store.SaveAppearance(ctx, p.ID, chosen)
}

// SignIn checks a password and starts a session. The previous token of the
// same browser, if any, stops working. The device describes the browser.
func (s *Service) SignIn(ctx context.Context, loginName, password, previous, device string) (token string, p Person, err error) {
	known := false
	name, err := normalize(loginName) // "" if it cannot exist
	if err == nil {
		p, err = s.store.PersonByLogin(ctx, name)
		if err != nil && !errors.Is(err, ErrNotFound) {
			return "", Person{}, err
		}
		known = err == nil
	}
	if wait := s.limiter.Take(name, s.now()); wait > 0 {
		return "", Person{}, RateError{wait}
	}
	hash := p.PasswordHash
	if !known {
		hash = s.decoy() // take the same time as for a known name
	}
	// A longer password cannot be valid and would only cost time.
	if utf8.RuneCountInString(password) > maxPasswordLength {
		password = ""
	}
	match, err := s.verify(hash, password)
	if err != nil {
		return "", Person{}, err
	}
	if !known || !match {
		return "", Person{}, errors.Join(ErrCredentials, s.store.AuditRefusedSignIn(context.WithoutCancel(ctx), p.ID))
	}
	token, session := s.newSession(p.ID, device)
	if err := s.store.CreateSession(ctx, session, p.PasswordHash, hashToken(previous), s.now().Add(-SessionIdle)); err != nil {
		return "", Person{}, err
	}
	s.limiter.Clear(name)
	return token, p, nil
}

// Authenticate returns the person behind a session token.
func (s *Service) Authenticate(ctx context.Context, token string) (Person, error) {
	if token == "" {
		return Person{}, ErrNoSession
	}
	session, p, err := s.store.SessionByToken(ctx, hashToken(token))
	if errors.Is(err, ErrNotFound) {
		return Person{}, ErrNoSession
	}
	if err != nil {
		return Person{}, err
	}
	if session.Door != s.door {
		return Person{}, ErrNoSession
	}
	now := s.now()
	if !now.Before(session.Until) || now.Sub(session.LastSeen) >= SessionIdle {
		return Person{}, ErrNoSession
	}
	if now.Sub(session.LastSeen) >= touchInterval {
		if err := s.store.TouchSession(ctx, session.Token, now); err != nil {
			return Person{}, err
		}
	}
	return p, nil
}

// SignOut ends one session, or all sessions of the person.
func (s *Service) SignOut(ctx context.Context, p Person, token string, everywhere bool) error {
	if everywhere {
		return s.store.DeleteSessions(ctx, p.ID)
	}
	return s.store.DeleteSession(ctx, hashToken(token), p.ID)
}

// ResetPassword sets a password without the old one and ends all sessions of
// the person. The caller must have authorized it, see the password command.
func (s *Service) ResetPassword(ctx context.Context, loginName, password string) error {
	name, err := normalize(loginName)
	if err != nil {
		return err
	}
	p, err := s.store.PersonByLogin(ctx, name)
	if err != nil {
		return err
	}
	if err := checkPassword(password); err != nil {
		return err
	}
	return s.store.SetPassword(ctx, p.ID, s.hash(password))
}

func (s *Service) newSession(personID, device string) (string, Session) {
	token, hash := newToken()
	now := s.now()
	return token, Session{ID: uuid.NewV7().String(), Door: s.door, Token: hash, PersonID: personID, Device: device, Created: now, LastSeen: now, Until: now.Add(SessionLifetime)}
}

func newToken() (string, TokenHash) {
	raw := make([]byte, 32)
	_, _ = rand.Read(raw) // never fails; see crypto/rand
	token := base64.RawURLEncoding.EncodeToString(raw)
	return token, hashToken(token)
}

// hashToken needs no salt or cost: tokens are random and 256 bits long.
func hashToken(token string) TokenHash { return sha256.Sum256([]byte(token)) }

func normalize(loginName string) (string, error) {
	name := strings.ToLower(strings.TrimSpace(loginName))
	if n := utf8.RuneCountInString(name); n == 0 || n > maxLoginLength || !utf8.ValidString(loginName) ||
		strings.ContainsFunc(name, func(r rune) bool { return !unicode.IsPrint(r) }) {
		return "", ErrLoginName
	}
	return name, nil
}
