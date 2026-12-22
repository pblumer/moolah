package smoke

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"uuid"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// TestSampleAgent runs a small agent against a real instance through
// "moolah mcp", as Claude Desktop would start it (M5.6). The agent reads the
// rows of a fixture statement and records each; what its grant allows is
// booked, the rest proposed. A person approves the proposals, and the agent
// reads back what was committed. With the key revoked it gets nothing.
func TestSampleAgent(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	secret := filepath.Join(root, "passphrase")
	if err := os.WriteFile(secret, []byte(passphrase), 0o600); err != nil {
		t.Fatal(err)
	}
	data := []string{"--data-dir", filepath.Join(root, "data"), "--passphrase-file", secret}
	must(t, append([]string{"init"}, data...)...)
	_, base := start(t, data...)
	link, err := os.ReadFile(filepath.Join(root, "data", "setup-link"))
	if err != nil {
		t.Fatal(err)
	}
	_, setup, _ := strings.Cut(strings.TrimSpace(string(link)), "#setup=")
	anna := newBrowser(t, base)
	call := func(method, path, body string, want int) map[string]any {
		t.Helper()
		status, got := anna.call(method, path, body)
		if status != want {
			t.Fatalf("%s %s: %d %s", method, path, status, got)
		}
		var out map[string]any
		_ = json.Unmarshal([]byte(got), &out)
		return out
	}
	call("POST", "/api/v1/owner", `{"setup_token":"`+setup+`","login_name":"anna","password":"synthetic password",
		"settings":{"locale":"en","time_zone":"Europe/Zurich","currency":"CHF","fiscal_year_start_month":1}}`, 201)
	_, spaces := anna.call("GET", "/api/v1/spaces", "")
	var all []map[string]any
	if err := json.Unmarshal([]byte(spaces), &all); err != nil || len(all) != 1 {
		t.Fatal(spaces, err)
	}
	space := all[0]["id"].(string)
	path := "/api/v1/spaces/" + space
	giro := call("POST", path+"/accounts", `{"operation":"`+uuid.New().String()+`","kind":"bank","currency":"CHF","name":"Giro",
		"institution":"","reference":"","opening_balance":"0","opening_date":"2026-01-01"}`, 201)["id"].(string)
	category := func(kind, name string) string {
		return call("POST", path+"/categories", `{"operation":"`+uuid.New().String()+`","type":"`+kind+`","name":"`+name+`","parent_id":""}`, 201)["id"].(string)
	}
	groceries := category("expense", "Groceries")
	category("expense", "Other")
	category("income", "Wages")
	created := call("POST", "/api/v1/agents", `{"name":"Sample agent","grants":[{"space_id":"`+space+`","level":"book",
		"accounts":["`+giro+`"],"categories":["`+groceries+`"],"max":"100","per_day":50}]}`, 201)

	// The agent, started like an MCP client starts it: no address or key
	// on the command line.
	agentKey := created["token"].(string)
	connect := func() *mcp.ClientSession {
		t.Helper()
		cmd := command(t, "mcp")
		cmd.Env = append(cmd.Env, "MOOLAH_ADDRESS="+base, "MOOLAH_TOKEN="+agentKey)
		cmd.Stderr = os.Stderr
		client := mcp.NewClient(&mcp.Implementation{Name: "sample agent", Version: "1"}, nil)
		session, err := client.Connect(t.Context(), &mcp.CommandTransport{Command: cmd}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = session.Close() })
		return session
	}
	session := connect()
	// The newest version, without falling back to an older one.
	if got := session.InitializeResult().ProtocolVersion; got != "2026-07-28" {
		t.Errorf("protocol version %s", got)
	}
	tool := func(name string, args map[string]any) map[string]any {
		t.Helper()
		res, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil || res.IsError {
			t.Fatalf("%s: %v %v", name, err, res)
		}
		var out map[string]any
		raw, _ := json.Marshal(res.StructuredContent)
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	rows := statementRows(t, "camt-02.xml")
	outcomes := sampleAgent(t, tool, space, rows)

	// Exactly what the grant allows is booked: expenses on Giro for
	// groceries up to 100.
	booked := map[string]bool{}
	for i, row := range rows {
		amount := cents(t, row.Amount)
		allowed := amount < 0 && amount >= -100_00 && foodCategory(row) == "Groceries"
		got := outcomes[i].result
		if allowed && got != "booked" || !allowed && got != "proposed" {
			t.Errorf("%s %s: %s", row.Counterparty, row.Amount, got)
		}
		booked[outcomes[i].operation] = got == "booked"
	}

	// The person approves every proposal; then the agent sees all booked.
	var proposals []map[string]any
	_, list := anna.call("GET", path+"/proposals", "")
	if err := json.Unmarshal([]byte(list), &proposals); err != nil {
		t.Fatal(list, err)
	}
	if len(proposals) != 3 {
		t.Fatalf("%d proposals", len(proposals))
	}
	for _, p := range proposals {
		if got := call("POST", path+"/proposals/"+p["id"].(string)+"/approval", `{"hash":"`+p["hash"].(string)+`"}`, 200); got["state"] != "booked" {
			t.Error(got)
		}
	}
	for _, o := range outcomes {
		if got := tool("get_operation", map[string]any{"space_id": space, "operation": o.operation}); got["state"] != "booked" {
			t.Errorf("%s: %v", o.operation, got)
		}
	}
	var sum int64
	for _, row := range rows {
		sum += cents(t, row.Amount)
	}
	accounts := tool("list_accounts", map[string]any{"space_id": space})["data"].([]any)
	if balance := accounts[0].(map[string]any)["balance"].(string); cents(t, balance) != sum {
		t.Errorf("balance %s, want %d cents", balance, sum)
	}

	// Revoked: the next call gets nothing.
	ag := created["agent"].(map[string]any)
	call("POST", "/api/v1/agents/"+ag["id"].(string)+"/revocation", fmt.Sprintf(`{"version":%v}`, ag["version"]), 200)
	if res, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "list_accounts", Arguments: map[string]any{"space_id": space}}); err == nil && !res.IsError {
		t.Error("a revoked key read:", res.StructuredContent)
	}
}

type row struct {
	Booked       string `json:"booked"`
	Amount       string `json:"amount"`
	Counterparty string `json:"counterparty"`
	Text         string `json:"text"`
}

func statementRows(t *testing.T, file string) []row {
	t.Helper()
	content, err := os.ReadFile("../../testdata/statements/expected.json")
	if err != nil {
		t.Fatal(err)
	}
	var all map[string]struct {
		Rows []row `json:"rows"`
	}
	if err := json.Unmarshal(content, &all); err != nil {
		t.Fatal(err)
	}
	return all[file].Rows
}

// foodCategory is how the sample agent sorts a row.
func foodCategory(r row) string {
	switch {
	case !strings.HasPrefix(r.Amount, "-"):
		return "Wages"
	case strings.Contains(r.Counterparty+" "+r.Text, "Lebensmittel"), strings.Contains(r.Text, "Kaffee"):
		return "Groceries"
	}
	return "Other"
}

type outcome struct{ operation, result string }

// sampleAgent records each row of a statement on the first account, with the
// category it guesses; it learns the IDs from the read tools.
func sampleAgent(t *testing.T, tool func(string, map[string]any) map[string]any, space string, rows []row) []outcome {
	t.Helper()
	accounts := tool("list_accounts", map[string]any{"space_id": space})["data"].([]any)
	account := accounts[0].(map[string]any)["id"].(string)
	categories := map[string]string{}
	for _, c := range tool("list_categories", map[string]any{"space_id": space})["data"].([]any) {
		c := c.(map[string]any)
		categories[c["name"].(string)] = c["id"].(string)
	}
	var out []outcome
	for _, r := range rows {
		kind, amount := "income", r.Amount
		if strings.HasPrefix(amount, "-") {
			kind, amount = "expense", amount[1:]
		}
		op := uuid.New().String()
		got := tool("record_transaction", map[string]any{"space_id": space, "operation": op, "kind": kind, "date": r.Booked,
			"account_id": account, "parts": []map[string]any{{"category_id": categories[foodCategory(r)], "amount": amount}},
			"counterparty": r.Counterparty, "note": r.Text})
		out = append(out, outcome{op, got["result"].(string)})
	}
	if !slices.ContainsFunc(out, func(o outcome) bool { return o.result == "booked" }) {
		t.Fatal("nothing booked:", out)
	}
	return out
}

func cents(t *testing.T, amount string) int64 {
	t.Helper()
	var whole, part int64
	negative := strings.HasPrefix(amount, "-")
	if _, err := fmt.Sscanf(strings.Replace(strings.TrimPrefix(amount, "-"), ".", " ", 1), "%d %d", &whole, &part); err != nil {
		t.Fatal(amount, err)
	}
	if negative {
		return -(whole*100 + part)
	}
	return whole*100 + part
}
