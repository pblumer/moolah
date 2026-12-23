package httpserver

import (
	"net/http"
	"time"

	"github.com/pblumer/moolah/internal/app"
	"github.com/pblumer/moolah/internal/space"
)

type spaceMemberView struct {
	ID        string     `json:"id"`
	LoginName string     `json:"login_name"`
	Role      space.Role `json:"role"`
	Since     time.Time  `json:"since"`
	You       bool       `json:"you"`
}

func (a *api) listMembers(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	members, err := c.spaces.Members(r.Context(), scope)
	if err != nil {
		a.fail(w, err)
		return
	}
	out := make([]spaceMemberView, len(members))
	for i, m := range members {
		out[i] = spaceMemberView{m.PersonID, m.LoginName, m.Role, m.Since, m.PersonID == c.person.ID}
	}
	reply(w, http.StatusOK, map[string]any{"members": out})
}

type roleInput struct {
	Role space.Role `json:"role"`
}

func (a *api) changeRole(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	var in roleInput
	if !a.read(w, r, &in) {
		return
	}
	a.noContent(w, c.spaces.ChangeRole(r.Context(), scope, r.PathValue("member"), in.Role))
}

func (a *api) removeMember(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	a.noContent(w, c.spaces.RemoveMember(r.Context(), scope, r.PathValue("member")))
}

func (a *api) leaveSpace(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	a.noContent(w, c.spaces.Leave(r.Context(), scope))
}

type invitationView struct {
	ID        string     `json:"id"`
	Role      space.Role `json:"role"`
	InvitedBy string     `json:"invited_by"`
	Created   time.Time  `json:"created"`
	Expires   time.Time  `json:"expires"`
}

func (a *api) listInvitations(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	open, err := c.spaces.Invitations(r.Context(), scope)
	if err != nil {
		a.fail(w, err)
		return
	}
	out := make([]invitationView, len(open))
	for i, one := range open {
		out[i] = invitationView(one)
	}
	reply(w, http.StatusOK, map[string]any{"invitations": out})
}

// invite answers with the token, which is shown once and never stored. The
// page makes the link, with the address for other devices if there is one:
// somebody at the computer itself would otherwise pass on a link to 127.0.0.1.
func (a *api) invite(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	var in roleInput
	if !a.read(w, r, &in) {
		return
	}
	token, err := c.spaces.Invite(r.Context(), scope, in.Role)
	if err != nil {
		a.fail(w, err)
		return
	}
	reply(w, http.StatusCreated, map[string]string{"token": token, "address": a.publicAddress})
}

func (a *api) withdrawInvitation(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	a.noContent(w, c.spaces.Withdraw(r.Context(), scope, r.PathValue("invitation")))
}

type invitationToken struct {
	Token string `json:"token"`
}

// offer is public: whoever has the link learns what it is for. The token is
// in the body, so that no log of addresses contains it.
func (a *api) offer(w http.ResponseWriter, r *http.Request) {
	var in invitationToken
	if !a.read(w, r, &in) {
		return
	}
	if a.identity() == nil {
		a.fail(w, app.ErrWrongState)
		return
	}
	o, err := a.app.Spaces().Offer(r.Context(), in.Token)
	if err != nil {
		a.fail(w, err)
		return
	}
	reply(w, http.StatusOK, map[string]any{"space": o.SpaceName, "role": o.Role, "invited_by": o.InvitedBy, "expires": o.Expires,
		"currency": o.Currency, "fiscal_year_start_month": o.FiscalYearStartMonth})
}

// joinAsNew is public: the invitation is the permission for an account.
func (a *api) joinAsNew(w http.ResponseWriter, r *http.Request) {
	var in struct {
		invitationToken
		personInput
	}
	if !a.read(w, r, &in) {
		return
	}
	service := a.identity()
	if service == nil {
		a.fail(w, app.ErrWrongState)
		return
	}
	token, p, err := service.Join(r.Context(), in.Token, in.owner(r))
	a.welcome(w, token, p, err)
}

func (a *api) join(w http.ResponseWriter, r *http.Request, c caller) {
	var in invitationToken
	if !a.read(w, r, &in) {
		return
	}
	id, err := c.spaces.Join(r.Context(), c.person.ID, in.Token)
	if err != nil {
		a.fail(w, err)
		return
	}
	reply(w, http.StatusOK, map[string]string{"space_id": id})
}
