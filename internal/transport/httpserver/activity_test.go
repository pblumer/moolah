package httpserver

import (
	"encoding/json"
	"strings"
	"testing"
)

// events returns the first page of a list as raw text and by action.
func (c *client) events(path string) (raw string, byAction map[string]map[string]any) {
	c.t.Helper()
	status, body, _ := c.do("GET", path, "")
	if status != 200 {
		c.t.Fatal(status, body)
	}
	content, err := json.Marshal(body)
	if err != nil {
		c.t.Fatal(err)
	}
	byAction = map[string]map[string]any{}
	for _, e := range body["events"].([]any) {
		e := e.(map[string]any)
		key := e["action"].(string) + " " + e["outcome"].(string)
		if byAction[key] == nil { // the newest
			byAction[key] = e
		}
	}
	return string(content), byAction
}

// TestActivity checks what people see over HTTP. Roles are in the route test.
func TestActivity(t *testing.T) {
	t.Parallel()
	h := newHousehold(t)
	anna, editor := h.people["owner"], h.people["editor"]
	fill := h.fill(t, "owner", "{import}")
	path := "/api/v1/spaces/" + h.shared
	if status, body, _ := editor.do("GET", path+"/imports/"+fill("{import}")+"/original", ""); status != 200 {
		t.Fatal(status, body)
	}
	if status, body, _ := editor.do("POST", "/api/v1/session", `{"login_name":"editor","password":"not the password"}`); status != 401 {
		t.Fatal(status, body)
	}
	if status, body, _ := anna.do("POST", "/api/v1/spaces", `{"kind":"private","name":"Secret plans","currency":"CHF","fiscal_year_start_month":1}`); status != 201 {
		t.Fatal(status, body)
	}

	raw, shared := anna.events(path + "/activity")
	if e := shared["import.original_downloaded success"]; e["person"] != "editor" || e["import_id"] != fill("{import}") || e["name"] != "Purse" {
		t.Error("the download is not told:", e)
	}
	if e := shared["entry.posted success"]; e["person"] != "anna" || e["transaction_id"] != fill("{transaction}") || e["date"] != "2026-01-02" {
		t.Error(e)
	}
	if shared["space.left success"]["person"] != "stranger" || strings.Contains(raw, "Secret") || strings.Contains(raw, "session.") {
		t.Error(raw)
	}

	// The own page has what was tried with the own name, and nothing of others.
	raw, own := editor.events("/api/v1/activity")
	if own["session.created denied"] == nil || strings.Contains(raw, "anna") || strings.Contains(raw, "Purse") {
		t.Error(raw)
	}
	if raw, own := anna.events("/api/v1/activity"); own["session.created denied"] != nil || strings.Contains(raw, "editor") {
		t.Error(raw)
	}
	for _, list := range []string{path + "/activity", "/api/v1/activity"} {
		if status, body, _ := anna.do("GET", list+"?after=invented", ""); status != 404 || code(body) != "activity_not_found" {
			t.Error(list, status, body)
		}
	}
}
