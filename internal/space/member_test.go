package space_test

import (
	"errors"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pblumer/moolah/internal/identity"
	"github.com/pblumer/moolah/internal/settings"
	"github.com/pblumer/moolah/internal/space"
	"github.com/pblumer/moolah/internal/storage/sqlite"
	"github.com/pblumer/moolah/internal/vault"
)

var chosen = settings.Settings{Locale: "en", TimeZone: "UTC", Currency: "CHF", FiscalYearStartMonth: 1}

func person(name string) identity.Owner {
	return identity.Owner{LoginName: name, Password: "synthetic password", Settings: chosen}
}

// club is a shared space of Anna in an instance with its own clock.
type club struct {
	t      *testing.T
	people *identity.Service
	*space.Service
	id   string
	anna identity.Person
	// ahead is how far the clock of the spaces is ahead of the real one.
	ahead *atomic.Int64
}

func newClub(t *testing.T) club {
	t.Helper()
	store, err := sqlite.Create(t.Context(), filepath.Join(t.TempDir(), "a.db"), vault.NewDatabaseKey())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	c := club{t: t, people: identity.NewService(store), Service: space.NewService(store), ahead: new(atomic.Int64)}
	c.SetClock(func() time.Time { return time.Now().Add(time.Duration(c.ahead.Load())) })
	if _, c.anna, err = c.people.AddOwner(t.Context(), person("anna")); err != nil {
		t.Fatal(err)
	}
	home, err := c.Create(t.Context(), c.anna.ID, space.Shared, space.Details{Name: "Club", Currency: "CHF", FiscalYearStartMonth: 1})
	if err != nil {
		t.Fatal(err)
	}
	c.id = home.ID
	return c
}

func (c club) pass(d time.Duration) { c.ahead.Add(int64(d)) }

func (c club) scope(p identity.Person, needs space.Capability) space.Scope {
	c.t.Helper()
	scope, err := c.Authorize(c.t.Context(), p.ID, c.id, needs)
	if err != nil {
		c.t.Fatal(err)
	}
	return scope
}

func (c club) link(by identity.Person, role space.Role) string {
	c.t.Helper()
	token, err := c.Invite(c.t.Context(), c.scope(by, space.Manage), role)
	if err != nil {
		c.t.Fatal(err)
	}
	return token
}

// add lets a new person join.
func (c club) add(name string, role space.Role) identity.Person {
	c.t.Helper()
	_, p, err := c.people.Join(c.t.Context(), c.link(c.anna, role), person(name))
	if err != nil {
		c.t.Fatal(err)
	}
	return p
}

func (c club) isMember(p identity.Person) bool {
	_, err := c.Authorize(c.t.Context(), p.ID, c.id, space.View)
	return err == nil
}

// TestLinks checks that every link that does not work gives the same answer
// everywhere, and that joining needs the inviting person to be an owner still.
func TestLinks(t *testing.T) {
	t.Parallel()
	c := newClub(t)
	bea := c.add("bea", space.Owner)
	cid := c.add("cid", space.Viewer)
	if err := c.RemoveMember(t.Context(), c.scope(c.anna, space.Manage), cid.ID); err != nil {
		t.Fatal(err)
	}

	works := c.link(c.anna, space.Reviewer)
	offer, err := c.Offer(t.Context(), works)
	if err != nil || offer.SpaceName != "Club" || offer.Role != space.Reviewer || offer.InvitedBy != "anna" || offer.Currency != "CHF" ||
		time.Until(offer.Expires) > space.InvitationLifetime || time.Until(offer.Expires) < space.InvitationLifetime-time.Hour {
		t.Fatalf("%+v %v", offer, err)
	}
	if _, err := c.Join(t.Context(), bea.ID, works); !errors.Is(err, space.ErrAlreadyMember) {
		t.Error(err)
	}
	if _, _, err := c.people.Join(t.Context(), works, person(" Bea ")); !errors.Is(err, identity.ErrNameTaken) {
		t.Error(err)
	}
	if _, _, err := c.people.Join(t.Context(), works, identity.Owner{LoginName: "dan", Password: "short", Settings: chosen}); !errors.Is(err, identity.ErrPasswordLength) {
		t.Error(err)
	}
	if _, err := c.Offer(t.Context(), works); err != nil {
		t.Error("a refused attempt used up the invitation:", err)
	}

	refused := func(name, token string) {
		t.Helper()
		_, offerErr := c.Offer(t.Context(), token)
		_, joinErr := c.Join(t.Context(), cid.ID, token)
		_, _, newErr := c.people.Join(t.Context(), token, person("dan"))
		for _, err := range []error{offerErr, joinErr, newErr} {
			if err != space.ErrInvitation { //nolint:errorlint // nothing may be added to it
				t.Errorf("%s: %v", name, err)
			}
		}
		if c.isMember(cid) {
			t.Fatalf("%s let somebody in", name)
		}
	}
	refused("empty", "")
	refused("invented", works[1:]+"A")

	withdrawn := c.link(c.anna, space.Viewer)
	open, err := c.Invitations(t.Context(), c.scope(bea, space.Manage))
	if err != nil || len(open) != 2 || open[1].InvitedBy != "anna" || open[1].Role != space.Viewer {
		t.Fatalf("%+v %v", open, err)
	}
	if err := c.Withdraw(t.Context(), c.scope(bea, space.Manage), open[1].ID); err != nil {
		t.Fatal(err)
	}
	if err := c.Withdraw(t.Context(), c.scope(bea, space.Manage), open[1].ID); !errors.Is(err, space.ErrInvitation) {
		t.Error(err)
	}
	refused("withdrawn", withdrawn)

	demoted := c.link(bea, space.Viewer)
	for _, role := range []space.Role{space.Editor, space.Owner} {
		if err := c.ChangeRole(t.Context(), c.scope(c.anna, space.Manage), bea.ID, role); err != nil {
			t.Fatal(err)
		}
		refused("from somebody who was "+string(role)+" afterwards", demoted)
	}

	blocked := c.link(bea, space.Viewer)
	if err := c.people.Block(t.Context(), c.anna, bea.ID); err != nil {
		t.Fatal(err)
	}
	refused("from a blocked person", blocked)
	if err := c.people.Unblock(t.Context(), c.anna, bea.ID); err != nil {
		t.Fatal(err)
	}
	refused("from a person who was blocked", blocked)

	left := c.link(bea, space.Viewer)
	if err := c.Leave(t.Context(), c.scope(bea, space.View)); err != nil {
		t.Fatal(err)
	}
	refused("from somebody who left", left)

	if _, err := c.Join(t.Context(), bea.ID, works); err != nil {
		t.Fatal(err)
	}
	refused("used", works)

	c.pass(time.Hour)
	expired := c.link(c.anna, space.Viewer)
	c.pass(space.InvitationLifetime)
	// The other half, creating an account, is TestJoin in internal/identity.
	_, offerErr := c.Offer(t.Context(), expired)
	_, joinErr := c.Join(t.Context(), cid.ID, expired)
	if !errors.Is(offerErr, space.ErrInvitation) || !errors.Is(joinErr, space.ErrInvitation) {
		t.Error(offerErr, joinErr)
	}
	if open, err := c.Invitations(t.Context(), c.scope(c.anna, space.Manage)); err != nil || len(open) != 0 {
		t.Errorf("%+v %v", open, err)
	}
}

// TestLinkOnce opens one link several times at the same moment, with and
// without an account.
func TestLinkOnce(t *testing.T) {
	t.Parallel()
	c := newClub(t)
	var known []identity.Person
	for _, name := range []string{"bea", "cid"} {
		p := c.add(name, space.Viewer)
		if err := c.Leave(t.Context(), c.scope(p, space.View)); err != nil {
			t.Fatal(err)
		}
		known = append(known, p)
	}
	token := c.link(c.anna, space.Editor)
	var joined atomic.Int32
	var wait sync.WaitGroup
	count := func(err error) {
		if err == nil {
			joined.Add(1)
		} else if !errors.Is(err, space.ErrInvitation) {
			t.Error(err)
		}
	}
	for _, p := range known {
		wait.Go(func() { _, err := c.Join(t.Context(), p.ID, token); count(err) })
	}
	for _, name := range []string{"dan", "eva"} {
		wait.Go(func() { _, _, err := c.people.Join(t.Context(), token, person(name)); count(err) })
	}
	wait.Wait()
	members, err := c.Members(t.Context(), c.scope(c.anna, space.View))
	if err != nil || joined.Load() != 1 || len(members) != 2 || members[0].LoginName != "anna" || members[1].Role != space.Editor {
		t.Fatalf("%d joined: %+v %v", joined.Load(), members, err)
	}
	people, err := c.people.People(t.Context(), c.anna)
	if err != nil {
		t.Fatal(err)
	}
	accounts := 3
	if name := members[1].LoginName; name == "dan" || name == "eva" {
		accounts++
	}
	if len(people) != accounts {
		t.Errorf("a refused attempt left an account: %+v", people)
	}
}

// TestLastOwner lets two owners give up or push each other out at the same
// moment: one always remains, and it is one who can sign in.
func TestLastOwner(t *testing.T) {
	t.Parallel()
	c := newClub(t)
	anna := c.scope(c.anna, space.Manage)
	if err := c.Leave(t.Context(), anna); !errors.Is(err, space.ErrLastOwner) {
		t.Error(err)
	}
	if err := c.RemoveMember(t.Context(), anna, c.anna.ID); !errors.Is(err, space.ErrLastOwner) {
		t.Error(err)
	}
	if err := c.ChangeRole(t.Context(), anna, c.anna.ID, space.Viewer); !errors.Is(err, space.ErrLastOwner) {
		t.Error(err)
	}
	for _, err := range []error{c.ChangeRole(t.Context(), anna, "unknown", space.Viewer), c.ChangeRole(t.Context(), anna, "unknown", space.Owner),
		c.RemoveMember(t.Context(), anna, "unknown")} {
		if !errors.Is(err, space.ErrNoMember) {
			t.Error(err)
		}
	}
	bea := c.add("bea", space.Owner)
	owners := map[string]identity.Person{c.anna.ID: c.anna, bea.ID: bea}
	both := [2]func(by space.Scope, other string) error{
		func(by space.Scope, _ string) error { return c.Leave(t.Context(), by) },
		func(by space.Scope, other string) error {
			return c.ChangeRole(t.Context(), by, other, space.Viewer)
		},
	}
	for round := range 12 {
		a, b := c.scope(c.anna, space.Manage), c.scope(bea, space.Manage)
		var wait sync.WaitGroup
		var results [2]error
		wait.Go(func() { results[0] = both[round%2](a, bea.ID) })
		wait.Go(func() { results[1] = both[round/2%2](b, c.anna.ID) })
		wait.Wait()
		var left *identity.Person
		var other identity.Person
		for _, p := range owners {
			if scope, err := c.Authorize(t.Context(), p.ID, c.id, space.Manage); err == nil && scope.Role() == space.Owner {
				left = &p
			} else {
				other = p
			}
		}
		if left == nil {
			t.Fatalf("round %d: no owner left: %v", round, results)
		}
		for _, err := range results {
			if err != nil && !errors.Is(err, space.ErrLastOwner) && !errors.Is(err, space.ErrForbidden) && !errors.Is(err, space.ErrNoMember) {
				t.Errorf("round %d: %v", round, err)
			}
		}
		if other.ID == "" {
			continue // both are still owners
		}
		if c.isMember(other) {
			if err := c.ChangeRole(t.Context(), c.scope(*left, space.Manage), other.ID, space.Owner); err != nil {
				t.Fatal(err)
			}
		} else if _, err := c.Join(t.Context(), other.ID, c.link(*left, space.Owner)); err != nil {
			t.Fatal(err)
		}
	}

	// Somebody who is blocked cannot look after the space.
	if err := c.people.Block(t.Context(), c.anna, bea.ID); err != nil {
		t.Fatal(err)
	}
	if err := c.Leave(t.Context(), c.scope(c.anna, space.View)); !errors.Is(err, space.ErrLastOwner) {
		t.Error("only a blocked owner is left:", err)
	}
	if err := c.RemoveMember(t.Context(), c.scope(c.anna, space.Manage), bea.ID); err != nil {
		t.Error(err)
	}
}

// TestOldScope uses a permission from before the role changed.
func TestOldScope(t *testing.T) {
	t.Parallel()
	c := newClub(t)
	bea := c.add("bea", space.Owner)
	old := c.scope(bea, space.Manage)
	if err := c.ChangeRole(t.Context(), c.scope(c.anna, space.Manage), bea.ID, space.Editor); err != nil {
		t.Fatal(err)
	}
	_, inviteErr := c.Invite(t.Context(), old, space.Owner)
	for name, err := range map[string]error{"invite": inviteErr, "role": c.ChangeRole(t.Context(), old, bea.ID, space.Owner),
		"remove": c.RemoveMember(t.Context(), old, c.anna.ID), "withdraw": c.Withdraw(t.Context(), old, "x")} {
		if !errors.Is(err, space.ErrForbidden) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// TestJoinIsLimited: a link does not help to find out names at will.
func TestJoinIsLimited(t *testing.T) {
	t.Parallel()
	c := newClub(t)
	token := c.link(c.anna, space.Viewer)
	var limited identity.RateError
	for range 10 {
		_, _, err := c.people.Join(t.Context(), token, person("anna"))
		if errors.As(err, &limited) {
			return
		}
		if !errors.Is(err, identity.ErrNameTaken) {
			t.Fatal(err)
		}
	}
	t.Error("no limit")
}
