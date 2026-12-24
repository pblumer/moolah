package httpserver

import (
	"net/http"
	"time"

	"github.com/pblumer/moolah/internal/activity"
	"github.com/pblumer/moolah/internal/space"
)

type eventView struct {
	ID            string    `json:"id"`
	At            time.Time `json:"at"`
	Action        string    `json:"action"`
	Outcome       string    `json:"outcome"`
	Person        string    `json:"person,omitempty"`
	Agent         string    `json:"agent,omitempty"`
	Name          string    `json:"name,omitempty"`
	Month         string    `json:"month,omitempty"`
	TransactionID string    `json:"transaction_id,omitempty"`
	Date          string    `json:"date,omitempty"`
	ImportID      string    `json:"import_id,omitempty"`
}

func (a *api) replyActivity(w http.ResponseWriter, events []activity.Event, next string, err error) {
	if err != nil {
		a.fail(w, err)
		return
	}
	out := struct {
		Events []eventView `json:"events"`
		Next   string      `json:"next,omitempty"`
	}{make([]eventView, len(events)), next}
	for i, e := range events {
		out.Events[i] = eventView(e)
	}
	reply(w, http.StatusOK, out)
}

func (a *api) spaceActivity(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	events, next, err := c.activity.Space(r.Context(), scope, r.URL.Query().Get("after"))
	a.replyActivity(w, events, next, err)
}

func (a *api) ownActivity(w http.ResponseWriter, r *http.Request, c caller) {
	events, next, err := c.activity.Own(r.Context(), c.person.ID, r.URL.Query().Get("after"))
	a.replyActivity(w, events, next, err)
}
