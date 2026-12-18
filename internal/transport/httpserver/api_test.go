package httpserver

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/pblumer/moolah/internal/identity"
	"github.com/pblumer/moolah/internal/storage/sqlite"
	"github.com/pblumer/moolah/internal/vault"
)

const (
	origin   = "http://127.0.0.1:7420"
	password = "synthetic password"
)

// client behaves like one browser.
type client struct {
	t       *testing.T
	handler http.Handler
	cookie  *http.Cookie
}

func (c *client) do(method, path, body string, change ...func(*http.Request)) (int, map[string]any, http.Header) {
	c.t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Host = "127.0.0.1:7420"
	r.Header.Set("Origin", origin)
	r.Header.Set("Content-Type", "application/json")
	if c.cookie != nil {
		r.AddCookie(c.cookie)
	}
	for _, f := range change {
		f(r)
	}
	w := httptest.NewRecorder()
	c.handler.ServeHTTP(w, r)
	res := w.Result()
	for _, cookie := range res.Cookies() {
		if cookie.Name != cookieName || !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode || cookie.Domain != "" {
			c.t.Errorf("unsafe cookie %v", cookie)
		}
		c.cookie = cookie
		if cookie.MaxAge < 0 {
			c.cookie = nil
		}
	}
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return res.StatusCode, out, res.Header
}

func code(body map[string]any) any {
	if e, ok := body["error"].(map[string]any); ok {
		return e["code"]
	}
	return nil
}

// newInstance returns a browser and the setup token of an empty instance.
func newInstance(t *testing.T) (*client, string, *sqlite.Store) {
	t.Helper()
	store, err := sqlite.Create(t.Context(), filepath.Join(t.TempDir(), "a.db"), vault.NewDatabaseKey())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	service := identity.NewService(store)
	token, err := service.BeginSetup(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	h, err := NewHandler(Config{Assets: testAssets, Identity: service}, 7420)
	if err != nil {
		t.Fatal(err)
	}
	return &client{t: t, handler: h}, token, store
}

func owner(token string) string {
	return `{"setup_token":"` + token + `","login_name":"Anna","password":"` + password + `"}`
}

const signIn = `{"login_name":"anna","password":"` + password + `"}`

func TestSignInFlow(t *testing.T) {
	c, token, _ := newInstance(t)
	expect := func(state string) {
		t.Helper()
		if status, body, _ := c.do("GET", "/api/v1/session", ""); status != 200 || body["state"] != state {
			t.Fatalf("state %d %v, want %s", status, body, state)
		}
	}
	expect("needs_owner")
	if status, body, _ := c.do("POST", "/api/v1/owner", owner("wrong")); status != 403 || code(body) != "setup_link_invalid" {
		t.Fatal(status, body)
	}
	if status, body, _ := c.do("POST", "/api/v1/owner", owner(token)); status != 201 || body["state"] != "signed_in" {
		t.Fatal(status, body)
	}
	expect("signed_in")
	stranger := &client{t: t, handler: c.handler}
	if status, body, _ := stranger.do("POST", "/api/v1/owner", owner(token)); status != 403 {
		t.Fatal("second owner", status, body)
	}
	if status, _, _ := c.do("DELETE", "/api/v1/session", ""); status != 204 || c.cookie != nil {
		t.Fatal(status, c.cookie)
	}
	expect("signed_out")
	if status, body, _ := c.do("POST", "/api/v1/session", `{"login_name":"anna","password":"wrong password"}`); status != 401 || code(body) != "wrong_credentials" {
		t.Fatal(status, body)
	}
	if status, _, _ := c.do("POST", "/api/v1/session", signIn); status != 200 {
		t.Fatal(status)
	}
	old := c.cookie
	if status, _, _ := c.do("POST", "/api/v1/session", signIn); status != 200 || c.cookie.Value == old.Value {
		t.Fatal("session was not renewed at sign-in", status)
	}
	expect("signed_in")
	c.cookie = old
	expect("signed_out")
}

func TestRoutesAreDeniedByDefault(t *testing.T) {
	a := newAPI(nil, localHosts(7420), nil)
	// Extend this list only deliberately.
	want := []string{"GET /api/v1/session", "POST /api/v1/session", "POST /api/v1/owner"}
	if !slices.Equal(a.publicRoutes, want) {
		t.Fatalf("public routes: %v", a.publicRoutes)
	}
	c, _, _ := newInstance(t)
	for _, route := range append(a.privateRoutes, "GET /api/v1/unknown", "GET /api/", "PUT /api/v1/session") {
		method, path, ok := strings.Cut(route, " ")
		if !ok {
			method, path = "GET", route
		}
		for _, value := range []string{"", "invented"} {
			c.cookie = nil
			if value != "" {
				c.cookie = &http.Cookie{Name: cookieName, Value: value}
			}
			if status, body, _ := c.do(method, path, ""); status != 401 || code(body) != "not_signed_in" {
				t.Errorf("%s with cookie %q: %d %v", route, value, status, body)
			}
		}
	}
}

func TestForeignOrigin(t *testing.T) {
	c, token, _ := newInstance(t)
	for _, value := range []string{"", "null", "http://attacker.example", "http://127.0.0.1:8080", "https://127.0.0.1:7420", origin + ".attacker.example"} {
		status, body, _ := c.do("POST", "/api/v1/owner", owner(token), func(r *http.Request) {
			r.Header.Del("Origin")
			if value != "" {
				r.Header.Set("Origin", value)
			}
		})
		if status != 403 || code(body) != "foreign_origin" {
			t.Errorf("origin %q: %d %v", value, status, body)
		}
	}
	if status, _, _ := c.do("POST", "/api/v1/owner", owner(token)); status != 201 {
		t.Errorf("own origin: %d", status)
	}
}

func TestInvalidRequests(t *testing.T) {
	c, _, _ := newInstance(t)
	for name, body := range map[string]string{
		"empty": "", "not JSON": "login=anna", "unknown field": `{"login_name":"a","password":"b","admin":true}`,
		"two values": signIn + signIn, "wrong type": `{"login_name":1}`, "huge": `{"login_name":"` + strings.Repeat("a", maxJSONBytes) + `"}`,
	} {
		if status, got, _ := c.do("POST", "/api/v1/session", body); status != 400 || code(got) != "invalid_request" {
			t.Errorf("%s: %d %v", name, status, got)
		}
	}
	status, _, _ := c.do("POST", "/api/v1/session", signIn, func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") })
	if status != 415 {
		t.Errorf("form content type: %d", status)
	}
}

func TestRateLimitResponse(t *testing.T) {
	c, _, _ := newInstance(t)
	for range 5 {
		if status, _, _ := c.do("POST", "/api/v1/session", signIn); status != 401 {
			t.Fatal(status)
		}
	}
	status, body, header := c.do("POST", "/api/v1/session", signIn)
	if status != 429 || code(body) != "too_many_attempts" || header.Get("Retry-After") == "" || header.Get("Retry-After") == "0" {
		t.Fatal(status, body, header)
	}
}

func TestWithoutData(t *testing.T) {
	h, err := NewHandler(Config{Assets: testAssets}, 7420)
	if err != nil {
		t.Fatal(err)
	}
	c := &client{t: t, handler: h}
	if status, body, _ := c.do("GET", "/api/v1/session", ""); status != 200 || body["state"] != "no_data" {
		t.Error(status, body)
	}
	if status, _, _ := c.do("POST", "/api/v1/session", signIn); status != 409 {
		t.Error(status)
	}
	if status, _, _ := c.do("DELETE", "/api/v1/session", ""); status != 401 {
		t.Error(status)
	}
}

func TestInternalErrorsStayInternal(t *testing.T) {
	c, _, store := newInstance(t)
	_ = store.Close()
	status, body, _ := c.do("GET", "/api/v1/session", "")
	if status != 500 || code(body) != "internal" || len(body) != 1 {
		t.Fatal(status, body)
	}
}
