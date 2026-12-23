package identity_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pblumer/moolah/internal/identity"
	"github.com/pblumer/moolah/internal/settings"
	"github.com/pblumer/moolah/internal/space"
	"github.com/pblumer/moolah/internal/storage/sqlite"
	"github.com/pblumer/moolah/internal/vault"
)

const password = "synthetic password"

func TestMain(m *testing.M) {
	identity.Cheap()
	os.Exit(m.Run())
}

func owner(name, pw string) identity.Owner {
	return identity.Owner{LoginName: name, Password: pw, Settings: chosen}
}

var chosen = settings.Settings{Locale: "de", TimeZone: "Europe/Zurich", Currency: "CHF", FiscalYearStartMonth: 4}

type clock struct{ t time.Time }

func (c *clock) pass(d time.Duration) { c.t = c.t.Add(d) }

func newService(t *testing.T) (*identity.Service, *clock) {
	t.Helper()
	s, _, c := newServices(t)
	return s, c
}

func newServices(t *testing.T) (*identity.Service, *space.Service, *clock) {
	t.Helper()
	store, err := sqlite.Create(t.Context(), filepath.Join(t.TempDir(), "a.db"), vault.NewDatabaseKey())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	s := identity.NewService(store)
	c := &clock{time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)}
	s.SetClock(func() time.Time { return c.t })
	return s, space.NewService(store), c
}

func withOwner(t *testing.T) (*identity.Service, *clock, string) {
	t.Helper()
	s, _, c, token := withSpaces(t)
	return s, c, token
}

func withSpaces(t *testing.T) (*identity.Service, *space.Service, *clock, string) {
	t.Helper()
	s, spaces, c := newServices(t)
	setup, err := s.BeginSetup(t.Context())
	if err != nil || setup == "" {
		t.Fatal(err)
	}
	token, _, err := s.CreateOwner(t.Context(), setup, owner(" Anna ", password))
	if err != nil {
		t.Fatal(err)
	}
	return s, spaces, c, token
}

func TestSetup(t *testing.T) {
	t.Parallel()
	s, c := newService(t)
	create := func(token, name, pw string) error {
		_, _, err := s.CreateOwner(t.Context(), token, owner(name, pw))
		return err
	}
	if err := create("", "anna", password); !errors.Is(err, identity.ErrSetupToken) {
		t.Errorf("no setup in progress: %v", err)
	}
	old, _ := s.BeginSetup(t.Context())
	setup, _ := s.BeginSetup(t.Context())
	if err := create(old, "anna", password); !errors.Is(err, identity.ErrSetupToken) {
		t.Errorf("replaced token: %v", err)
	}
	if err := create(setup, "anna", "too short"); !errors.Is(err, identity.ErrPasswordLength) {
		t.Errorf("short password: %v", err)
	}
	c.pass(time.Minute)
	for _, name := range []string{"", "  ", "a\nb", "a\u202eb", strings.Repeat("a", 65), "\xff"} {
		if err := create(setup, name, password); !errors.Is(err, identity.ErrLoginName) {
			t.Errorf("name %q: %v", name, err)
		}
		c.pass(time.Minute)
	}
	if err := create(setup, "anna", password); err != nil {
		t.Fatalf("token must survive invalid input: %v", err)
	}
	if err := create(setup, "ben", password); !errors.Is(err, identity.ErrSetupToken) {
		t.Errorf("second use: %v", err)
	}
	if again, err := s.BeginSetup(t.Context()); again != "" || err != nil {
		t.Errorf("setup offered although an owner exists: %v", err)
	}
}

func TestSetupExpires(t *testing.T) {
	t.Parallel()
	s, c := newService(t)
	setup, _ := s.BeginSetup(t.Context())
	c.pass(identity.SetupLifetime)
	if _, _, err := s.CreateOwner(t.Context(), setup, owner("anna", password)); !errors.Is(err, identity.ErrSetupToken) {
		t.Fatal(err)
	}
}

func TestSetupRace(t *testing.T) {
	t.Parallel()
	s, _ := newService(t)
	setup, _ := s.BeginSetup(t.Context())
	var wg sync.WaitGroup
	var mu sync.Mutex
	created := 0
	for _, name := range []string{"a", "b", "c", "d"} {
		wg.Go(func() {
			if _, _, err := s.CreateOwner(t.Context(), setup, owner(name, password)); err == nil {
				mu.Lock()
				created++
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if created != 1 {
		t.Fatalf("%d owners created", created)
	}
}

func TestSignIn(t *testing.T) {
	t.Parallel()
	s, _, first := withOwner(t)
	second, p, err := s.SignIn(t.Context(), "ANNA", password, first, "")
	if err != nil || p.LoginName != "anna" || second == first {
		t.Fatal(p, err)
	}
	if _, err := s.Authenticate(t.Context(), first); !errors.Is(err, identity.ErrNoSession) {
		t.Errorf("replaced session still works: %v", err)
	}
	if got, err := s.Authenticate(t.Context(), second); err != nil || got.ID != p.ID {
		t.Errorf("%v %v", got, err)
	}
	for _, tc := range [][2]string{{"anna", "wrong password"}, {"nobody", password}, {"", ""}, {"anna", strings.Repeat("x", 5000)}} {
		if _, _, err := s.SignIn(t.Context(), tc[0], tc[1], "", ""); !errors.Is(err, identity.ErrCredentials) {
			t.Errorf("%.20q: %v", tc, err)
		}
	}
	for _, token := range []string{"", "x", second + "x"} {
		if _, err := s.Authenticate(t.Context(), token); !errors.Is(err, identity.ErrNoSession) {
			t.Errorf("token %q: %v", token, err)
		}
	}
}

func TestSessionExpiry(t *testing.T) {
	t.Parallel()
	s, c, token := withOwner(t)
	valid := func() bool { _, err := s.Authenticate(t.Context(), token); return err == nil }
	for range 13 { // used regularly: ends after the total lifetime
		c.pass(50 * time.Minute)
		if !valid() {
			t.Fatal("ended although in use")
		}
	}
	c.pass(50 * time.Minute) // 11 h 40 min
	if !valid() {
		t.Fatal("ended too early")
	}
	c.pass(20 * time.Minute)
	if valid() {
		t.Fatal("outlived its lifetime")
	}

	token, _, err := s.SignIn(t.Context(), "anna", password, "", "")
	if err != nil {
		t.Fatal(err)
	}
	c.pass(identity.SessionIdle)
	if _, err := s.Authenticate(t.Context(), token); !errors.Is(err, identity.ErrNoSession) {
		t.Fatalf("idle session: %v", err)
	}
}

func TestSignOut(t *testing.T) {
	t.Parallel()
	s, _, a := withOwner(t)
	b, p, _ := s.SignIn(t.Context(), "anna", password, "", "")
	c, _, _ := s.SignIn(t.Context(), "anna", password, "", "")
	if err := s.SignOut(t.Context(), p, a, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate(t.Context(), a); err == nil {
		t.Error("signed out session works")
	}
	if _, err := s.Authenticate(t.Context(), b); err != nil {
		t.Error("other session ended too")
	}
	if err := s.SignOut(t.Context(), p, b, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate(t.Context(), c); err == nil {
		t.Error("session survived signing out everywhere")
	}
}

func TestResetPassword(t *testing.T) {
	t.Parallel()
	s, _, token := withOwner(t)
	if err := s.ResetPassword(t.Context(), "nobody", password); !errors.Is(err, identity.ErrNotFound) {
		t.Error(err)
	}
	if err := s.ResetPassword(t.Context(), "anna", "short"); !errors.Is(err, identity.ErrPasswordLength) {
		t.Error(err)
	}
	if err := s.ResetPassword(t.Context(), "Anna", "another password"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate(t.Context(), token); err == nil {
		t.Error("session survived the reset")
	}
	if _, _, err := s.SignIn(t.Context(), "anna", password, "", ""); err == nil {
		t.Error("old password works")
	}
	if _, _, err := s.SignIn(t.Context(), "anna", "another password", "", ""); err != nil {
		t.Error(err)
	}
}

func TestRateLimit(t *testing.T) {
	t.Parallel()
	s, c, token := withOwner(t)
	try := func(name, pw string) error {
		_, _, err := s.SignIn(t.Context(), name, pw, "", "")
		return err
	}
	var limited identity.RateError
	for i := range 5 {
		if err := try("anna", "wrong password"); errors.As(err, &limited) {
			t.Fatalf("limited after %d attempts", i)
		}
	}
	if err := try("anna", password); !errors.As(err, &limited) || limited.Wait <= 0 || limited.Wait > 30*time.Second {
		t.Fatalf("not limited: %v", err)
	}
	if _, err := s.Authenticate(t.Context(), token); err != nil {
		t.Error("guessing ended an existing session")
	}
	c.pass(limited.Wait)
	if err := try("anna", password); err != nil {
		t.Fatalf("after waiting: %v", err)
	}
	if err := try("anna", "wrong password"); !errors.Is(err, identity.ErrCredentials) {
		t.Fatalf("success must clear the count: %v", err)
	}

	// The limit does not tell which names exist.
	c.pass(time.Hour)
	for range 5 {
		for _, name := range []string{"anna", "invented"} {
			if err := try(name, "wrong password"); !errors.Is(err, identity.ErrCredentials) {
				t.Fatal(name, err)
			}
		}
	}
	for _, name := range []string{"anna", " Invented "} {
		if err := try(name, "wrong password"); !errors.As(err, &limited) {
			t.Errorf("%q is not limited: %v", name, err)
		}
	}

	// All names together have a limit as well.
	c.pass(time.Hour)
	for i := range 20 {
		if err := try(strings.Repeat("x", i+1), password); !errors.Is(err, identity.ErrCredentials) {
			t.Fatal(err)
		}
	}
	if err := try("yet another", password); !errors.As(err, &limited) {
		t.Errorf("invented names are not limited: %v", err)
	}
}

// TestDoors checks that a session works only at its door, and that guessing at
// the remote one does not delay the computer itself.
func TestDoors(t *testing.T) {
	t.Parallel()
	s, c, token := withOwner(t)
	remote := s.Remote()
	remote.SetClock(func() time.Time { return c.t })
	if _, err := remote.Authenticate(t.Context(), token); !errors.Is(err, identity.ErrNoSession) {
		t.Errorf("local session at the remote door: %v", err)
	}
	far, p, err := remote.SignIn(t.Context(), "anna", password, "", "Safari, iPhone")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := remote.Authenticate(t.Context(), far); err != nil {
		t.Error(err)
	}
	if _, err := s.Authenticate(t.Context(), far); !errors.Is(err, identity.ErrNoSession) {
		t.Errorf("remote session at the local door: %v", err)
	}
	sessions, err := s.Sessions(t.Context(), p)
	if err != nil || len(sessions) != 2 {
		t.Fatal(sessions, err)
	}
	for _, one := range sessions {
		if (one.Door == identity.Remote) != (one.Device == "Safari, iPhone") {
			t.Errorf("wrong door: %+v", one)
		}
	}
	var limited identity.RateError
	for i := range 21 {
		_, _, err = remote.SignIn(t.Context(), strings.Repeat("x", i+1), password, "", "")
	}
	if !errors.As(err, &limited) {
		t.Fatalf("the remote door has no limit: %v", err)
	}
	if _, _, err := s.SignIn(t.Context(), "anna", password, "", ""); err != nil {
		t.Errorf("guessing at the remote door delays the computer itself: %v", err)
	}
	// Signing out everywhere means both doors.
	if err := s.SignOut(t.Context(), p, token, true); err != nil {
		t.Fatal(err)
	}
	if _, err := remote.Authenticate(t.Context(), far); !errors.Is(err, identity.ErrNoSession) {
		t.Errorf("remote session survived: %v", err)
	}
}

func TestPasswordHash(t *testing.T) {
	t.Parallel()
	a, b := identity.HashPassword(password), identity.HashPassword(password)
	if a == b || strings.Contains(a, password) || !strings.HasPrefix(a, "$argon2id$v=19$") {
		t.Fatalf("%s %s", a, b)
	}
	if ok, err := identity.VerifyPassword(a, password); !ok || err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "plain", "$argon2i$v=19$m=64,t=1,p=1$AA$AA", strings.Replace(a, "t=1", "t=0", 1), a[:len(a)-4]} {
		if ok, err := identity.VerifyPassword(bad, password); ok || err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestSettings(t *testing.T) {
	t.Parallel()
	s, _, token := withOwner(t)
	p, err := s.Authenticate(t.Context(), token)
	if err != nil || p.Locale != "de" || p.TimeZone != "Europe/Zurich" {
		t.Fatal(p, err)
	}
	if got, err := s.Settings(t.Context(), p); err != nil || got != chosen {
		t.Fatal(got, err)
	}
	if err := s.SaveSettings(t.Context(), p, settings.Personal{Locale: "de", TimeZone: "Local"}); !errors.Is(err, settings.ErrInvalid) {
		t.Error(err)
	}
	if err := s.SaveDefaults(t.Context(), p, settings.Defaults{Currency: "XXX", FiscalYearStartMonth: 1}); !errors.Is(err, settings.ErrInvalid) {
		t.Error(err)
	}
	other := settings.Settings{Locale: "en", TimeZone: "UTC", Currency: "EUR", FiscalYearStartMonth: 1}
	if err := s.SaveSettings(t.Context(), p, settings.Personal{Locale: "en", TimeZone: "UTC"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveDefaults(t.Context(), p, settings.Defaults{Currency: "EUR", FiscalYearStartMonth: 1}); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Settings(t.Context(), p); err != nil || got != other {
		t.Fatal(got, err)
	}
}

// invite returns the token of an invitation to a new shared space.
func invite(t *testing.T, spaces *space.Service, by identity.Person) string {
	t.Helper()
	home, err := spaces.Create(t.Context(), by.ID, space.Shared, space.Details{Name: "Home", Currency: "CHF", FiscalYearStartMonth: 1})
	if err != nil {
		t.Fatal(err)
	}
	scope, err := spaces.Authorize(t.Context(), by.ID, home.ID, space.Manage)
	if err != nil {
		t.Fatal(err)
	}
	token, err := spaces.Invite(t.Context(), scope, space.Editor)
	if err != nil {
		t.Fatal(err)
	}
	return token
}
