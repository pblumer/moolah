package httpserver

import (
	"net/http"

	"github.com/pblumer/moolah/internal/space"
)

// Proposals of agents for people to approve or refuse (M5.5). Agents cannot
// reach these routes: the REST API refuses their tokens, and the ledger lets
// only people decide.

func (a *api) listProposals(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	all, err := c.ledger.Proposals(r.Context(), scope)
	if err != nil {
		a.fail(w, err)
		return
	}
	reply(w, http.StatusOK, all)
}

// decision names the proposal by its hash, so that a person approves exactly
// what the page showed.
type decision struct {
	Hash string `json:"hash"`
}

func (a *api) approveProposal(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	var in decision
	if !a.read(w, r, &in) {
		return
	}
	p, err := c.ledger.Approve(r.Context(), scope, r.PathValue("proposal"), in.Hash)
	if err != nil {
		a.fail(w, err)
		return
	}
	reply(w, http.StatusOK, p)
}

func (a *api) refuseProposal(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	var in decision
	if !a.read(w, r, &in) {
		return
	}
	p, err := c.ledger.Refuse(r.Context(), scope, r.PathValue("proposal"), in.Hash)
	if err != nil {
		a.fail(w, err)
		return
	}
	reply(w, http.StatusOK, p)
}
