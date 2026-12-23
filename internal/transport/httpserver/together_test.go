package httpserver

import (
	"strings"
	"testing"
)

// TestTogetherRoutes: the sums are tested in internal/storage/sqlite.
func TestTogetherRoutes(t *testing.T) {
	t.Parallel()
	h := newHousehold(t)
	const get = "/api/v1/together/2026-01"
	home := h.ownSpace(t, "viewer")
	save := func(who, body string) (int, any) {
		status, got, _ := h.people[who].do("PUT", "/api/v1/together", body)
		return status, code(got)
	}
	before := h.raw(t, "owner", "/api/v1/spaces/"+h.shared+"/members")
	if status, got := save("viewer", `{"currency":"EUR","spaces":["`+home+`"]}`); status != 204 {
		t.Fatal(status, got)
	}
	status, got, _ := h.people["viewer"].do("GET", get, "")
	spaces, excluded := got["spaces"].([]any), got["excluded"].([]any)
	if status != 200 || got["currency"] != "EUR" || got["worth"] != "0.00" || got["complete"] != true || len(spaces) != 1 || len(excluded) != 1 ||
		excluded[0].(map[string]any)["id"] != h.shared || got["month"].(map[string]any)["net"] != "0.00" {
		t.Error(status, got)
	}
	// Nobody else sees that, and nobody gets a space of others.
	if raw := h.raw(t, "owner", get); strings.Contains(raw, home) || !strings.Contains(raw, h.shared) || !strings.Contains(raw, h.private) {
		t.Error(raw)
	}
	if after := h.raw(t, "owner", "/api/v1/spaces/"+h.shared+"/members"); after != before {
		t.Error("the members show a choice:", after)
	}
	for body, want := range map[string]string{
		`{"currency":"EUR","spaces":["` + h.private + `"]}`: "space_not_found", `{"currency":"EUR","spaces":["x"]}`: "space_not_found",
		`{"currency":"EUR","spaces":[]}`: "together_invalid", `{"currency":"XXX","spaces":["` + home + `"]}`: "together_invalid",
	} {
		if status, got := save("viewer", body); status < 400 || got != want {
			t.Errorf("%s: %d %v", body, status, got)
		}
	}
	if status, got, _ := h.people["viewer"].do("GET", "/api/v1/together/2026-13", ""); status != 422 || code(got) != "date_invalid" {
		t.Error(status, got)
	}
}
