package httpserver

import (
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
	result(session, "record_transaction", spend(uuid.New().String(), "100.01"), "refused", "amount")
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
}
