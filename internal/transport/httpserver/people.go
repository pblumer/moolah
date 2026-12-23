package httpserver

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/pblumer/moolah/internal/identity"
	"github.com/pblumer/moolah/internal/settings"
)

// device describes the browser of a request coarsely, so that a person can
// tell their sessions apart. Browsers can claim anything, so nothing depends
// on it, and only names from here are stored.
func device(r *http.Request) string {
	agent := r.UserAgent()
	first := func(names [][2]string) string {
		for _, n := range names {
			if strings.Contains(agent, n[0]) {
				return n[1]
			}
		}
		return ""
	}
	// The order matters: Edge also claims to be Chrome, and Chrome Safari.
	browser := first([][2]string{{"Edg", "Edge"}, {"OPR/", "Opera"}, {"Firefox/", "Firefox"}, {"FxiOS/", "Firefox"},
		{"CriOS/", "Chrome"}, {"Chrome/", "Chrome"}, {"Safari/", "Safari"}})
	system := first([][2]string{{"iPhone", "iPhone"}, {"iPad", "iPad"}, {"Android", "Android"}, {"Windows", "Windows"},
		{"CrOS", "ChromeOS"}, {"Mac OS X", "macOS"}, {"Linux", "Linux"}})
	if browser == "" || system == "" {
		return browser + system
	}
	return browser + ", " + system
}

type sessionView struct {
	ID       string    `json:"id"`
	Device   string    `json:"device"`
	Remote   bool      `json:"remote"` // signed in at the door for other devices
	Created  time.Time `json:"created"`
	LastSeen time.Time `json:"last_seen"`
	Current  bool      `json:"current"`
}

func (a *api) listSessions(w http.ResponseWriter, r *http.Request, c caller) {
	sessions, err := c.identity.Sessions(r.Context(), c.person)
	if err != nil {
		a.fail(w, err)
		return
	}
	out := make([]sessionView, len(sessions))
	for i, s := range sessions {
		out[i] = sessionView{s.ID, s.Device, s.Door == identity.Remote, s.Created, s.LastSeen, s.IsCurrent(c.token)}
	}
	reply(w, http.StatusOK, map[string]any{"sessions": out})
}

func (a *api) endOneSession(w http.ResponseWriter, r *http.Request, c caller) {
	a.noContent(w, c.identity.EndSession(r.Context(), c.person, r.PathValue("session")))
}

func (a *api) changePassword(w http.ResponseWriter, r *http.Request, c caller) {
	var in struct {
		Current string `json:"current"`
		New     string `json:"new"`
	}
	if !a.read(w, r, &in) {
		return
	}
	a.noContent(w, c.identity.ChangePassword(r.Context(), c.person, c.token, in.Current, in.New))
}

func (a *api) saveDefaults(w http.ResponseWriter, r *http.Request, c caller) {
	var in settings.Defaults
	if !a.read(w, r, &in) {
		return
	}
	a.noContent(w, c.identity.SaveDefaults(r.Context(), c.person, in))
}

type memberView struct {
	ID            string     `json:"id"`
	LoginName     string     `json:"login_name"`
	Administrator bool       `json:"administrator"`
	Created       time.Time  `json:"created"`
	SignedIn      *time.Time `json:"signed_in,omitempty"`
	Blocked       *time.Time `json:"blocked,omitempty"`
}

func (a *api) listPeople(w http.ResponseWriter, r *http.Request, c caller) {
	people, err := c.identity.People(r.Context(), c.person)
	if err != nil {
		a.fail(w, err)
		return
	}
	some := func(t time.Time) *time.Time {
		if t.IsZero() {
			return nil
		}
		return &t
	}
	out := make([]memberView, len(people))
	for i, m := range people {
		out[i] = memberView{m.ID, m.LoginName, m.Administrator, m.Created, some(m.SignedIn), some(m.Blocked)}
	}
	reply(w, http.StatusOK, map[string]any{"people": out})
}

// decidePerson changes something about the person in the path.
func (a *api) decidePerson(f func(*identity.Service, context.Context, identity.Person, string) error) func(http.ResponseWriter, *http.Request, caller) {
	return func(w http.ResponseWriter, r *http.Request, c caller) {
		a.noContent(w, f(c.identity, r.Context(), c.person, r.PathValue("person")))
	}
}

// noContent answers a change without content.
func (a *api) noContent(w http.ResponseWriter, err error) {
	if err != nil {
		a.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
