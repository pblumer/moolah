package httpserver

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/pblumer/moolah/internal/agent"
	"github.com/pblumer/moolah/internal/forecast"
	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/money"
	"github.com/pblumer/moolah/internal/space"
)

// callMCP calls get_version with a token, as an agent without a browser.
func callMCP(t *testing.T, handler http.Handler, token string) int {
	t.Helper()
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_version","arguments":{}}}`
	r := httptest.NewRequest("POST", "/mcp", strings.NewReader(body))
	r.Host = "127.0.0.1:7420"
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	r.Header.Set("Mcp-Protocol-Version", "2025-06-18")
	r.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code == http.StatusOK && strings.Contains(w.Body.String(), `"isError":true`) {
		t.Errorf("get_version failed: %s", w.Body)
	}
	return w.Code
}

func TestAgents(t *testing.T) {
	t.Parallel()
	h := newHousehold(t)
	anna := h.people["owner"]
	grant := func(spaceID, level string) string {
		return `{"name":" Assistant ","days":30,"grants":[{"space_id":"` + spaceID + `","level":"` + level + `"}]}`
	}

	status, body, _ := anna.do("POST", "/api/v1/agents", grant(h.private, "read"))
	if status != 201 {
		t.Fatal(status, body)
	}
	created := body["agent"].(map[string]any)
	token, id := body["token"].(string), created["id"].(string)
	expires, _ := time.Parse(time.RFC3339Nano, created["expires"].(string))
	if len(token) != 43 || created["name"] != "Assistant" || time.Until(expires) < 29*24*time.Hour || time.Until(expires) > 30*24*time.Hour {
		t.Fatal(body)
	}
	// Others and the REST API never see or accept the token.
	for _, c := range []struct {
		who, method, path, body string
		want                    int
	}{
		{"editor", "POST", "/api/v1/agents", grant(h.shared, "read"), 403},
		{"stranger", "POST", "/api/v1/agents", grant(h.shared, "read"), 404},
		{"owner", "POST", "/api/v1/agents", grant(h.shared, "write"), 422},
		{"owner", "POST", "/api/v1/agents", grant(h.shared, "book"), 422},
		{"owner", "POST", "/api/v1/agents", `{"name":"","grants":[{"space_id":"` + h.shared + `","level":"read"}]}`, 422},
		{"owner", "POST", "/api/v1/agents", `{"name":"A","days":366,"grants":[{"space_id":"` + h.shared + `","level":"read"}]}`, 422},
		{"editor", "PUT", "/api/v1/agents/" + id, `{"version":1,"name":"Mine","grants":[{"space_id":"` + h.shared + `","level":"read"}]}`, 404},
		{"editor", "POST", "/api/v1/agents/" + id + "/revocation", `{"version":1}`, 404},
	} {
		if status, body, _ := h.people[c.who].do(c.method, c.path, c.body); status != c.want {
			t.Errorf("%v: %d %v", c, status, body)
		}
	}
	if _, body, _ := h.people["editor"].do("GET", "/api/v1/agents", ""); len(body["agents"].([]any)) != 0 {
		t.Error(body)
	}
	stranger := &client{t: t, handler: anna.handler}
	for _, change := range []func(*http.Request){
		func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+token) },
		func(r *http.Request) { r.AddCookie(&http.Cookie{Name: localDoor(7420).cookieName(), Value: token}) },
	} {
		if status, body, _ := stranger.do("GET", "/api/v1/spaces", "", change); status != 401 {
			t.Errorf("the REST API accepted an agent token: %d %v", status, body)
		}
	}

	// The token works at /mcp until it is renewed or revoked.
	if got := callMCP(t, anna.handler, token); got != 200 {
		t.Fatal(got)
	}
	status, body, _ = anna.do("POST", "/api/v1/agents/"+id+"/renewal", `{"version":1,"days":7}`)
	if status != 200 || body["agent"].(map[string]any)["version"] != 2.0 {
		t.Fatal(status, body)
	}
	renewed := body["token"].(string)
	if callMCP(t, anna.handler, token) != 401 || callMCP(t, anna.handler, renewed) != 200 {
		t.Error("renewal did not replace the token")
	}
	status, body, _ = anna.do("PUT", "/api/v1/agents/"+id, `{"version":2,"name":"Helper","grants":[{"space_id":"`+h.shared+`","level":"propose"}]}`)
	if status != 200 || body["name"] != "Helper" || body["grants"].([]any)[0].(map[string]any)["level"] != "propose" {
		t.Fatal(status, body)
	}
	if status, body, _ := anna.do("POST", "/api/v1/agents/"+id+"/revocation", `{"version":2}`); status != 409 || code(body) != "changed_meanwhile" {
		t.Error(status, body)
	}
	if status, body, _ := anna.do("POST", "/api/v1/agents/"+id+"/revocation", `{"version":3}`); status != 200 || body["revoked"] == nil {
		t.Fatal(status, body)
	}
	if callMCP(t, anna.handler, renewed) != 401 {
		t.Error("a revoked token still works")
	}
	if status, body, _ := anna.do("POST", "/api/v1/agents/"+id+"/renewal", `{"version":4}`); status != 409 || code(body) != "agent_revoked" {
		t.Error(status, body)
	}
	if _, body, _ := anna.do("GET", "/api/v1/agents", ""); len(body["agents"].([]any)) != 1 {
		t.Error(body)
	}
}

// TestAgentScopes checks that an agent gets at most its grant and the
// current role of its person, never a second space, and nothing that only a
// person may do.
func TestAgentScopes(t *testing.T) {
	t.Parallel()
	h := newHousehold(t)
	ctx, a := t.Context(), h.app
	anna, err := a.Identity().Authenticate(ctx, h.people["owner"].cookie.Value)
	if err != nil {
		t.Fatal(err)
	}
	person, err := a.Spaces().Authorize(ctx, anna.ID, h.shared, space.Post)
	if err != nil {
		t.Fatal(err)
	}
	opening, _ := money.Parse("0", "CHF")
	bank, err := a.Ledger().CreateAccount(ctx, person, uuid.NewV7().String(), ledger.NewAccount{Kind: ledger.Bank, Currency: "CHF",
		Details: ledger.Details{Name: "Joint"}, Opening: opening, OpeningDate: "2026-01-01"})
	if err != nil {
		t.Fatal(err)
	}
	food, err := a.Ledger().CreateCategory(ctx, person, uuid.NewV7().String(), ledger.Expense, "Food", "")
	if err != nil {
		t.Fatal(err)
	}
	book := agent.GrantInput{SpaceID: h.shared, Level: agent.Book, Accounts: []string{bank.ID}, Categories: []string{food.ID}, Max: "200", PerDay: 5}
	for _, wrong := range []agent.GrantInput{
		{SpaceID: h.shared, Level: agent.Book, Accounts: []string{food.ID}, Categories: []string{food.ID}, Max: "200", PerDay: 5},
		{SpaceID: h.shared, Level: agent.Book, Accounts: []string{bank.ID}, Categories: []string{bank.ID}, Max: "200", PerDay: 5},
		{SpaceID: h.shared, Level: agent.Book, Accounts: []string{bank.ID}, Categories: []string{food.ID}, Max: "0", PerDay: 5},
		{SpaceID: h.shared, Level: agent.Book, Accounts: []string{bank.ID}, Categories: []string{food.ID}, Max: "200", PerDay: 1001},
		{SpaceID: h.private, Level: agent.Book, Accounts: []string{bank.ID}, Categories: []string{food.ID}, Max: "200", PerDay: 5},
		{SpaceID: h.shared, Level: agent.Read, Accounts: []string{bank.ID}},
	} {
		if _, _, err := a.Agents().Create(ctx, anna.ID, agent.Input{Name: "x", Grants: []agent.GrantInput{wrong}}); !errors.Is(err, agent.ErrInvalid) {
			t.Errorf("%+v: %v", wrong, err)
		}
	}
	created, token, err := a.Agents().Create(ctx, anna.ID, agent.Input{Name: "Bookkeeper",
		Grants: []agent.GrantInput{book, {SpaceID: h.private, Level: agent.Read}}})
	if err != nil {
		t.Fatal(err)
	}
	if g, _ := created.Grant(h.shared); g.Max.Decimal() != "200.00" || g.PerDay != 5 || len(g.Accounts) != 1 || len(g.Categories) != 1 {
		t.Fatalf("%+v", g)
	}
	bot, err := a.Agents().Authenticate(ctx, agent.HashToken(token))
	if err != nil {
		t.Fatal(err)
	}
	if listed, err := a.Agents().List(ctx, anna.ID); err != nil || len(listed) != 1 || !reflect.DeepEqual(listed[0].Grants, bot.Grants) {
		t.Fatalf("%+v %+v %v", listed, bot.Grants, err)
	}

	for _, c := range []struct {
		spaceID string
		needs   space.Capability
		ok      bool
	}{
		{h.shared, space.View, true}, {h.shared, space.Post, true}, {h.shared, space.Prepare, false}, {h.shared, space.Manage, false},
		{h.private, space.View, true}, {h.private, space.Post, false}, {"nowhere", space.View, false},
	} {
		if _, _, err := a.Agents().Scope(ctx, bot, c.spaceID, c.needs); (err == nil) != c.ok {
			t.Errorf("%+v: %v", c, err)
		}
	}

	// Nothing that only a person may do, and no second space.
	scope, _, err := a.Agents().Scope(ctx, bot, h.shared, space.Post)
	if err != nil || scope.AgentID() != bot.ID || scope.PersonID() != anna.ID || !scope.Can(space.Post) || scope.CanAsPerson(space.Post) {
		t.Fatal(scope, err)
	}
	if _, err := a.Spaces().AuthorizeOther(ctx, scope, h.private, space.View); !errors.Is(err, space.ErrForbidden) {
		t.Error("an agent reached a second space:", err)
	}
	l, op := a.Ledger(), uuid.NewV7().String()
	for name, call := range map[string]func() error{
		"account":    func() error { _, err := l.CreateAccount(ctx, scope, op, ledger.NewAccount{}); return err },
		"category":   func() error { _, err := l.CreateCategory(ctx, scope, op, ledger.Expense, "x", ""); return err },
		"change":     func() error { _, err := l.UpdateAccount(ctx, scope, bank.ID, 1, ledger.Details{}); return err },
		"close":      func() error { _, err := l.SetClosed(ctx, scope, bank.ID, 1, true, true); return err },
		"starter":    func() error { return l.AddStarterCategories(ctx, scope, "en") },
		"rate":       func() error { _, err := l.AddRate(ctx, scope, op, "2026-01-01", "EUR", "CHF", "1", ""); return err },
		"rate fix":   func() error { _, err := l.CorrectRate(ctx, scope, op, "x", "1", ""); return err },
		"rate gone":  func() error { return l.DeleteRate(ctx, scope, op, "x") },
		"correct":    func() error { _, err := l.Correct(ctx, scope, op, "x", "1", ledger.Input{}); return err },
		"post":       func() error { _, err := l.Post(ctx, scope, op, ledger.Draft{}); return err },
		"reverse":    func() error { _, err := l.Reverse(ctx, scope, op, "x"); return err },
		"labels":     func() error { _, err := l.SetLabels(ctx, scope, op, "x", 1, ledger.LabelInput{}); return err },
		"original":   func() error { _, _, err := l.Original(ctx, scope, "x"); return err },
		"forget":     func() error { return l.DeleteOriginal(ctx, scope, "x") },
		"rule":       func() error { _, err := l.AddRule(ctx, scope, op, ledger.RuleInput{}); return err },
		"rule fix":   func() error { return l.ChangeRule(ctx, scope, "x", 1, ledger.RuleInput{}) },
		"rule gone":  func() error { return l.DeleteRule(ctx, scope, "x", 1) },
		"rule order": func() error { return l.OrderRules(ctx, scope, nil) },
		"connect":    func() error { _, err := l.Connect(ctx, scope, op, "x", "1", h.private, "y", "1", true); return err },
		"disconnect": func() error { _, err := l.Disconnect(ctx, scope, op, "x", "1"); return err },
		"import":     func() error { _, err := l.BookImport(ctx, scope, op, "x", "t", "en"); return err },
		"undo":       func() error { _, err := l.UndoImport(ctx, scope, op, "x"); return err },
		"prepare": func() error {
			_, err := l.PrepareImport(ctx, scope, op, ledger.ImportInput{})
			return err
		},
		"budget":       func() error { _, err := a.Budgets().Adopt(ctx, scope, op, "x", 1); return err },
		"draft budget": func() error { _, err := a.Budgets().Start(ctx, scope, op, "2026-01", ""); return err },
		"recurring":    func() error { return a.Recurring().Delete(ctx, scope, "x", 1) },
		"transfer":     func() error { return a.Transfers().Delete(ctx, scope, "x", 1) },
		"export":       func() error { _, err := a.Exports().Transactions(ctx, scope, "2026-01-01", "2026-12-31"); return err },
		"export plan":  func() error { _, err := a.Exports().Budget(ctx, scope, "x"); return err },
		"limit":        func() error { return a.Forecasts().SetLimit(ctx, scope, bank.ID, 1, "100") },
		"keep":         func() error { _, err := a.Forecasts().Keep(ctx, scope, op, "", forecast.Settings{}); return err },
		"forget plan":  func() error { return a.Forecasts().Forget(ctx, scope, "x") },
		"fine":         func() error { return a.Unusual().SetFine(ctx, scope, "2026-01-01", "x", "y", true) },
		"goal":         func() error { return a.Goals().Delete(ctx, scope, "x", 1) },
		"space":        func() error { _, err := a.Spaces().Update(ctx, scope, 1, space.Details{}); return err },
	} {
		if err := call(); !errors.Is(err, space.ErrForbidden) {
			t.Errorf("%s: %v", name, err)
		}
	}

	// The agent loses what its person loses, at once.
	manage, err := a.Spaces().Authorize(ctx, anna.ID, h.shared, space.Manage)
	if err != nil {
		t.Fatal(err)
	}
	editor, err := a.Identity().Authenticate(ctx, h.people["editor"].cookie.Value)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Spaces().ChangeRole(ctx, manage, anna.ID, space.Viewer); !errors.Is(err, space.ErrLastOwner) {
		t.Error("the last owner left:", err)
	}
	if err := a.Spaces().ChangeRole(ctx, scope, editor.ID, space.Owner); !errors.Is(err, space.ErrForbidden) {
		t.Error("an agent changed a role:", err)
	}
	for _, change := range []struct {
		id   string
		role space.Role
	}{{editor.ID, space.Owner}, {anna.ID, space.Viewer}} {
		if err := a.Spaces().ChangeRole(ctx, manage, change.id, change.role); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := a.Agents().Scope(ctx, bot, h.shared, space.Post); !errors.Is(err, space.ErrForbidden) {
		t.Error(err)
	}
	if _, _, err := a.Agents().Scope(ctx, bot, h.shared, space.View); err != nil {
		t.Error(err)
	}
}
