package httpserver

import (
	"encoding/json"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"uuid"
)

// raw returns the body of a successful GET.
func (h household) raw(t *testing.T, who, path string) string {
	t.Helper()
	r := httptest.NewRequest("GET", path, nil)
	r.Host = "127.0.0.1:7420"
	r.AddCookie(h.people[who].cookie)
	w := httptest.NewRecorder()
	h.people[who].handler.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatal(path, w.Code, w.Body)
	}
	return w.Body.String()
}

// ownSpace returns the private space of a person.
func (h household) ownSpace(t *testing.T, who string) string {
	t.Helper()
	var spaces []struct{ ID, Kind string }
	if err := json.Unmarshal([]byte(h.raw(t, who, "/api/v1/spaces")), &spaces); err != nil {
		t.Fatal(err)
	}
	for _, s := range spaces {
		if s.Kind == "private" {
			return s.ID
		}
	}
	t.Fatal("no private space")
	return ""
}

func (h household) post(t *testing.T, who, path, body string) map[string]any {
	t.Helper()
	status, got, _ := h.people[who].do("POST", path, strings.Replace(body, "{operation}", uuid.New().String(), 1))
	if status >= 300 {
		t.Fatal(path, status, got)
	}
	return got
}

// movement adds an unlinked movement on a new account and returns its ID.
func (h household) movement(t *testing.T, who, spaceID, kind string) string {
	t.Helper()
	path := "/api/v1/spaces/" + spaceID
	account := h.post(t, who, path+"/accounts", `{"operation":"{operation}","kind":"cash","currency":"CHF","name":"Purse",
		"institution":"","reference":"","opening_balance":"0","opening_date":"2026-01-01"}`)["id"].(string)
	return h.post(t, who, path+"/transactions", `{"operation":"{operation}","kind":"`+kind+`","date":"2026-01-02","account_id":"`+account+`",
		"to_account_id":"","amount":"5","parts":[],"refunds":""}`)["id"].(string)
}

// TestOneSideOfAMovement checks everything that an editor of the shared space
// can read about a movement from the private space of somebody else.
func TestOneSideOfAMovement(t *testing.T) {
	t.Parallel()
	h := newHousehold(t)
	private, shared := "/api/v1/spaces/"+h.private, "/api/v1/spaces/"+h.shared
	from := h.post(t, "owner", private+"/accounts", `{"operation":"{operation}","kind":"bank","currency":"CHF","name":"Secret account",
		"institution":"Secret bank","reference":"9876","opening_balance":"4321.99","opening_date":"2026-01-01"}`)["id"].(string)
	to := h.newAccount(t)
	sent := h.post(t, "owner", private+"/transactions", `{"operation":"{operation}","kind":"sent","date":"2026-01-02","account_id":"`+from+`",
		"to_account_id":"","amount":"70","parts":[],"refunds":"","other_space_id":"`+h.shared+`","other_account_id":"`+to+`","labels":{"note":"Secret note","counterparty":"Secret shop","tags":["Secret"]}}`)
	id := sent["other"].(map[string]any)["transaction_id"].(string)

	check := func(step, link string) {
		t.Helper()
		path := shared + "/transactions/" + id
		_, got, _ := h.people["editor"].do("GET", path, "")
		side := map[string]any{"id": id, "version": id, "kind": "received", "date": "2026-01-02", "account_id": to, "currency": "CHF",
			"amount": "70.00", "parts": []any{}, "corrected": false, "deleted": false, "link": link}
		version := map[string]any{"created_by": "anna"}
		for key, value := range side {
			version[key] = value
		}
		if versions, ok := got["versions"].([]any); ok && len(versions) == 1 {
			version["created_at"] = versions[0].(map[string]any)["created_at"] // any time
		}
		side["versions"], side["refunded_by"], side["label_changes"] = []any{version}, []any{}, []any{}
		if !reflect.DeepEqual(got, side) {
			t.Errorf("%s: %v\nwant %v", step, got, side)
		}
		for _, p := range []string{path, path + "/candidates", shared, shared + "/accounts", shared + "/categories", shared + "/months/2026-01",
			shared + "/accounts/" + to + "/transactions", shared + "/accounts/" + to + "/transactions?deleted=true", shared + "/labels", shared + "/search", shared + "/search?text=secret", "/api/v1/spaces"} {
			body := h.raw(t, "editor", p)
			for _, secret := range []string{h.private, from, sent["id"].(string), "Secret", `"9876"`, "4321.99", `"Privat"`} {
				if strings.Contains(body, secret) {
					t.Errorf("%s: %s reveals %q: %s", step, p, secret, body)
				}
			}
		}
		// Anna may see both sides.
		if _, got, _ := h.people["owner"].do("GET", path, ""); got["other"] == nil {
			t.Errorf("%s: %v", step, got)
		}
	}
	check("linked", "linked")

	// An editor can neither touch nor find the private side.
	unlink := `{"operation":"` + uuid.New().String() + `","version":"` + id + `"}`
	if status, got, _ := h.people["editor"].do("POST", shared+"/transactions/"+id+"/unlinking", unlink); status != 403 || code(got) != "role_insufficient" {
		t.Error(status, got)
	}
	guess := `{"operation":"` + uuid.New().String() + `","version":"` + id + `","confirmed":true,"other":{"space_id":"` + h.private +
		`","transaction_id":"` + sent["id"].(string) + `","version":"` + sent["id"].(string) + `"}}`
	if status, got, _ := h.people["editor"].do("PUT", shared+"/transactions/"+id+"/link", guess); status != 404 || code(got) != "space_not_found" {
		t.Error(status, got)
	}
}
