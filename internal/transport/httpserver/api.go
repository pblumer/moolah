package httpserver

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"math"
	"mime"
	"net/http"
	"strconv"

	"github.com/pblumer/moolah/internal/identity"
)

// cookieName is neutral, because the product name may change.
const cookieName = "finance_session"

const maxJSONBytes = 16 << 10

// api serves /api/. Routes need a session unless registered with public.
type api struct {
	mux      *http.ServeMux
	identity *identity.Service // nil while there is no data
	origins  map[string]bool
	onOwner  func()
	// All routes by access, for the test that compares them with a fixed list.
	publicRoutes, privateRoutes []string
}

type caller struct {
	person identity.Person
	token  string
}

func newAPI(service *identity.Service, hosts map[string]bool, onOwner func()) *api {
	a := &api{mux: http.NewServeMux(), identity: service, origins: map[string]bool{}, onOwner: onOwner}
	for host := range hosts {
		a.origins["http://"+host] = true
	}
	a.public("GET /api/v1/session", a.state)
	a.public("POST /api/v1/session", a.signIn)
	a.public("POST /api/v1/owner", a.createOwner)
	a.private("DELETE /api/v1/session", a.signOut)
	a.private("DELETE /api/v1/sessions", a.signOutEverywhere)
	// Anything unknown: do not tell strangers which routes exist.
	a.private("/api/", func(w http.ResponseWriter, _ *http.Request, _ caller) {
		fail(w, http.StatusNotFound, "not_found")
	})
	return a
}

func (a *api) public(pattern string, h http.HandlerFunc) {
	a.publicRoutes = append(a.publicRoutes, pattern)
	a.mux.HandleFunc(pattern, h)
}

func (a *api) private(pattern string, h func(http.ResponseWriter, *http.Request, caller)) {
	a.privateRoutes = append(a.privateRoutes, pattern)
	a.mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		c, err := a.caller(r)
		if err != nil {
			a.fail(w, err)
			return
		}
		h(w, r, c)
	})
}

func (a *api) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		// Browsers always send Origin with these, and other sites cannot fake it.
		if !a.origins[r.Header.Get("Origin")] {
			fail(w, http.StatusForbidden, "foreign_origin")
			return
		}
	}
	a.mux.ServeHTTP(w, r)
}

func (a *api) caller(r *http.Request) (caller, error) {
	if a.identity == nil {
		return caller{}, identity.ErrNoSession
	}
	token := sessionToken(r)
	p, err := a.identity.Authenticate(r.Context(), token)
	return caller{p, token}, err
}

func sessionToken(r *http.Request) string {
	if c, err := r.Cookie(cookieName); err == nil {
		return c.Value
	}
	return ""
}

type personView struct {
	ID        string `json:"id"`
	LoginName string `json:"login_name"`
}

type stateView struct {
	State  string      `json:"state"` // no_data, needs_owner, signed_out or signed_in
	Person *personView `json:"person,omitempty"`
}

func signedIn(p identity.Person) stateView {
	return stateView{State: "signed_in", Person: &personView{p.ID, p.LoginName}}
}

// state tells the page what to show. It is public and reveals nothing else.
func (a *api) state(w http.ResponseWriter, r *http.Request) {
	if a.identity == nil {
		reply(w, http.StatusOK, stateView{State: "no_data"})
		return
	}
	c, err := a.caller(r)
	if err == nil {
		reply(w, http.StatusOK, signedIn(c.person))
		return
	}
	if !errors.Is(err, identity.ErrNoSession) {
		a.fail(w, err)
		return
	}
	needsOwner, err := a.identity.NeedsOwner(r.Context())
	switch {
	case err != nil:
		a.fail(w, err)
	case needsOwner:
		reply(w, http.StatusOK, stateView{State: "needs_owner"})
	default:
		reply(w, http.StatusOK, stateView{State: "signed_out"})
	}
}

func (a *api) signIn(w http.ResponseWriter, r *http.Request) {
	var in struct {
		LoginName string `json:"login_name"`
		Password  string `json:"password"`
	}
	if !a.read(w, r, &in) {
		return
	}
	token, p, err := a.identity.SignIn(r.Context(), in.LoginName, in.Password, sessionToken(r))
	if err != nil {
		a.fail(w, err)
		return
	}
	setCookie(w, token)
	reply(w, http.StatusOK, signedIn(p))
}

func (a *api) createOwner(w http.ResponseWriter, r *http.Request) {
	var in struct {
		SetupToken string `json:"setup_token"`
		LoginName  string `json:"login_name"`
		Password   string `json:"password"`
	}
	if !a.read(w, r, &in) {
		return
	}
	token, p, err := a.identity.CreateOwner(r.Context(), in.SetupToken, in.LoginName, in.Password)
	if err != nil {
		a.fail(w, err)
		return
	}
	if a.onOwner != nil {
		a.onOwner()
	}
	setCookie(w, token)
	reply(w, http.StatusCreated, signedIn(p))
}

func (a *api) signOut(w http.ResponseWriter, r *http.Request, c caller) {
	a.endSession(w, r, c, false)
}

func (a *api) signOutEverywhere(w http.ResponseWriter, r *http.Request, c caller) {
	a.endSession(w, r, c, true)
}

func (a *api) endSession(w http.ResponseWriter, r *http.Request, c caller, everywhere bool) {
	if err := a.identity.SignOut(r.Context(), c.person, c.token, everywhere); err != nil {
		a.fail(w, err)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteStrictMode})
	w.WriteHeader(http.StatusNoContent)
}

// setCookie cannot use Secure while the program serves HTTP; see ADR-0008.
func setCookie(w http.ResponseWriter, token string) {
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: token, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
}

// read decodes exactly one JSON object with known fields.
func (a *api) read(w http.ResponseWriter, r *http.Request, target any) bool {
	if a.identity == nil {
		fail(w, http.StatusConflict, "no_data")
		return false
	}
	if t, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || t != "application/json" {
		fail(w, http.StatusUnsupportedMediaType, "json_required")
		return false
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxJSONBytes))
	d.DisallowUnknownFields()
	err := d.Decode(target)
	if err == nil {
		if _, next := d.Token(); !errors.Is(next, io.EOF) {
			err = errors.New("more than one value")
		}
	}
	if err != nil {
		fail(w, http.StatusBadRequest, "invalid_request")
		return false
	}
	return true
}

func (a *api) fail(w http.ResponseWriter, err error) {
	var rate identity.RateError
	switch {
	case errors.As(err, &rate):
		w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(rate.Wait.Seconds()))))
		fail(w, http.StatusTooManyRequests, "too_many_attempts")
	case errors.Is(err, identity.ErrNoSession):
		fail(w, http.StatusUnauthorized, "not_signed_in")
	case errors.Is(err, identity.ErrCredentials):
		fail(w, http.StatusUnauthorized, "wrong_credentials")
	case errors.Is(err, identity.ErrSetupToken), errors.Is(err, identity.ErrOwnerExists):
		fail(w, http.StatusForbidden, "setup_link_invalid")
	case errors.Is(err, identity.ErrLoginName):
		fail(w, http.StatusUnprocessableEntity, "login_name_invalid")
	case errors.Is(err, identity.ErrPasswordLength):
		fail(w, http.StatusUnprocessableEntity, "password_length")
	default:
		log.Printf("internal error: %v", err) // contains no request data
		fail(w, http.StatusInternalServerError, "internal")
	}
}

func fail(w http.ResponseWriter, status int, code string) {
	reply(w, status, map[string]any{"error": map[string]string{"code": code}})
}

func reply(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
