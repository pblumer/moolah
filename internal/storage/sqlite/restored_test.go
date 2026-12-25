package sqlite

import (
	"errors"
	"testing"
	"time"

	"github.com/pblumer/moolah/internal/identity"
)

// TestRestoredSignsOut: a session in a backup may have been ended since, for
// example that of a lost device.
func TestRestoredSignsOut(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	newBook(t, s, "anna")
	if err := s.SetPassword(t.Context(), "anna", "x"); err != nil {
		t.Fatal(err)
	}
	token := identity.TokenHash{1}
	at := time.Now()
	session := identity.Session{ID: "one", Token: token, PersonID: "anna", Device: "Firefox, Linux", Door: identity.Remote, Created: at, LastSeen: at, Until: at.Add(time.Hour)}
	if err := s.CreateSession(t.Context(), session, "x", identity.TokenHash{}, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.SessionByToken(t.Context(), token); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkRestored(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.SessionByToken(t.Context(), token); !errors.Is(err, identity.ErrNotFound) {
		t.Errorf("the session goes on: %v", err)
	}
}
