package httpserver

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/pblumer/moolah/internal/activity"
	"github.com/pblumer/moolah/internal/agent"
	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/space"
)

// inProcess sends the requests of an MCP client straight to the handler, as
// a program on the same computer would.
type inProcess struct {
	handler http.Handler
	token   string
}

func (p inProcess) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Host = "127.0.0.1:7420"
	r.Header.Set("Authorization", "Bearer "+p.token)
	w := httptest.NewRecorder()
	p.handler.ServeHTTP(w, r)
	return w.Result(), nil
}

func connectAgent(t *testing.T, handler http.Handler, token string) *mcp.ClientSession {
	t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	session, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: "http://127.0.0.1:7420/mcp", MaxRetries: -1,
		HTTPClient: &http.Client{Transport: inProcess{handler, token}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

// callTool returns the output of a tool, or the code of its error.
func callTool(t *testing.T, session *mcp.ClientSession, name string, args map[string]any) (map[string]any, string) {
	t.Helper()
	res, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatal(name, err)
	}
	if res.IsError {
		return nil, res.Content[0].(*mcp.TextContent).Text
	}
	var out map[string]any
	if err := remarshal(res.StructuredContent, &out); err != nil {
		t.Fatal(err)
	}
	return out, ""
}

// restJSON answers a request of the person like the page would get it.
func restJSON(t *testing.T, c *client, method, path, body string) any {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Host = "127.0.0.1:7420"
	r.Header.Set("Origin", origin)
	r.Header.Set("Content-Type", "application/json")
	r.AddCookie(c.cookie)
	w := httptest.NewRecorder()
	c.handler.ServeHTTP(w, r)
	var out any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != http.StatusOK {
		t.Fatal(path, w.Code, w.Body)
	}
	return out
}

func TestReadTools(t *testing.T) {
	t.Parallel()
	h := newHousehold(t)
	anna, ctx := h.people["owner"], t.Context()
	values := h.fill(t, "owner", "{transaction}{budget}")
	account, category, budgetID, until := values("{account}"), values("{category}"), values("{budget}"), values("{until}")
	person, err := h.app.Identity().Authenticate(ctx, anna.cookie.Value)
	if err != nil {
		t.Fatal(err)
	}
	bot, token, err := h.app.Agents().Create(ctx, person.ID, agent.Input{Name: "Reader",
		Grants: []agent.GrantInput{{SpaceID: h.shared, Level: agent.Read}}})
	if err != nil {
		t.Fatal(err)
	}
	session := connectAgent(t, anna.handler, token)

	tools, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range tools.Tools {
		names = append(names, tool.Name)
		for _, outcome := range []string{"success", "denied", "failure"} {
			if !activity.Known("agent.call."+tool.Name, outcome) {
				t.Errorf("a call of %s cannot be recorded", tool.Name)
			}
		}
		books := strings.HasSuffix(tool.Name, "_transaction") || strings.HasPrefix(tool.Name, "propose_")
		if tool.Annotations == nil || tool.Annotations.ReadOnlyHint == books || tool.InputSchema == nil || tool.OutputSchema == nil {
			t.Errorf("%s: no schema or read-only wrong", tool.Name)
		}
	}
	slices.Sort(names)
	want := []string{"categorize_transaction", "get_balances", "get_budget_comparison", "get_forecast", "get_month", "get_operation", "get_version", "list_accounts", "list_budgets",
		"list_categories", "list_recurring", "list_spaces", "list_unusual", "propose_categorization", "propose_transaction", "record_transaction", "reverse_transaction", "search_transactions"}
	if !slices.Equal(names, want) {
		t.Fatal(names)
	}

	spaces, _ := callTool(t, session, "list_spaces", nil)
	if list := spaces["data"].([]any); len(list) != 1 || list[0].(map[string]any)["id"] != h.shared || list[0].(map[string]any)["access"] != "read" {
		t.Fatal(spaces)
	}

	zone, _ := time.LoadLocation(person.TimeZone)
	today := time.Now().In(zone).Format(time.DateOnly)
	path := "/api/v1/spaces/" + h.shared
	cases := []struct {
		tool       string
		args       map[string]any
		method     string
		rest, body string
	}{
		{"list_accounts", nil, "GET", "/accounts", ""},
		{"list_categories", nil, "GET", "/categories", ""},
		{"list_budgets", nil, "GET", "/budgets", ""},
		{"get_balances", nil, "GET", "/worth", ""},
		{"search_transactions", map[string]any{"account_id": account}, "GET", "/search?account=" + account, ""},
		{"search_transactions", map[string]any{"category_id": category, "min": "1"}, "GET", "/search?category=" + category + "&min=1", ""},
		{"get_month", map[string]any{"month": "2026-01"}, "GET", "/months/2026-01", ""},
		{"get_budget_comparison", map[string]any{"budget_id": budgetID, "until": until}, "GET", "/budgets/" + budgetID + "/comparison/" + until, ""},
		{"get_forecast", nil, "POST", "/forecast", `{"today":"` + today + `","first_month":"","complete":[]}`},
		{"list_unusual", nil, "GET", "/unusual?today=" + today, ""},
		{"list_recurring", nil, "GET", "/recurring?today=" + today, ""},
	}
	for _, c := range cases {
		args := map[string]any{"space_id": h.shared}
		for key, value := range c.args {
			args[key] = value
		}
		got, code := callTool(t, session, c.tool, args)
		if code != "" {
			t.Errorf("%s: %s", c.tool, code)
			continue
		}
		if expected := restJSON(t, anna, c.method, path+c.rest, c.body); !reflect.DeepEqual(got["data"], expected) {
			t.Errorf("%s differs from the REST API:\n%v\n%v", c.tool, got["data"], expected)
		}
		if !slices.Contains(got["untrusted_fields"].([]any), any("counterparty")) {
			t.Errorf("%s: texts are not marked", c.tool)
		}

		// Without a grant, everything answers as if nothing were there.
		for _, other := range []string{h.private, "nowhere"} {
			args["space_id"] = other
			if _, code := callTool(t, session, c.tool, args); code != "space_not_found" {
				t.Errorf("%s in %s: %q", c.tool, other, code)
			}
		}
	}

	// IDs of a space without grant find nothing, like unknown ones.
	scope, err := h.app.Spaces().Authorize(ctx, person.ID, h.private, space.View)
	if err != nil {
		t.Fatal(err)
	}
	accounts, err := h.app.Ledger().Accounts(ctx, scope)
	if err != nil || len(accounts) == 0 {
		t.Fatal(accounts, err)
	}
	for _, field := range []string{"account_id", "category_id"} {
		for _, foreign := range accounts {
			got, code := callTool(t, session, "search_transactions", map[string]any{"space_id": h.shared, field: foreign.ID})
			unknown, other := callTool(t, session, "search_transactions", map[string]any{"space_id": h.shared, field: "unknown"})
			if code != other || !reflect.DeepEqual(got, unknown) {
				t.Errorf("%s %s: %v %q, unknown %v %q", field, foreign.ID, got, code, unknown, other)
			}
		}
	}
	if _, code := callTool(t, session, "get_budget_comparison", map[string]any{"space_id": h.private, "budget_id": budgetID, "until": until}); code != "space_not_found" {
		t.Error(code)
	}

	// The daily limit refuses a page that would exceed it, and stays.
	for n := agent.ReadPerDay; n > 0; {
		err := h.app.Agents().Read(ctx, bot, h.shared, n)
		if errors.Is(err, agent.ErrReadLimit) {
			n /= 2
		} else if err != nil {
			t.Fatal(err)
		}
	}
	if _, code := callTool(t, session, "list_categories", map[string]any{"space_id": h.shared}); code != "read_limit" {
		t.Errorf("the daily limit did not stop reading: %q", code)
	}
	if _, code := callTool(t, session, "search_transactions", map[string]any{"space_id": h.shared, "text": "nothing like this"}); code != "" {
		t.Errorf("an empty page counts nothing: %q", code)
	}
}

func TestPage(t *testing.T) {
	t.Parallel()
	list := make([]any, 250)
	for i := range list {
		list[i] = i
	}
	var seen []any
	after := ""
	for range 3 {
		got, next, err := page(list, after)
		if err != nil || len(got.([]any)) > agent.ReadPage {
			t.Fatal(got, err)
		}
		seen, after = append(seen, got.([]any)...), next
	}
	if after != "" || !reflect.DeepEqual(seen, list) {
		t.Fatal(after, len(seen))
	}
	for _, wrong := range []string{"-1", "251", "x"} {
		if _, _, err := page(list, wrong); err == nil {
			t.Error(wrong)
		}
	}
}

// TestReadLimit pages through more entries than an agent may read in a day.
// Most of the day is used up before, so that few entries are needed.
func TestReadLimit(t *testing.T) {
	t.Parallel()
	h := newHousehold(t)
	ctx, values := t.Context(), h.fill(t, "owner", "{account}{category}")
	person, err := h.app.Identity().Authenticate(ctx, h.people["owner"].cookie.Value)
	if err != nil {
		t.Fatal(err)
	}
	scope, err := h.app.Spaces().Authorize(ctx, person.ID, h.shared, space.Post)
	if err != nil {
		t.Fatal(err)
	}
	const left = agent.ReadPage
	const entries = left + agent.ReadPage + 1
	for i := range entries {
		if _, err := h.app.Ledger().Record(ctx, scope, uuid.NewV7().String(), ledger.Input{Kind: ledger.Spending,
			Date: ledger.Date(time.Date(2026, 1, 1+i%28, 0, 0, 0, 0, time.UTC).Format(time.DateOnly)), AccountID: values("{account}"),
			Parts: []ledger.InputPart{{CategoryID: values("{category}"), Amount: "1"}}}); err != nil {
			t.Fatal(err)
		}
	}
	bot, token, err := h.app.Agents().Create(ctx, person.ID, agent.Input{Name: "Copier", Grants: []agent.GrantInput{{SpaceID: h.shared, Level: agent.Read}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.app.Agents().Read(ctx, bot, h.shared, agent.ReadPerDay-left); err != nil {
		t.Fatal(err)
	}
	session := connectAgent(t, h.people["owner"].handler, token)
	read, after := 0, ""
	for {
		got, code := callTool(t, session, "search_transactions", map[string]any{"space_id": h.shared, "after": after})
		if code == "read_limit" {
			break
		}
		if code != "" {
			t.Fatal(code)
		}
		read += len(got["data"].(map[string]any)["transactions"].([]any))
		next, _ := got["next"].(string)
		if next == "" {
			t.Fatalf("read all %d entries", read)
		}
		after = next
	}
	if read != left {
		t.Errorf("read %d rows", read)
	}
}
