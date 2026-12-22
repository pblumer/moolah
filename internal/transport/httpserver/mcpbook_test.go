package httpserver

import (
	"encoding/json"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"uuid"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/pblumer/moolah/internal/agent"
)

// TestBookingTools checks the answers of the booking tools; the limits
// themselves are tested in the store (TestAgentLimits).
func TestBookingTools(t *testing.T) {
	t.Parallel()
	h := newHousehold(t)
	anna, ctx := h.people["owner"], t.Context()
	values := h.fill(t, "owner", "{account}{category}")
	account, category := values("{account}"), values("{category}")
	person, err := h.app.Identity().Authenticate(ctx, anna.cookie.Value)
	if err != nil {
		t.Fatal(err)
	}
	newAgent := func(level agent.Level) string {
		grant := agent.GrantInput{SpaceID: h.shared, Level: level}
		if level == agent.Book {
			grant.Accounts, grant.Categories, grant.Max, grant.PerDay = []string{account}, []string{category}, "100", 20
		}
		_, token, err := h.app.Agents().Create(ctx, person.ID, agent.Input{Name: string(level), Grants: []agent.GrantInput{grant}})
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	session := connectAgent(t, anna.handler, newAgent(agent.Book))
	spend := func(op, amount string) map[string]any {
		return map[string]any{"space_id": h.shared, "operation": op, "kind": "expense", "date": "2026-01-02", "account_id": account,
			"parts": []map[string]any{{"category_id": category, "amount": amount}}, "counterparty": "Bakery"}
	}
	result := func(session *mcp.ClientSession, tool string, args map[string]any, want, reason string) map[string]any {
		t.Helper()
		out, code := callTool(t, session, tool, args)
		if code != "" || out["result"] != want || (out["reason"] != nil || reason != "") && out["reason"] != reason {
			t.Fatalf("%v %q, want %s %s", out, code, want, reason)
		}
		transaction, _ := out["transaction"].(map[string]any)
		return transaction
	}

	op := uuid.New().String()
	first := result(session, "record_transaction", spend(op, "100"), "booked", "")
	if first["labels"].(map[string]any)["counterparty"] != "Bakery" || first["amount"] != "100.00" {
		t.Error(first)
	}
	again := result(session, "record_transaction", spend(op, "100"), "replayed", "")
	if again["id"] != first["id"] {
		t.Error("a repeated call booked again:", again["id"], first["id"])
	}
	result(session, "record_transaction", spend(op, "99"), "refused", "operation")
	result(session, "record_transaction", spend(uuid.New().String(), "100.01"), "proposed", "")
	result(session, "categorize_transaction", map[string]any{"space_id": h.shared, "operation": uuid.New().String(),
		"transaction_id": first["id"], "version": first["version"], "category_id": category}, "conflict", "")

	reverse := func(version any) map[string]any {
		return map[string]any{"space_id": h.shared, "operation": uuid.New().String(), "transaction_id": first["id"], "version": version}
	}
	reversed := result(session, "reverse_transaction", reverse(first["version"]), "booked", "")
	if reversed["deleted"] != true {
		t.Error(reversed)
	}
	result(session, "reverse_transaction", reverse(first["version"]), "conflict", "")

	elsewhere := spend(uuid.New().String(), "1")
	elsewhere["space_id"] = h.private
	if _, code := callTool(t, session, "record_transaction", elsewhere); code != "space_not_found" {
		t.Error("a space without grant:", code)
	}
	reader := connectAgent(t, anna.handler, newAgent(agent.Read))
	result(reader, "record_transaction", spend(uuid.New().String(), "1"), "refused", "level")
	result(reader, "propose_transaction", spend(uuid.New().String(), "1"), "refused", "level")
}

// TestProposalTools follows proposals from the agent to the person and back
// (M5.5): the agent sees the right state at every step.
func TestProposalTools(t *testing.T) {
	t.Parallel()
	h := newHousehold(t)
	anna, ctx := h.people["owner"], t.Context()
	values := h.fill(t, "owner", "{account}{category}")
	account, category := values("{account}"), values("{category}")
	person, err := h.app.Identity().Authenticate(ctx, anna.cookie.Value)
	if err != nil {
		t.Fatal(err)
	}
	newAgent := func(level agent.Level) string {
		grant := agent.GrantInput{SpaceID: h.shared, Level: level}
		if level == agent.Book {
			grant.Accounts, grant.Categories, grant.Max, grant.PerDay = []string{account}, []string{category}, "100", 20
		}
		_, token, err := h.app.Agents().Create(ctx, person.ID, agent.Input{Name: string(level), Grants: []agent.GrantInput{grant}})
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	session := connectAgent(t, anna.handler, newAgent(agent.Book))
	spend := func(op, amount string) map[string]any {
		return map[string]any{"space_id": h.shared, "operation": op, "kind": "expense", "date": "2026-01-02", "account_id": account,
			"parts": []map[string]any{{"category_id": category, "amount": amount}}, "counterparty": "Garage"}
	}
	call := func(session *mcp.ClientSession, tool string, args map[string]any, want, reason string) map[string]any {
		t.Helper()
		out, code := callTool(t, session, tool, args)
		if code != "" || out["result"] != want || out["reason"] != nil && out["reason"] != reason || out["reason"] == nil && reason != "" {
			t.Fatalf("%s: %v %q, want %s %s", tool, out, code, want, reason)
		}
		p, _ := out["proposal"].(map[string]any)
		return p
	}
	operation := func(op string) map[string]any {
		t.Helper()
		out, code := callTool(t, session, "get_operation", map[string]any{"space_id": h.shared, "operation": op})
		if code != "" {
			t.Fatal(code)
		}
		return out
	}
	waiting := func(id string) map[string]any {
		t.Helper()
		r := httptest.NewRequest("GET", "/api/v1/spaces/"+h.shared+"/proposals", nil)
		r.Host = "127.0.0.1:7420"
		r.AddCookie(anna.cookie)
		w := httptest.NewRecorder()
		anna.handler.ServeHTTP(w, r)
		var all []map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &all); err != nil || w.Code != 200 {
			t.Fatal(w.Code, w.Body, err)
		}
		for _, p := range all {
			if p["id"] == id {
				return p
			}
		}
		t.Fatal("not listed:", id)
		return nil
	}
	decide := func(id, what, hash string) (int, map[string]any) {
		status, got, _ := anna.do("POST", "/api/v1/spaces/"+h.shared+"/proposals/"+id+"/"+what, `{"hash":"`+hash+`"}`)
		return status, got
	}

	// Beyond the largest amount: proposed, the same answer when repeated.
	op := uuid.New().String()
	p := call(session, "record_transaction", spend(op, "250"), "proposed", "")
	if p["state"] != "proposed" || !reflect.DeepEqual(p["reasons"], []any{"amount"}) {
		t.Fatal(p)
	}
	if again := call(session, "record_transaction", spend(op, "250"), "proposed", ""); again["id"] != p["id"] {
		t.Error("proposed twice:", again["id"], p["id"])
	}
	call(session, "record_transaction", spend(op, "251"), "refused", "operation")
	if got := operation(op); got["state"] != "proposed" || got["proposal_id"] != p["id"] {
		t.Error(got)
	}

	// The person sees what was proposed and approves exactly that.
	shown := waiting(p["id"].(string))
	if shown["why"] != "" || shown["agent_name"] != "book" || shown["kind"] != "transaction.record" {
		t.Error(shown)
	}
	if status, got := decide(p["id"].(string), "approval", strings.Repeat("0", 64)); status != 409 || code(got) != "operation_invalid" {
		t.Error("approved with another hash:", status, got)
	}
	if status, got := decide(p["id"].(string), "approval", shown["hash"].(string)); status != 200 || got["state"] != "booked" {
		t.Fatal(status, got)
	}
	if status, got := decide(p["id"].(string), "approval", shown["hash"].(string)); status != 409 || code(got) != "proposal_decided" {
		t.Error("approved twice:", status, got)
	}
	if got := operation(op); got["state"] != "booked" || got["transaction_id"] == nil {
		t.Error(got)
	}
	call(session, "record_transaction", spend(op, "250"), "replayed", "")

	// Proposed on purpose, within the limits, and refused by the person.
	asked := uuid.New().String()
	why := spend(asked, "5")
	why["why"] = "Repair of the bike"
	q := call(session, "propose_transaction", why, "proposed", "")
	if !reflect.DeepEqual(q["reasons"], []any{}) || waiting(q["id"].(string))["why"] != "Repair of the bike" {
		t.Error(q)
	}
	if status, got := decide(q["id"].(string), "refusal", waiting(q["id"].(string))["hash"].(string)); status != 200 || got["state"] != "refused" {
		t.Fatal(status, got)
	}
	if got := operation(asked); got["state"] != "refused" {
		t.Error(got)
	}
	call(session, "propose_transaction", why, "refused", "person")

	// Reversing beyond the limit is a proposal, too.
	big := h.post(t, "owner", "/api/v1/spaces/"+h.shared+"/transactions", `{"operation":"`+uuid.New().String()+`","kind":"expense","date":"2026-01-03","account_id":"`+
		account+`","parts":[{"category_id":"`+category+`","amount":"300"}]}`)
	call(session, "reverse_transaction", map[string]any{"space_id": h.shared, "operation": uuid.New().String(), "transaction_id": big["id"], "version": big["version"]}, "proposed", "")

	// An agent that may only propose: every booking becomes a proposal.
	proposer := connectAgent(t, anna.handler, newAgent(agent.Propose))
	r := call(proposer, "record_transaction", spend(uuid.New().String(), "1"), "proposed", "")
	if !reflect.DeepEqual(r["reasons"], []any{"account", "category", "amount"}) {
		t.Error(r)
	}
	if got, _ := callTool(t, proposer, "get_operation", map[string]any{"space_id": h.shared, "operation": op}); got["state"] != "unknown" {
		t.Error("another agent saw the operation:", got)
	}
	if _, code := callTool(t, proposer, "get_operation", map[string]any{"space_id": h.private, "operation": op}); code != "space_not_found" {
		t.Error("a space without grant:", code)
	}
}
