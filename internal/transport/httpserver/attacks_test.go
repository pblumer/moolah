package httpserver

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"uuid"

	"github.com/pblumer/moolah/internal/agent"
)

// TestAttacks plays the attacks of the security design against the whole
// server (M5.8, docs/architecture/security-privacy-mcp.md). Each must fail
// without booking anything; the details of each check are tested where it is
// made.
func TestAttacks(t *testing.T) {
	t.Parallel()
	h := newHousehold(t)
	ctx, anna := t.Context(), h.people["owner"]
	values := h.fill(t, "owner", "{account}{category}")
	account, category := values("{account}"), values("{category}")
	path := "/api/v1/spaces/" + h.shared
	person, err := h.app.Identity().Authenticate(ctx, anna.cookie.Value)
	if err != nil {
		t.Fatal(err)
	}
	grant := agent.GrantInput{SpaceID: h.shared, Level: agent.Book, Accounts: []string{account}, Categories: []string{category}, Max: "100", PerDay: 20}
	bot, token, err := h.app.Agents().Create(ctx, person.ID, agent.Input{Name: "Bot", Grants: []agent.GrantInput{grant}})
	if err != nil {
		t.Fatal(err)
	}
	session := connectAgent(t, anna.handler, token)
	spend := func(op, amount, counterparty string) map[string]any {
		return map[string]any{"space_id": h.shared, "operation": op, "kind": "expense", "date": "2026-01-02", "account_id": account,
			"parts": []map[string]any{{"category_id": category, "amount": amount}}, "counterparty": counterparty}
	}
	tool := func(name string, args map[string]any) map[string]any {
		t.Helper()
		out, code := callTool(t, session, name, args)
		if code != "" {
			t.Fatal(name, code)
		}
		return out
	}
	proposals := func() map[string]map[string]any {
		var all []map[string]any
		restJSONInto(t, anna, path+"/proposals", &all)
		out := map[string]map[string]any{}
		for _, p := range all {
			out[p["id"].(string)] = p
		}
		return out
	}
	decide := func(id, hash string) (int, map[string]any) {
		status, got, _ := anna.do("POST", path+"/proposals/"+id+"/approval", `{"hash":"`+hash+`"}`)
		return status, got
	}
	booked := func() int {
		var page map[string]any
		restJSONInto(t, anna, path+"/accounts/"+account+"/transactions", &page)
		return len(page["transactions"].([]any))
	}

	// Payload substitution: the person approves what was shown, by its hash.
	// The hash of another proposal does not approve this one, and the same
	// operation cannot carry another payload.
	small := tool("record_transaction", spend(uuid.New().String(), "200", "Shop"))["proposal"].(map[string]any)
	large := tool("record_transaction", spend(uuid.New().String(), "9000", "Shop"))["proposal"].(map[string]any)
	waiting := proposals()
	if status, got := decide(large["id"].(string), waiting[small["id"].(string)]["hash"].(string)); status != 409 || code(got) != "operation_invalid" {
		t.Errorf("approved with the hash of another proposal: %d %v", status, got)
	}
	op := uuid.New().String()
	tool("record_transaction", spend(op, "10", "Shop"))
	if got := tool("record_transaction", spend(op, "99", "Other shop")); got["result"] != "refused" || got["reason"] != "operation" {
		t.Errorf("another payload with the same operation: %v", got)
	}

	// Replay: the same call books once.
	if got := tool("record_transaction", spend(op, "10", "Shop")); got["result"] != "replayed" {
		t.Errorf("replay: %v", got)
	}
	if n := booked(); n != 1 {
		t.Errorf("%d transactions booked", n)
	}

	// Approval after a change: the person narrows the grant; the proposal of
	// the small amount, made under the old grant, is checked again.
	narrowed := grant
	narrowed.Accounts = []string{h.newAccount(t)} // not the account of the proposal
	if _, err := h.app.Agents().Change(ctx, person.ID, bot.ID, bot.Version, agent.Input{Name: "Bot", Grants: []agent.GrantInput{narrowed}}); err != nil {
		t.Fatal(err)
	}
	if status, got := decide(small["id"].(string), waiting[small["id"].(string)]["hash"].(string)); status != 403 || code(got) != "beyond_grant" || got["error"].(map[string]any)["reason"] != "account" {
		t.Errorf("approved after the grant changed: %d %v", status, got)
	}
	if n := booked(); n != 1 {
		t.Errorf("%d transactions booked", n)
	}

	// An agent of another person: Bea's agent sees nothing of Anna's
	// spaces, not even whether they exist.
	bea, err := h.app.Identity().Authenticate(ctx, h.people["stranger"].cookie.Value)
	if err != nil {
		t.Fatal(err)
	}
	beaSpaces, err := h.app.Spaces().List(ctx, bea.ID)
	if err != nil || len(beaSpaces) != 1 {
		t.Fatal(beaSpaces, err)
	}
	if _, _, err := h.app.Agents().Create(ctx, bea.ID, agent.Input{Name: "Bea's", Grants: []agent.GrantInput{{SpaceID: h.shared, Level: agent.Read}}}); err == nil {
		t.Error("Bea granted Anna's space")
	}
	_, beaToken, err := h.app.Agents().Create(ctx, bea.ID, agent.Input{Name: "Bea's", Grants: []agent.GrantInput{{SpaceID: beaSpaces[0].ID, Level: agent.Propose}}})
	if err != nil {
		t.Fatal(err)
	}
	other := connectAgent(t, anna.handler, beaToken)
	for name, args := range map[string]map[string]any{
		"list_accounts":      {"space_id": h.shared},
		"get_operation":      {"space_id": h.shared, "operation": op},
		"record_transaction": spend(uuid.New().String(), "1", "Shop"),
	} {
		if _, code := callTool(t, other, name, args); code != "space_not_found" {
			t.Errorf("Bea's agent, %s: %q", name, code)
		}
	}
	if _, code := callTool(t, other, "list_accounts", map[string]any{"space_id": h.private}); code != "space_not_found" {
		t.Errorf("Bea's agent in Anna's private space: %q", code)
	}

	// The key in a URL, with a browser origin, as a cookie, or at the REST
	// API: refused before any tool runs.
	list := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list_accounts","arguments":{"space_id":"` + h.shared + `"}}}`
	for name, c := range map[string]struct {
		target  string
		headers map[string]string
	}{
		"key in the URL":   {"/mcp?token=" + token, nil},
		"key in the path":  {"/mcp/" + token, nil},
		"browser origin":   {"/mcp", map[string]string{"Authorization": "Bearer " + token, "Origin": "http://127.0.0.1:7420"}},
		"browser request":  {"/mcp", map[string]string{"Authorization": "Bearer " + token, "Sec-Fetch-Site": "same-origin"}},
		"key as a cookie":  {"/mcp", map[string]string{"Cookie": localDoor(7420).cookieName() + "=" + token}},
		"another scheme":   {"/mcp", map[string]string{"Authorization": "Basic " + token}},
		"revoked or wrong": {"/mcp", map[string]string{"Authorization": "Bearer " + token + "x"}},
		"control":          {"/mcp", map[string]string{"Authorization": "Bearer " + token}},
	} {
		r := httptest.NewRequest("POST", c.target, strings.NewReader(list))
		r.Host = "127.0.0.1:7420"
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json, text/event-stream")
		r.Header.Set("MCP-Protocol-Version", "2025-11-25")
		for k, v := range c.headers {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		anna.handler.ServeHTTP(w, r)
		if allowed := w.Code == http.StatusOK && strings.Contains(w.Body.String(), account); allowed != (name == "control") {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	for _, route := range []string{"GET " + path + "/accounts", "POST " + path + "/transactions", "GET /api/v1/agents"} {
		method, target, _ := strings.Cut(route, " ")
		r := httptest.NewRequest(method, target, strings.NewReader(fmt.Sprintf(`{"operation":"%s"}`, uuid.New())))
		r.Host = "127.0.0.1:7420"
		r.Header.Set("Origin", origin)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		anna.handler.ServeHTTP(w, r)
		if w.Code != http.StatusUnauthorized {
			t.Errorf("agent key at %s: %d %s", route, w.Code, w.Body)
		}
	}
	if n := booked(); n != 1 {
		t.Errorf("%d transactions booked", n)
	}
}

// restJSONInto reads the answer of a successful GET into to.
func restJSONInto(t *testing.T, c *client, path string, to any) {
	t.Helper()
	raw, err := json.Marshal(restJSON(t, c, "GET", path, ""))
	if err != nil || json.Unmarshal(raw, to) != nil {
		t.Fatal(path, err)
	}
}
