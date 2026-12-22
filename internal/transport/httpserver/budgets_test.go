package httpserver

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"uuid"
)

// TestBudget plans a year with the API only.
func TestBudget(t *testing.T) {
	t.Parallel()
	h := newHousehold(t)
	owner, budgets := h.people["owner"], "/api/v1/spaces/"+h.shared+"/budgets"
	category := func(name, kind, parent string) string {
		return h.post(t, "owner", "/api/v1/spaces/"+h.shared+"/categories",
			fmt.Sprintf(`{"operation":%q,"type":%q,"name":%q,"parent_id":%q}`, uuid.New(), kind, name, parent))["id"].(string)
	}
	line := func(category string) string { return fmt.Sprintf(`{"category_id":%q,"amounts":%s}`, category, amounts) }
	home := category("House", "expense", "")
	rent, wages := category("Rent", "expense", home), category("Wages A", "income", "")
	draft := h.post(t, "owner", budgets, `{"operation":"{operation}","first_month":"2027-07"}`)
	path := budgets + "/" + draft["id"].(string)
	save := func(version int, lines ...string) (int, map[string]any) {
		status, got, _ := owner.do("PUT", path, fmt.Sprintf(`{"version":%d,"lines":[%s]}`, version, strings.Join(lines, ",")))
		return status, got
	}

	status, got := save(1, line(home), line(rent))
	if e, _ := got["error"].(map[string]any); status != 422 || e["code"] != "budget_category_twice" || e["category"] != rent {
		t.Error(status, got)
	}
	if status, got = save(1, line(rent), line(wages), `{"movement":"sent","amounts":`+amounts+`}`); status != 200 {
		t.Fatal(got)
	}
	totals := got["totals"].(map[string]any)
	for name, want := range map[string]string{"income": "78.05", "expenses": "78.05", "sent": "78.05", "received": "0.00", "left": "-78.05"} {
		if sum := totals[name].(map[string]any)["total"]; sum != want {
			t.Errorf("%s: %v, want %s", name, sum, want)
		}
	}
	if first := totals["left"].(map[string]any)["amounts"].([]any)[0]; first != "-1.00" || got["first_month"] != "2027-07" || got["version"] != 2.0 {
		t.Error(first, got)
	}

	if status, got, _ := owner.do("PUT", "/api/v1/spaces/"+h.shared+"/accounts/"+wages+"/state", `{"version":1,"closed":true,"confirmed":true}`); status != 200 {
		t.Fatal(got)
	}
	adoption := fmt.Sprintf(`{"operation":%q,"version":2}`, uuid.New())
	status, got, _ = owner.do("POST", path+"/adoption", adoption)
	if e, _ := got["error"].(map[string]any); status != 409 || e["code"] != "budget_category_closed" || !reflect.DeepEqual(e["categories"], []any{wages}) {
		t.Error(status, got)
	}
	// More than other requests may have: a line for each of many categories
	if status, got := save(2, line(rent)+strings.Repeat(" ", 100_000)); status != 200 {
		t.Fatal(got)
	}
	if status, got, _ = owner.do("POST", path+"/adoption", strings.Replace(adoption, "2}", "3}", 1)); status != 200 || got["state"] != "adopted" || got["adopted_by"] == nil {
		t.Error(status, got)
	}
	if status, got := save(4); status != 409 || code(got) != "budget_not_draft" {
		t.Error(status, got)
	}
}
