package httpserver

import (
	"errors"
	"strings"
	"testing"
	"uuid"

	"github.com/pblumer/moolah/internal/agent"
	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/space"
)

// TestInvitation goes through the routes of the page before joining. The rules
// are tested in internal/space.
func TestInvitation(t *testing.T) {
	t.Parallel()
	h := newHousehold(t)
	anna := h.people["owner"]
	path := "/api/v1/spaces/" + h.shared
	token := h.invite(t, "owner", "editor")
	link := `{"token":"` + token + `"}`
	visitor := &client{t: t, handler: anna.handler}
	status, offer, _ := visitor.do("POST", "/api/v1/invitation", link)
	if status != 200 || offer["space"] != "Home" || offer["role"] != "editor" || offer["invited_by"] != "anna" || offer["currency"] != "CHF" || len(offer) != 6 {
		t.Fatal(status, offer)
	}
	if raw := h.raw(t, "owner", path+"/invitations"); strings.Contains(raw, token) || !strings.Contains(raw, `"role":"editor"`) {
		t.Error("the token must be shown once only:", raw)
	}
	if status, _, _ := visitor.do("GET", path+"/members", ""); status != 401 {
		t.Error("an invitation is no sign-in:", status)
	}
	for body, want := range map[string]string{
		newPerson(token, "Anna"): "login_name_taken", newPerson("invented", "cid"): "invitation_invalid", newPerson("", "cid"): "invitation_invalid",
		strings.Replace(newPerson(token, "cid"), password, "short", 1): "password_length", strings.Replace(newPerson(token, "cid"), "EUR", "XXX", 1): "settings_invalid",
	} {
		if status, got, _ := visitor.do("POST", "/api/v1/invitation/person", body); status < 400 || code(got) != want {
			t.Errorf("%s: %d %v", want, status, got)
		}
	}
	if visitor.cookie != nil {
		t.Error("a refused person is signed in")
	}
	if status, got, _ := h.people["viewer"].do("POST", "/api/v1/invitation/membership", link); status != 409 || code(got) != "already_member" {
		t.Error(status, got)
	}
	if status, got, _ := visitor.do("POST", "/api/v1/invitation/person", newPerson(token, "cid")); status != 201 || got["state"] != "signed_in" {
		t.Fatal(status, got)
	}
	if status, got, _ := h.people["stranger"].do("POST", "/api/v1/invitation/membership", link); status != 404 || code(got) != "invitation_invalid" {
		t.Error(status, got)
	}
	// Everybody sees the members, and nothing about them beyond the space.
	_, got, _ := visitor.do("GET", path+"/members", "")
	members := got["members"].([]any)
	for _, m := range members {
		if m := m.(map[string]any); m["you"] != (m["login_name"] == "cid") || len(m) != 5 {
			t.Error(m)
		}
	}
	if len(members) != 5 {
		t.Error(got)
	}
	if status, got, _ := anna.do("POST", "/api/v1/spaces/"+h.private+"/invitations", `{"role":"viewer"}`); status != 422 || code(got) != "member_not_possible" {
		t.Error("a private space invites:", status, got)
	}
}

// TestRemovedMember checks that nothing of a removed member reaches the space
// any more, also not when they join again.
func TestRemovedMember(t *testing.T) {
	t.Parallel()
	h := newHousehold(t)
	ctx, anna, editor := t.Context(), h.people["owner"], h.people["editor"]
	path := "/api/v1/spaces/" + h.shared
	fill := h.fill(t, "owner", "")
	recorded := h.post(t, "editor", path+"/transactions", fill(`{"operation":"`+uuid.New().String()+`",`+spending))["id"].(string)

	h.setRole(t, "editor", "owner") // only owners can give agents access
	person, err := h.app.Identity().Authenticate(ctx, editor.cookie.Value)
	if err != nil {
		t.Fatal(err)
	}
	bot, _, err := h.app.Agents().Create(ctx, person.ID, agent.Input{Name: "Bot", Grants: []agent.GrantInput{
		{SpaceID: h.shared, Level: agent.Propose}, {SpaceID: h.ownSpace(t, "editor"), Level: agent.Read}}})
	if err != nil {
		t.Fatal(err)
	}
	scope, _, err := h.app.Agents().Scope(ctx, bot, h.shared, space.View)
	if err != nil {
		t.Fatal(err)
	}
	proposal, err := h.app.Ledger().Propose(ctx, scope, uuid.New().String(), ledger.ProposeRecord, ledger.Input{Kind: ledger.Spending, Date: "2026-01-02",
		AccountID: fill("{account}"), Parts: []ledger.InputPart{{CategoryID: fill("{category}"), Amount: "12.50"}}}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	invitation := h.invite(t, "editor", "viewer")

	member := path + "/members/" + h.member(t, "editor")
	if status, got, _ := anna.do("POST", member+"/removal", ""); status != 204 {
		t.Fatal(status, got)
	}
	if status, got, _ := anna.do("POST", member+"/removal", ""); status != 404 || code(got) != "member_not_found" {
		t.Error(status, got)
	}
	gone := func(when string) {
		t.Helper()
		now, err := h.app.Agents().List(ctx, person.ID)
		if err != nil || len(now) != 1 || len(now[0].Grants) != 1 {
			t.Fatalf("%s: %+v %v", when, now, err)
		}
		if _, _, err := h.app.Agents().Scope(ctx, now[0], h.shared, space.View); err == nil {
			t.Errorf("%s: the agent has a new grant", when)
		}
		if status, got, _ := anna.do("POST", path+"/proposals/"+proposal.ID+"/approval", `{"hash":"`+proposal.Hash+`"}`); status != 409 || code(got) != "proposal_decided" {
			t.Errorf("%s: the proposal: %d %v", when, status, got)
		}
		if status, got, _ := h.people["stranger"].do("POST", "/api/v1/invitation/membership", `{"token":"`+invitation+`"}`); status != 404 {
			t.Errorf("%s: the invitation: %d %v", when, status, got)
		}
	}
	for _, route := range []string{"", "/members", "/accounts", "/transactions/" + recorded, "/search"} {
		if status, got, _ := editor.do("GET", path+route, ""); status != 404 || code(got) != "space_not_found" {
			t.Errorf("%s: %d %v", route, status, got)
		}
	}
	gone("removed")
	// An agent whose request was already running still has the old grant.
	if _, _, err := h.app.Agents().Scope(ctx, bot, h.shared, space.View); !errors.Is(err, space.ErrNotFound) {
		t.Error(err)
	}
	if raw := h.raw(t, "owner", path+"/transactions/"+recorded); !strings.Contains(raw, `"created_by":"editor"`) {
		t.Error("the name is gone:", raw)
	}

	h.afterLeaving(t, "editor")
	h.setRole(t, "editor", "owner")
	if status, _, _ := editor.do("GET", path, ""); status != 200 {
		t.Error("joining again:", status)
	}
	gone("joined again")
}
