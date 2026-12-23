package httpserver

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/pblumer/moolah/internal/app"
	"github.com/pblumer/moolah/internal/instance"
	"github.com/pblumer/moolah/internal/pdftext"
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
	remote  bool // at the door for other devices, behind a proxy
}

func (c *client) door() door {
	if c.remote {
		return testRemote.door()
	}
	return localDoor(7420)
}

func (c *client) do(method, path, body string, change ...func(*http.Request)) (int, map[string]any, http.Header) {
	c.t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Host = "127.0.0.1:7420"
	r.Header.Set("Origin", origin)
	r.Header.Set("Content-Type", "application/json")
	if c.remote {
		r.Host = publicName
		r.Header.Set("Origin", "https://"+publicName)
		r.Header.Set("X-Forwarded-Proto", "https")
	}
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
		if cookie.Name != c.door().cookieName() || cookie.Secure != c.remote || cookie.Path != "/" || !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode || cookie.Domain != "" {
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

func TestMain(m *testing.M) {
	pdftext.RunIfAsked()
	vault.WorkFactor = 8
	instance.RestrictFileModes()
	os.Exit(m.Run())
}

const passphrase = "synthetic passphrase"

func newApp(t *testing.T) *app.App {
	t.Helper()
	dir, err := instance.Acquire(filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	a := app.New(dir)
	t.Cleanup(func() { _ = a.Close() })
	return a
}

// newBrowser returns a browser and the setup token of a program without data.
func newBrowser(t *testing.T) (*client, string, *app.App) {
	t.Helper()
	a := newApp(t)
	token, err := a.SetupToken(t.Context())
	if err != nil || token == "" {
		t.Fatal(err)
	}
	h, err := NewHandler(Config{Assets: testAssets, App: a}, 7420)
	if err != nil {
		t.Fatal(err)
	}
	return &client{t: t, handler: h}, token, a
}

// newInstance is like newBrowser for an open instance without owner.
func newInstance(t *testing.T) (*client, string, *app.App) {
	t.Helper()
	dir, err := instance.Acquire(filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	v, _, err := vault.New(passphrase)
	if err != nil {
		t.Fatal(err)
	}
	if err := dir.Setup(t.Context(), v, nil); err != nil {
		t.Fatal(err)
	}
	a := app.New(dir)
	t.Cleanup(func() { _ = a.Close() })
	token, err := a.Unlock(t.Context(), passphrase)
	if err != nil || token == "" {
		t.Fatal(err)
	}
	h, err := NewHandler(Config{Assets: testAssets, App: a}, 7420)
	if err != nil {
		t.Fatal(err)
	}
	return &client{t: t, handler: h}, token, a
}

const chosen = `"settings":{"locale":"de","time_zone":"Europe/Zurich","currency":"CHF","fiscal_year_start_month":4}`

func owner(token string) string {
	return `{"setup_token":"` + token + `","login_name":"Anna","password":"` + password + `",` + chosen + `}`
}

const signIn = `{"login_name":"anna","password":"` + password + `"}`

func TestSignInFlow(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
	a := newAPI(Config{App: newApp(t)}, localDoor(7420), nil)
	// Extend this list only deliberately.
	want := []string{"GET /api/v1/session", "POST /api/v1/session", "GET /api/v1/currencies",
		"POST /api/v1/setup/prepare", "POST /api/v1/setup/finish", "POST /api/v1/unlock", "POST /api/v1/owner",
		"POST /api/v1/invitation", "POST /api/v1/invitation/person"}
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
				c.cookie = &http.Cookie{Name: localDoor(7420).cookieName(), Value: value}
			}
			if status, body, _ := c.do(method, path, ""); status != 401 || code(body) != "not_signed_in" {
				t.Errorf("%s with cookie %q: %d %v", route, value, status, body)
			}
		}
	}
}

func TestForeignOrigin(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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

// TestRateLimitResponse runs alone: under load, the attempts would take longer
// than the window they are counted in.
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

func TestWizard(t *testing.T) {
	t.Parallel()
	c, token, _ := newBrowser(t)
	expect := func(wantStatus int, wantCode any, method, path, body string) map[string]any {
		t.Helper()
		status, got, _ := c.do(method, "/api/v1/"+path, body)
		if status != wantStatus || code(got) != wantCode {
			t.Fatalf("%s %s: %d %v, want %d %v", method, path, status, got, wantStatus, wantCode)
		}
		return got
	}
	prepare := func(token, passphrase string) string {
		return `{"setup_token":"` + token + `","passphrase":"` + passphrase + `"}`
	}
	finish := func(confirmation string) string {
		return strings.TrimSuffix(owner(token), "}") + `,"confirmation":"` + confirmation + `"}`
	}
	if got := expect(200, nil, "GET", "session", ""); got["state"] != "no_data" {
		t.Fatal(got)
	}
	expect(409, "wrong_state", "POST", "session", signIn)
	expect(409, "wrong_state", "POST", "unlock", `{"passphrase":"x"}`)
	expect(409, "wrong_state", "POST", "owner", owner(token))
	expect(401, "not_signed_in", "GET", "settings", "")
	expect(403, "setup_link_invalid", "POST", "setup/prepare", prepare("wrong", passphrase))
	expect(422, "passphrase_length", "POST", "setup/prepare", prepare(token, "short"))
	expect(409, "wrong_state", "POST", "setup/finish", finish("123456"))
	first := expect(200, nil, "POST", "setup/prepare", prepare(token, passphrase))["recovery_key"].(string)
	key := expect(200, nil, "POST", "setup/prepare", prepare(token, passphrase))["recovery_key"].(string)
	expect(422, "recovery_key_mismatch", "POST", "setup/finish", finish(app.Confirmation(first)))
	last := app.Confirmation(key)
	expect(422, "settings_invalid", "POST", "setup/finish", strings.Replace(finish(last), "CHF", "XXX", 1))
	expect(422, "password_length", "POST", "setup/finish", strings.Replace(finish(last), password, "short", 1))
	if got := expect(200, nil, "GET", "session", ""); got["state"] != "no_data" {
		t.Fatal("refused setup left data", got)
	}
	if got := expect(201, nil, "POST", "setup/finish", finish(last)); got["state"] != "signed_in" {
		t.Fatal(got)
	}
	if got := expect(200, nil, "GET", "settings", ""); got["currency"] != "CHF" || got["time_zone"] != "Europe/Zurich" || got["fiscal_year_start_month"] != 4.0 {
		t.Fatal(got)
	}
	expect(422, "settings_invalid", "PUT", "settings", `{"locale":"de"}`)
	expect(200, nil, "PUT", "settings", `{"locale":"en","time_zone":"UTC"}`)
	if got := expect(200, nil, "GET", "session", ""); got["person"].(map[string]any)["locale"] != "en" {
		t.Fatal(got)
	}
	look := func() [2]any {
		p := expect(200, nil, "GET", "session", "")["person"].(map[string]any)
		return [2]any{p["theme"], p["scheme"]}
	}
	if got := look(); got != [2]any{"mountains", "device"} {
		t.Fatal(got)
	}
	expect(422, "settings_invalid", "PUT", "appearance", `{"theme":"ledger"}`)
	expect(200, nil, "PUT", "appearance", `{"theme":"ledger","scheme":"dark"}`)
	if got := look(); got != [2]any{"ledger", "dark"} {
		t.Fatal(got)
	}
	expect(403, "setup_link_invalid", "POST", "setup/prepare", prepare(token, passphrase))
	expect(409, "wrong_state", "POST", "unlock", `{"passphrase":"`+passphrase+`"}`)
}

func TestUnlock(t *testing.T) {
	t.Parallel()
	dir, err := instance.Acquire(filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	v, _, err := vault.New(passphrase)
	if err != nil {
		t.Fatal(err)
	}
	if err := dir.Setup(t.Context(), v, nil); err != nil {
		t.Fatal(err)
	}
	a := app.New(dir)
	defer func() { _ = a.Close() }()
	if token, err := a.SetupToken(t.Context()); token != "" || err != nil {
		t.Fatalf("a locked instance must not offer setup: %v", err)
	}
	h, err := NewHandler(Config{Assets: testAssets, App: a}, 7420)
	if err != nil {
		t.Fatal(err)
	}
	c := &client{t: t, handler: h}
	if _, body, _ := c.do("GET", "/api/v1/session", ""); body["state"] != "locked" {
		t.Fatal(body)
	}
	if status, body, _ := c.do("POST", "/api/v1/unlock", `{"passphrase":"wrong passphrase"}`); status != 401 || code(body) != "wrong_passphrase" {
		t.Fatal(status, body)
	}
	_, body, _ := c.do("POST", "/api/v1/unlock", `{"passphrase":"`+passphrase+`"}`)
	token, _ := body["setup_token"].(string)
	if body["state"] != "needs_owner" || token == "" {
		t.Fatal(body)
	}
	if _, body, _ := c.do("GET", "/api/v1/session", ""); body["state"] != "needs_owner" || body["setup_token"] != nil {
		t.Fatal("others must not get the token", body)
	}
	if status, body, _ := c.do("POST", "/api/v1/owner", owner(token)); status != 201 {
		t.Fatal(status, body)
	}
}

func TestSetupGuessesAreLimited(t *testing.T) {
	t.Parallel()
	c, _, _ := newBrowser(t)
	guess := `{"setup_token":"guess","passphrase":"` + passphrase + `"}`
	for range 5 {
		if status, _, _ := c.do("POST", "/api/v1/setup/prepare", guess); status != 403 {
			t.Fatal(status)
		}
	}
	if status, _, header := c.do("POST", "/api/v1/setup/prepare", guess); status != 429 || header.Get("Retry-After") == "" {
		t.Fatal(status)
	}
}

func TestUnlockAttemptsAreLimited(t *testing.T) {
	t.Parallel()
	_, _, a := newInstance(t)
	_ = a.Close() // locked again
	h, err := NewHandler(Config{Assets: testAssets, App: a}, 7420)
	if err != nil {
		t.Fatal(err)
	}
	c := &client{t: t, handler: h}
	for range 5 {
		if status, _, _ := c.do("POST", "/api/v1/unlock", `{"passphrase":"wrong passphrase"}`); status != 401 {
			t.Fatal(status)
		}
	}
	if status, body, _ := c.do("POST", "/api/v1/unlock", `{"passphrase":"`+passphrase+`"}`); status != 429 {
		t.Fatal(status, body)
	}
}

func TestInternalErrorsStayInternal(t *testing.T) {
	t.Parallel()
	a := newAPI(Config{App: newApp(t)}, localDoor(7420), nil)
	w := httptest.NewRecorder()
	a.fail(w, errors.New("secret detail"))
	if w.Code != 500 || strings.Contains(w.Body.String(), "secret") || !strings.Contains(w.Body.String(), `"internal"`) {
		t.Fatal(w.Code, w.Body.String())
	}
}
