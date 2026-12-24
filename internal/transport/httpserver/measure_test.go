//go:build measure

package httpserver

import (
	"encoding/json"
	"os"
	"slices"
	"strconv"
	"testing"
	"time"
	"uuid"

	"github.com/pblumer/moolah/internal/agent"
	"github.com/pblumer/moolah/internal/space"
)

// TestMeasureAgents measures the MCP tools in a space with 100,000 entries,
// through the whole server as an agent calls them (M5.8). It runs with
// "make measure", which builds with the tag measure.
func TestMeasureAgents(t *testing.T) {
	if os.Getenv("MEASURE") == "" {
		t.Skip("run make measure")
	}
	entries, err := strconv.Atoi(os.Getenv("MEASURE"))
	if err != nil {
		t.Fatal(err)
	}
	h := newHousehold(t)
	ctx, anna := t.Context(), h.people["owner"]
	path := "/api/v1/spaces/" + h.shared
	var banks []string
	for _, currency := range []string{"CHF", "CHF", "CHF", "EUR"} {
		banks = append(banks, h.post(t, "owner", path+"/accounts", `{"operation":"{operation}","kind":"bank","currency":"`+currency+`",
			"name":"Bank","institution":"","reference":"","opening_balance":"0","opening_date":"2016-01-01"}`)["id"].(string))
	}
	h.post(t, "owner", path+"/rates", `{"operation":"{operation}","date":"2016-01-01","base":"EUR","quote":"CHF","value":"1.05","source":"Bank"}`)
	var categories []struct {
		ID, Type      string
		Uncategorized bool
	}
	if err := json.Unmarshal([]byte(h.raw(t, "owner", path+"/categories")), &categories); err != nil {
		t.Fatal(err)
	}
	var spent []string
	for _, c := range categories {
		if c.Type == "expense" && !c.Uncategorized {
			spent = append(spent, c.ID)
		}
	}
	person, err := h.app.Identity().Authenticate(ctx, anna.cookie.Value)
	if err != nil {
		t.Fatal(err)
	}
	scope, err := h.app.Spaces().Authorize(ctx, person.ID, h.shared, space.Post)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	n, err := h.app.StoreForMeasure().FillForMeasure(ctx, scope, entries, banks, spent)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d entries in %v", n, time.Since(start).Round(time.Second))

	_, token, err := h.app.Agents().Create(ctx, person.ID, agent.Input{Name: "Measured", Grants: []agent.GrantInput{{SpaceID: h.shared,
		Level: agent.Book, Accounts: []string{banks[0]}, Categories: []string{spent[0]}, Max: "100", PerDay: 20}}})
	if err != nil {
		t.Fatal(err)
	}
	session := connectAgent(t, anna.handler, token)
	const limit = 300 * time.Millisecond
	measure := func(name string, limit time.Duration, do func()) {
		t.Helper()
		var times []time.Duration
		for range 5 {
			start := time.Now()
			do()
			times = append(times, time.Since(start))
		}
		slices.Sort(times)
		t.Logf("%-28s %4d ms (slowest %d ms)", name, times[2].Milliseconds(), times[4].Milliseconds())
		if times[2] > limit {
			t.Errorf("%s takes %v, more than %v", name, times[2], limit)
		}
	}
	read := func(tool string, args map[string]any) func() {
		return func() {
			args["space_id"] = h.shared
			if _, code := callTool(t, session, tool, args); code != "" {
				t.Fatal(tool, code)
			}
		}
	}
	measure("list_accounts", limit, read("list_accounts", map[string]any{}))
	measure("get_balances", limit, read("get_balances", map[string]any{}))
	measure("get_month", limit, read("get_month", map[string]any{"month": "2025-11"}))
	measure("search_transactions", limit, read("search_transactions", map[string]any{}))
	measure("search_transactions, text", limit, read("search_transactions", map[string]any{"text": "bought"}))
	measure("record_transaction", limit, func() {
		got, code := callTool(t, session, "record_transaction", map[string]any{"space_id": h.shared, "operation": uuid.New().String(),
			"kind": "expense", "date": "2025-12-31", "account_id": banks[0], "parts": []map[string]any{{"category_id": spent[0], "amount": "12.50"}}})
		if code != "" || got["result"] != "booked" {
			t.Fatal(got, code)
		}
	})

	measure("activity of the space", limit, func() {
		if status, body, _ := anna.do("GET", path+"/activity", ""); status != 200 || len(body["events"].([]any)) == 0 {
			t.Fatal(status, body)
		}
	})

	// Copying: page through everything until the daily limit stops it.
	after, pages := "", 0
	for {
		start := time.Now()
		got, code := callTool(t, session, "search_transactions", map[string]any{"space_id": h.shared, "after": after})
		took := time.Since(start)
		if code == "read_limit" {
			t.Logf("%-28s %4d ms after %d pages", "refused page", took.Milliseconds(), pages)
			if took > time.Second {
				t.Errorf("the refused page takes %v, more than a second", took)
			}
			break
		}
		if code != "" {
			t.Fatal(code)
		}
		pages++
		if after, _ = got["next"].(string); after == "" || pages > agent.ReadPerDay/agent.ReadPage {
			t.Fatalf("not stopped after %d pages", pages)
		}
	}

	start = time.Now()
	if found, err := h.app.StoreForMeasure().Examine(ctx); err != nil || len(found.Problems) > 0 {
		t.Errorf("%+v %v", found, err)
	}
	t.Logf("%-28s %4d ms", "check everything", time.Since(start).Milliseconds())

	// A backup does not hold up those who go on working.
	if status, body, _ := anna.do("PUT", "/api/v1/backups", `{"folder":`+strconv.Quote(t.TempDir())+`,"days":0,"keep":1}`); status != 204 {
		t.Fatal(status, body)
	}
	record := func() time.Duration {
		start := time.Now()
		h.post(t, "owner", path+"/transactions", `{"operation":"{operation}","kind":"expense","date":"2025-12-31","account_id":"`+banks[0]+`",
			"to_account_id":"","amount":"","refunds":"","parts":[{"category_id":"`+spent[0]+`","amount":"12.50"}]}`)
		return time.Since(start)
	}
	alone, during, booked := record(), time.Duration(0), 0
	start = time.Now()
	if status, body, _ := anna.do("POST", "/api/v1/backups", ""); status != 202 {
		t.Fatal(status, body)
	}
	for {
		_, body, _ := anna.do("GET", "/api/v1/backups", "")
		if body["running"] == false {
			if body["last"] == nil {
				t.Fatal(body)
			}
			size := body["files"].([]any)[0].(map[string]any)["size"].(float64)
			t.Logf("%-28s %4d ms, %.0f MB", "backup", time.Since(start).Milliseconds(), size/1e6)
			break
		}
		during = max(during, record())
		booked++
	}
	t.Logf("%-28s %4d ms alone, at most %d ms beside the backup (%d times)", "record a transaction", alone.Milliseconds(), during.Milliseconds(), booked)
	if during > time.Second {
		t.Errorf("recording beside a backup takes %v, more than a second", during)
	}
}
