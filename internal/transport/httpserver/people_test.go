package httpserver

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDevice(t *testing.T) {
	t.Parallel()
	for agent, want := range map[string]string{
		"": "", "curl/8.0": "",
		"Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0":                                                                  "Firefox, Linux",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36 Edg/140.0.0.0":           "Edge, Windows",
		"Mozilla/5.0 (Linux; Android 10; K) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Mobile Safari/537.36":                         "Chrome, Android",
		"Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Mobile/15E148 Safari/604.1": "Safari, iPhone",
		"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Safari/605.1.15":                   "Safari, macOS",
		"<script>Firefox/1 " + strings.Repeat("x", 5000):                                                                                          "Firefox",
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.Header.Set("User-Agent", agent)
		if got := device(r); got != want {
			t.Errorf("%.60s: %q, want %q", agent, got, want)
		}
	}
}

// TestPeople goes through the routes for the administrator and for the own
// sessions and password. The rules are tested in internal/identity.
func TestPeople(t *testing.T) {
	t.Parallel()
	h := newHousehold(t)
	anna, editor := h.people["owner"], h.people["editor"]
	_, body, _ := anna.do("GET", "/api/v1/people", "")
	ids := map[string]string{}
	for _, one := range body["people"].([]any) {
		m := one.(map[string]any)
		ids[m["login_name"].(string)] = m["id"].(string)
		if m["administrator"] != (m["login_name"] == "anna") || m["blocked"] != nil || m["signed_in"] == nil || len(m) != 5 {
			t.Error(m)
		}
	}
	if len(ids) != 5 {
		t.Fatal(body)
	}

	// Being an owner of a space does not make an administrator.
	if status, body, _ := editor.do("POST", "/api/v1/spaces", `{"kind":"shared","name":"Mine","currency":"CHF","fiscal_year_start_month":1}`); status != 201 {
		t.Fatal(status, body)
	}
	defaults := `{"currency":"SEK","fiscal_year_start_month":2}`
	for _, route := range [][3]string{
		{"GET", "/api/v1/people", ""}, {"PUT", "/api/v1/defaults", defaults},
		{"POST", "/api/v1/people/" + ids["viewer"] + "/blocking", ""}, {"POST", "/api/v1/people/" + ids["viewer"] + "/unblocking", ""},
		{"POST", "/api/v1/people/" + ids["editor"] + "/administration", ""},
	} {
		if status, body, _ := editor.do(route[0], route[1], route[2]); status != 403 || code(body) != "administrator_only" {
			t.Errorf("%v: %d %v", route, status, body)
		}
	}
	if status, body, _ := editor.do("PUT", "/api/v1/settings", `{"locale":"en","time_zone":"UTC","currency":"SEK","fiscal_year_start_month":2}`); status != 400 {
		t.Error("personal settings accept defaults:", status, body)
	}
	if status, body, _ := anna.do("PUT", "/api/v1/defaults", defaults); status != 204 {
		t.Error(status, body)
	}
	if _, body, _ := editor.do("GET", "/api/v1/settings", ""); body["currency"] != "SEK" || body["fiscal_year_start_month"] != 2.0 || body["locale"] != "en" {
		t.Error(body)
	}

	// Blocking ends the session and the agents for good.
	_, own, _ := editor.do("GET", "/api/v1/session", "")
	if own["person"].(map[string]any)["administrator"] != false {
		t.Error(own)
	}
	private := h.ownSpace(t, "editor")
	_, created, _ := editor.do("POST", "/api/v1/agents", `{"name":"A","grants":[{"space_id":"`+private+`","level":"read"}]}`)
	token, ok := created["token"].(string)
	if !ok || callMCP(t, anna.handler, token) != 200 {
		t.Fatal(created)
	}
	if status, body, _ := anna.do("POST", "/api/v1/people/"+ids["editor"]+"/blocking", ""); status != 204 {
		t.Fatal(status, body)
	}
	cookie := *editor.cookie
	if status, body, _ := editor.do("GET", "/api/v1/spaces", ""); status != 401 {
		t.Error(status, body)
	}
	if got := callMCP(t, anna.handler, token); got != 401 {
		t.Error("an agent of a blocked person works:", got)
	}
	signIn := `{"login_name":"editor","password":"` + password + `"}`
	if status, body, _ := editor.do("POST", "/api/v1/session", signIn); status != 403 || code(body) != "person_blocked" {
		t.Error(status, body)
	}
	if status, body, _ := anna.do("POST", "/api/v1/people/"+ids["anna"]+"/blocking", ""); status != 409 || code(body) != "person_not_possible" {
		t.Error(status, body)
	}
	if status, body, _ := anna.do("POST", "/api/v1/people/"+ids["editor"]+"/unblocking", ""); status != 204 {
		t.Fatal(status, body)
	}
	editor.cookie = &cookie
	if status, _, _ := editor.do("GET", "/api/v1/spaces", ""); status != 401 {
		t.Error("the session came back")
	}
	if got := callMCP(t, anna.handler, token); got != 401 {
		t.Error("the agent came back:", got)
	}
	if status, body, _ := editor.do("POST", "/api/v1/session", signIn); status != 200 {
		t.Fatal(status, body)
	}

	// Own password and sessions.
	if status, body, _ := editor.do("PUT", "/api/v1/password", `{"current":"wrong password","new":"another password"}`); status != 422 || code(body) != "current_password_wrong" {
		t.Error(status, body)
	}
	if status, body, _ := editor.do("PUT", "/api/v1/password", `{"current":"`+password+`","new":"another password"}`); status != 204 {
		t.Error(status, body)
	}
	_, body, _ = editor.do("GET", "/api/v1/sessions", "")
	list := body["sessions"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["current"] != true || strings.Contains(h.raw(t, "editor", "/api/v1/sessions"), editor.cookie.Value) {
		t.Fatal(body)
	}
	end := "/api/v1/sessions/" + list[0].(map[string]any)["id"].(string) + "/ending"
	if status, body, _ := anna.do("POST", end, ""); status != 404 || code(body) != "session_not_found" {
		t.Error("a session of somebody else:", status, body)
	}
	if status, body, _ := editor.do("POST", end, ""); status != 204 {
		t.Error(status, body)
	}
	if status, _, _ := editor.do("GET", "/api/v1/spaces", ""); status != 401 {
		t.Error("the ended session works")
	}

	// The administrator sees nothing of spaces she does not belong to.
	if status, body, _ := anna.do("GET", "/api/v1/spaces/"+private, ""); status != 404 {
		t.Error(status, body)
	}
}
