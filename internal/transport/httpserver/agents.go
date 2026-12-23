package httpserver

import (
	"context"
	"crypto/sha256"
	"errors"
	"net/http"

	"github.com/pblumer/moolah/internal/agent"
	"github.com/pblumer/moolah/internal/app"
	"github.com/pblumer/moolah/internal/transport/mcpserver"
)

// mcpAgents lets /mcp find agents once the instance is open.
type mcpAgents struct{ app *app.App }

func (m mcpAgents) Agent(ctx context.Context, hash [sha256.Size]byte) (mcpserver.Agent, error) {
	agents := m.app.Agents()
	if agents == nil {
		return mcpserver.Agent{}, mcpserver.ErrRefused
	}
	a, err := agents.Authenticate(ctx, hash)
	if errors.Is(err, agent.ErrRefused) {
		return mcpserver.Agent{}, mcpserver.ErrRefused
	}
	if err != nil {
		return mcpserver.Agent{}, err
	}
	return mcpserver.Agent{ID: a.ID, Principal: a}, nil
}

func (m mcpAgents) Called(ctx context.Context, a mcpserver.Agent, spaceID, tool, outcome string) error {
	agents := m.app.Agents()
	if agents == nil {
		return mcpserver.ErrRefused
	}
	return agents.Called(ctx, agent.Agent{ID: a.ID}, spaceID, tool, outcome)
}

// The routes below are for people only: an agent token never opens a session
// (ADR-0015). Each returns only agents of the person who asks.

func (a *api) listAgents(w http.ResponseWriter, r *http.Request, c caller) {
	agents, err := c.agents.List(r.Context(), c.person.ID)
	if err != nil {
		a.fail(w, err)
		return
	}
	reply(w, http.StatusOK, map[string]any{"agents": agents, "default_days": agent.DefaultDays, "max_days": agent.MaxDays, "address": a.agentAddress})
}

type tokenView struct {
	Agent agent.Agent `json:"agent"`
	// Token is shown once and never stored.
	Token string `json:"token"`
}

func (a *api) createAgent(w http.ResponseWriter, r *http.Request, c caller) {
	var in agent.Input
	if !a.read(w, r, &in) {
		return
	}
	created, token, err := c.agents.Create(r.Context(), c.person.ID, in)
	if err != nil {
		a.fail(w, err)
		return
	}
	reply(w, http.StatusCreated, tokenView{created, token})
}

func (a *api) changeAgent(w http.ResponseWriter, r *http.Request, c caller) {
	var in struct {
		Version int64 `json:"version"`
		agent.Input
	}
	if !a.read(w, r, &in) {
		return
	}
	changed, err := c.agents.Change(r.Context(), c.person.ID, r.PathValue("agent"), in.Version, in.Input)
	if err != nil {
		a.fail(w, err)
		return
	}
	reply(w, http.StatusOK, changed)
}

func (a *api) renewAgent(w http.ResponseWriter, r *http.Request, c caller) {
	var in struct {
		Version int64 `json:"version"`
		Days    int   `json:"days"`
	}
	if !a.read(w, r, &in) {
		return
	}
	renewed, token, err := c.agents.Renew(r.Context(), c.person.ID, r.PathValue("agent"), in.Version, in.Days)
	if err != nil {
		a.fail(w, err)
		return
	}
	reply(w, http.StatusOK, tokenView{renewed, token})
}

func (a *api) revokeAgent(w http.ResponseWriter, r *http.Request, c caller) {
	var in struct {
		Version int64 `json:"version"`
	}
	if !a.read(w, r, &in) {
		return
	}
	revoked, err := c.agents.Revoke(r.Context(), c.person.ID, r.PathValue("agent"), in.Version)
	if err != nil {
		a.fail(w, err)
		return
	}
	reply(w, http.StatusOK, revoked)
}
