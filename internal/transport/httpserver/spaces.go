package httpserver

import (
	"net/http"

	"github.com/pblumer/moolah/internal/space"
)

func (a *api) listSpaces(w http.ResponseWriter, r *http.Request, c caller) {
	list, err := c.spaces.List(r.Context(), c.person.ID)
	if err != nil {
		a.fail(w, err)
		return
	}
	reply(w, http.StatusOK, list)
}

func (a *api) createSpace(w http.ResponseWriter, r *http.Request, c caller) {
	var in struct {
		Kind space.Kind `json:"kind"`
		space.Details
	}
	if !a.read(w, r, &in) {
		return
	}
	created, err := c.spaces.Create(r.Context(), c.person.ID, in.Kind, in.Details)
	if err != nil {
		a.fail(w, err)
		return
	}
	reply(w, http.StatusCreated, created)
}

func (a *api) getSpace(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	found, err := c.spaces.Get(r.Context(), scope)
	if err != nil {
		a.fail(w, err)
		return
	}
	reply(w, http.StatusOK, found)
}

func (a *api) updateSpace(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	var in struct {
		Version int64 `json:"version"`
		space.Details
	}
	if !a.read(w, r, &in) {
		return
	}
	updated, err := c.spaces.Update(r.Context(), scope, in.Version, in.Details)
	if err != nil {
		a.fail(w, err)
		return
	}
	reply(w, http.StatusOK, updated)
}
