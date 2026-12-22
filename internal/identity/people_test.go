package identity_test

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/pblumer/moolah/internal/identity"
	"github.com/pblumer/moolah/internal/settings"
)

// withPeople has Anna, the administrator, and Bea; both are signed in.
func withPeople(t *testing.T) (s *identity.Service, c *clock, anna, bea identity.Person, beaToken string) {
	t.Helper()
	s, c, token := withOwner(t)
	anna, err := s.Authenticate(t.Context(), token)
	if err != nil || !anna.Administrator {
		t.Fatal(anna, err)
	}
	if _, err := s.AddPerson(t.Context(), anna, owner("bea", password)); err != nil {
		t.Fatal(err)
	}
	beaToken, bea, err = s.SignIn(t.Context(), "bea", password, "", "Firefox, Linux")
	if err != nil || bea.Administrator {
		t.Fatal(bea, err)
	}
	return s, c, anna, bea, beaToken
}

func TestAdministrator(t *testing.T) {
	t.Parallel()
	s, c, anna, bea, beaToken := withPeople(t)
	defaults := settings.Defaults{Currency: "EUR", FiscalYearStartMonth: 1}

	// Bea may do nothing of this, also not to herself.
	if err := s.SaveDefaults(t.Context(), bea, defaults); !errors.Is(err, identity.ErrNotAdministrator) {
		t.Error(err)
	}
	if people, err := s.People(t.Context(), bea); !errors.Is(err, identity.ErrNotAdministrator) || people != nil {
		t.Error(people, err)
	}
	decisions := map[string]func(by identity.Person, id string) error{
		"block":    func(by identity.Person, id string) error { return s.Block(t.Context(), by, id) },
		"unblock":  func(by identity.Person, id string) error { return s.Unblock(t.Context(), by, id) },
		"handover": func(by identity.Person, id string) error { return s.HandOver(t.Context(), by, id) },
	}
	for name, decide := range decisions {
		for _, id := range []string{anna.ID, bea.ID, "unknown"} {
			if err := decide(bea, id); !errors.Is(err, identity.ErrNotAdministrator) {
				t.Errorf("%s by Bea: %v", name, err)
			}
		}
		// Neither the administrator nor somebody unknown; unblocking needs a block.
		for _, id := range []string{anna.ID, "unknown"} {
			if err := decide(anna, id); !errors.Is(err, identity.ErrPerson) {
				t.Errorf("%s %s: %v", name, id, err)
			}
		}
	}
	if got, err := s.Settings(t.Context(), bea); err != nil || got.Currency != "CHF" {
		t.Error("the refusal changed something", got, err)
	}

	c.pass(time.Minute)
	if err := s.Block(t.Context(), anna, bea.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate(t.Context(), beaToken); !errors.Is(err, identity.ErrNoSession) {
		t.Error("a blocked person still has a session:", err)
	}
	if _, _, err := s.SignIn(t.Context(), "bea", password, "", ""); !errors.Is(err, identity.ErrBlocked) {
		t.Error(err)
	}
	if _, _, err := s.SignIn(t.Context(), "bea", "wrong password", "", ""); !errors.Is(err, identity.ErrCredentials) || errors.Is(err, identity.ErrBlocked) {
		t.Error("a stranger learns of the block:", err)
	}
	for name, err := range map[string]error{"block twice": decisions["block"](anna, bea.ID), "hand over to a blocked person": decisions["handover"](anna, bea.ID)} {
		if !errors.Is(err, identity.ErrPerson) {
			t.Errorf("%s: %v", name, err)
		}
	}
	people, err := s.People(t.Context(), anna)
	if err != nil || len(people) != 2 || !people[0].Administrator || people[1].Administrator || people[1].LoginName != "bea" ||
		!people[0].Blocked.IsZero() || !people[1].Blocked.Equal(c.t) || !people[1].SignedIn.Equal(c.t.Add(-time.Minute)) {
		t.Fatalf("%+v %v", people, err)
	}
	if err := s.Unblock(t.Context(), anna, bea.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate(t.Context(), beaToken); err == nil {
		t.Error("an ended session came back")
	}
	if beaToken, _, err = s.SignIn(t.Context(), "bea", password, "", ""); err != nil {
		t.Fatal(err)
	}

	// Handing over ends the right of the first at once, and hers begins.
	if err := s.HandOver(t.Context(), anna, bea.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveDefaults(t.Context(), anna, defaults); !errors.Is(err, identity.ErrNotAdministrator) {
		t.Error(err)
	}
	if bea, err = s.Authenticate(t.Context(), beaToken); err != nil || !bea.Administrator {
		t.Fatal(bea, err)
	}
	if err := s.SaveDefaults(t.Context(), bea, defaults); err != nil {
		t.Error(err)
	}
}

// TestOneAdministrator lets two decisions compete: whatever wins, there is
// exactly one administrator, who is not blocked.
func TestOneAdministrator(t *testing.T) {
	t.Parallel()
	s, _, anna, bea, _ := withPeople(t)
	for range 10 {
		var wait sync.WaitGroup
		for _, decide := range []func(){
			func() { _ = s.HandOver(t.Context(), anna, bea.ID) },
			func() { _ = s.Block(t.Context(), anna, bea.ID) },
			func() { _ = s.Block(t.Context(), bea, anna.ID) },
		} {
			wait.Go(decide)
		}
		wait.Wait()
		people, err := s.People(t.Context(), anna)
		if errors.Is(err, identity.ErrNotAdministrator) {
			people, err = s.People(t.Context(), bea)
		}
		if err != nil {
			t.Fatal(err)
		}
		administrators := 0
		for _, m := range people {
			if m.Administrator {
				administrators++
				if !m.Blocked.IsZero() {
					t.Fatalf("blocked administrator: %+v", people)
				}
			}
		}
		if administrators != 1 {
			t.Fatalf("%+v", people)
		}
		// Back to the start.
		for _, by := range []identity.Person{anna, bea} {
			_ = s.Unblock(t.Context(), by, anna.ID)
			_ = s.Unblock(t.Context(), by, bea.ID)
		}
		_ = s.HandOver(t.Context(), bea, anna.ID)
	}
}

func TestChangePassword(t *testing.T) {
	t.Parallel()
	s, c, _, bea, token := withPeople(t)
	other, _, err := s.SignIn(t.Context(), "bea", password, "", "")
	if err != nil {
		t.Fatal(err)
	}
	const next = "another password"
	if err := s.ChangePassword(t.Context(), bea, token, password, "short"); !errors.Is(err, identity.ErrPasswordLength) {
		t.Error(err)
	}
	if err := s.ChangePassword(t.Context(), bea, token, "wrong password", next); !errors.Is(err, identity.ErrCurrentPassword) {
		t.Error(err)
	}
	if _, err := s.Authenticate(t.Context(), other); err != nil {
		t.Error("a refused change ended a session")
	}
	if err := s.ChangePassword(t.Context(), bea, token, password, next); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate(t.Context(), token); err != nil {
		t.Error("the own session ended:", err)
	}
	if _, err := s.Authenticate(t.Context(), other); !errors.Is(err, identity.ErrNoSession) {
		t.Error("another session survived:", err)
	}
	if _, _, err := s.SignIn(t.Context(), "bea", password, "", ""); !errors.Is(err, identity.ErrCredentials) {
		t.Error("the old password works:", err)
	}
	// bea still holds the old hash, like a request that was already running.
	if err := s.ChangePassword(t.Context(), bea, token, password, "a third password"); !errors.Is(err, identity.ErrCurrentPassword) {
		t.Error(err)
	}
	// Whoever finds an open browser cannot guess at will.
	if bea, err = s.Authenticate(t.Context(), token); err != nil {
		t.Fatal(err)
	}
	c.pass(time.Minute)
	var limited identity.RateError
	for range 10 {
		if err = s.ChangePassword(t.Context(), bea, token, "wrong password", next); errors.As(err, &limited) {
			return
		}
	}
	t.Error("guessing is not limited:", err)
}

func TestSessions(t *testing.T) {
	t.Parallel()
	s, c, anna, bea, token := withPeople(t)
	c.pass(30 * time.Minute)
	if _, _, err := s.SignIn(t.Context(), "bea", password, "", "Safari, iPhone"); err != nil {
		t.Fatal(err)
	}
	list, err := s.Sessions(t.Context(), bea)
	if err != nil || len(list) != 2 || list[0].Device != "Safari, iPhone" || list[1].Device != "Firefox, Linux" ||
		list[0].IsCurrent(token) || !list[1].IsCurrent(token) || list[0].ID == list[1].ID {
		t.Fatalf("%+v %v", list, err)
	}
	if err := s.EndSession(t.Context(), anna, list[0].ID); !errors.Is(err, identity.ErrUnknownSession) {
		t.Error("a session of somebody else:", err)
	}
	if err := s.EndSession(t.Context(), bea, list[1].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate(t.Context(), token); !errors.Is(err, identity.ErrNoSession) {
		t.Error(err)
	}
	c.pass(identity.SessionIdle)
	if list, err := s.Sessions(t.Context(), bea); err != nil || len(list) != 0 {
		t.Errorf("ended sessions are listed: %+v %v", list, err)
	}
}
