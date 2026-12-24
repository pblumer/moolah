package httpserver

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	"github.com/pblumer/moolah/internal/agent"
	"github.com/pblumer/moolah/internal/app"
	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/space"
)

// household has one shared space with Anna as owner, and Bea as stranger. Every
// other role joins it as its own person.
type household struct {
	app     *app.App
	people  map[string]*client // by login name
	shared  string             // ID of the shared space
	private string             // ID of Anna's private space
}

func newHousehold(t *testing.T) household {
	t.Helper()
	anna, token, a := newInstance(t)
	if status, body, _ := anna.do("POST", "/api/v1/owner", owner(token)); status != 201 {
		t.Fatal(status, body)
	}
	admin, err := a.Identity().Authenticate(t.Context(), anna.cookie.Value)
	if err != nil {
		t.Fatal(err)
	}
	spaces, err := a.Spaces().List(t.Context(), admin.ID)
	if err != nil || len(spaces) != 1 || spaces[0].Kind != space.Private || spaces[0].Name != "Privat" || spaces[0].Currency != "CHF" {
		t.Fatal(spaces, err)
	}
	shared, err := a.Spaces().Create(t.Context(), admin.ID, space.Shared, space.Details{Name: "Home", Currency: "CHF", FiscalYearStartMonth: 1, KeepOriginals: true})
	if err != nil {
		t.Fatal(err)
	}
	h := household{app: a, people: map[string]*client{"owner": anna}, shared: shared.ID, private: spaces[0].ID}
	for _, name := range []string{"editor", "reviewer", "viewer", "stranger"} {
		role := name
		if name == "stranger" { // an account needs an invitation; they leave again
			role = "viewer"
		}
		c := &client{t: t, handler: anna.handler}
		if status, body, _ := c.do("POST", "/api/v1/invitation/person", newPerson(h.invite(t, "owner", role), name)); status != 201 {
			t.Fatal(status, body)
		}
		h.people[name] = c
	}
	if status, body, _ := h.people["stranger"].do("POST", "/api/v1/spaces/"+h.shared+"/leaving", ""); status != 204 {
		t.Fatal(status, body)
	}
	return h
}

// invite returns the token of a new invitation to the shared space.
func (h household) invite(t *testing.T, by, role string) string {
	t.Helper()
	return h.post(t, by, "/api/v1/spaces/"+h.shared+"/invitations", `{"role":"`+role+`"}`)["token"].(string)
}

func newPerson(token, name string) string {
	return `{"token":"` + token + `","login_name":"` + name + `","password":"` + password + `",
		"settings":{"locale":"en","time_zone":"UTC","currency":"EUR","fiscal_year_start_month":1}}`
}

// member returns the ID of somebody in the shared space by login name.
func (h household) member(t *testing.T, name string) string {
	t.Helper()
	_, body, _ := h.people["owner"].do("GET", "/api/v1/spaces/"+h.shared+"/members", "")
	members, _ := body["members"].([]any)
	for _, m := range members {
		if m := m.(map[string]any); m["login_name"] == name {
			return m["id"].(string)
		}
	}
	t.Fatal(name, "is no member:", body)
	return ""
}

// afterLeaving brings somebody back into the shared space with their role.
func (h household) afterLeaving(t *testing.T, who string) {
	t.Helper()
	by := "owner"
	if who == "owner" {
		by = "editor"
	}
	if status, body, _ := h.people[who].do("POST", "/api/v1/invitation/membership", `{"token":"`+h.invite(t, by, who)+`"}`); status != 200 {
		t.Fatal(status, body)
	}
	if who == "owner" {
		h.setRole(t, "editor", "editor")
	}
}

func (h household) setRole(t *testing.T, name, role string) {
	t.Helper()
	if status, body, _ := h.people["owner"].do("PUT", "/api/v1/spaces/"+h.shared+"/members/"+h.member(t, name), `{"role":"`+role+`"}`); status != 204 {
		t.Fatal(status, body)
	}
}

// spaceCases has one valid request for every route below a space. {account},
// {category}, {transaction}, {rate} and {movement} are new in the shared space,
// {operation} is a new operation ID. {import} is a draft with the {review}, or
// a booked import for the route that undoes it. {counterpart} fits the movement; it is in
// {other}, a space of the person who asks.
var spaceCases = map[string]string{
	"GET /api/v1/spaces/{space}":                                      "",
	"PUT /api/v1/spaces/{space}":                                      `{"version":1,"name":"New name","currency":"EUR","fiscal_year_start_month":7}`,
	"GET /api/v1/spaces/{space}/activity":                             "",
	"GET /api/v1/spaces/{space}/members":                              "",
	"PUT /api/v1/spaces/{space}/members/{member}":                     `{"role":"viewer"}`,
	"POST /api/v1/spaces/{space}/members/{member}/removal":            "",
	"POST /api/v1/spaces/{space}/leaving":                             "",
	"GET /api/v1/spaces/{space}/invitations":                          "",
	"POST /api/v1/spaces/{space}/invitations":                         `{"role":"viewer"}`,
	"POST /api/v1/spaces/{space}/invitations/{invitation}/withdrawal": "",
	"GET /api/v1/spaces/{space}/accounts":                             "",
	"POST /api/v1/spaces/{space}/accounts": `{"operation":"{operation}","kind":"bank","currency":"CHF","name":"Salary",
		"institution":"","reference":"","opening_balance":"0","opening_date":"2026-01-01"}`,
	"PUT /api/v1/spaces/{space}/accounts/{account}":                    `{"version":1,"name":"New","institution":"","reference":""}`,
	"PUT /api/v1/spaces/{space}/accounts/{account}/state":              `{"version":1,"closed":true,"confirmed":false}`,
	"GET /api/v1/spaces/{space}/categories":                            "",
	"POST /api/v1/spaces/{space}/categories":                           `{"operation":"{operation}","type":"expense","name":"Pets","parent_id":""}`,
	"POST /api/v1/spaces/{space}/categories/starter":                   "",
	"GET /api/v1/spaces/{space}/accounts/{account}/transactions":       "",
	"POST /api/v1/spaces/{space}/transactions":                         `{"operation":"{operation}",` + spending,
	"GET /api/v1/spaces/{space}/transactions/{transaction}":            "",
	"PUT /api/v1/spaces/{space}/transactions/{transaction}":            `{"operation":"{operation}","version":"{transaction}",` + spending,
	"POST /api/v1/spaces/{space}/transactions/{transaction}/deletion":  `{"operation":"{operation}","version":"{transaction}"}`,
	"PUT /api/v1/spaces/{space}/transactions/{transaction}/labels":     `{"operation":"{operation}","revision":0,"note":"Note","counterparty":"Shop","tags":["trip"]}`,
	"GET /api/v1/spaces/{space}/labels":                                "",
	"GET /api/v1/spaces/{space}/search":                                "",
	"GET /api/v1/spaces/{space}/rules":                                 "",
	"POST /api/v1/spaces/{space}/rules":                                `{"operation":"{operation}","enabled":true,"counterparty":"Secret","category_id":"{category}"}`,
	"PUT /api/v1/spaces/{space}/rules":                                 `{"ids":{rules}}`,
	"PUT /api/v1/spaces/{space}/rules/{rule}":                          `{"version":1,"enabled":false,"text":"Secret","set_counterparty":"Shop"}`,
	"POST /api/v1/spaces/{space}/rules/{rule}/deletion":                `{"version":1}`,
	"GET /api/v1/spaces/{space}/inbox":                                 "",
	"POST /api/v1/spaces/{space}/inbox":                                `{"operation":"{operation}","transactions":[{"transaction_id":"{unsorted}","version":"{unsorted}","category_id":"{category}"}]}`,
	"POST /api/v1/spaces/{space}/inbox/{transaction}/model":            "",
	"GET /api/v1/spaces/{space}/proposals":                             "",
	"POST /api/v1/spaces/{space}/proposals/{proposal}/approval":        `{"hash":"{hash}"}`,
	"POST /api/v1/spaces/{space}/proposals/{proposal}/refusal":         `{"hash":"{hash}"}`,
	"POST /api/v1/spaces/{space}/imports/{import}/suggestions":         `{"review":"{review}"}`,
	"GET /api/v1/spaces/{space}/months/{month}":                        "",
	"GET /api/v1/spaces/{space}/worth":                                 "",
	"GET /api/v1/spaces/{space}/worth/history":                         "",
	"GET /api/v1/spaces/{space}/rates":                                 "",
	"POST /api/v1/spaces/{space}/rates":                                `{"operation":"{operation}","date":"{day}","base":"EUR","quote":"CHF","value":"0.95","source":"Bank"}`,
	"PUT /api/v1/spaces/{space}/rates/{rate}":                          `{"operation":"{operation}","value":"0.96","source":"Bank"}`,
	"POST /api/v1/spaces/{space}/rates/{rate}/deletion":                `{"operation":"{operation}"}`,
	"GET /api/v1/spaces/{space}/transactions/{transaction}/candidates": "",
	"PUT /api/v1/spaces/{space}/transactions/{transaction}/link": `{"operation":"{operation}","version":"{movement}","confirmed":false,
		"other":{"space_id":"{other}","transaction_id":"{counterpart}","version":"{counterpart}"}}`,
	"POST /api/v1/spaces/{space}/transactions/{transaction}/unlinking": `{"operation":"{operation}","version":"{movement}"}`,
	"GET /api/v1/spaces/{space}/imports":                               "",
	"POST /api/v1/spaces/{space}/imports":                              statementFile,
	"POST /api/v1/spaces/{space}/imports/columns":                      `{"file":"YTtiCg==","separator":""}`,
	"GET /api/v1/spaces/{space}/imports/{import}":                      "",
	"GET /api/v1/spaces/{space}/imports/{import}/rows":                 "",
	"GET /api/v1/spaces/{space}/imports/{import}/reconciliation":       "",
	"PUT /api/v1/spaces/{space}/imports/{import}/rows":                 `{"review":"{review}","rows":[{"number":1,"action":"","category_id":"{category}"}]}`,
	"POST /api/v1/spaces/{space}/imports/{import}/deletion":            `{"review":"{review}"}`,
	"POST /api/v1/spaces/{space}/imports/{import}/booking":             `{"operation":"{operation}","review":"{review}"}`,
	"POST /api/v1/spaces/{space}/imports/{import}/undoing":             `{"operation":"{operation}"}`,
	"GET /api/v1/spaces/{space}/imports/{import}/original":             "",
	"POST /api/v1/spaces/{space}/imports/{import}/original/deletion":   `{}`,
	"POST /api/v1/spaces/{space}/originals/deletion":                   `{}`,
	"GET /api/v1/spaces/{space}/budgets":                               "",
	"POST /api/v1/spaces/{space}/budgets":                              `{"operation":"{operation}","first_month":"{free}","copy_of":"{budget}"}`,
	"POST /api/v1/spaces/{space}/budget-proposal":                      `{"today":"2026-03-15","first_month":"{free}"}`,
	"POST /api/v1/spaces/{space}/budget-proposal/draft":                `{"operation":"{operation}","fingerprint":"{fingerprint}","settings":{proposed}}`,
	"POST /api/v1/spaces/{space}/forecast":                             `{"today":"2026-03-15","first_month":"2026-01","complete":["2026-02"]}`,
	"POST /api/v1/spaces/{space}/balances":                             `{"today":"2026-03-15","first_month":"2026-01"}`,
	"GET /api/v1/spaces/{space}/unusual":                               "",
	"POST /api/v1/spaces/{space}/unusual/fine":                         `{"today":"2026-01-20","kind":"duplicate","subject":"{duplicate}","fine":true}`,
	"GET /api/v1/spaces/{space}/transfers":                             "",
	"POST /api/v1/spaces/{space}/transfers":                            `{"operation":"{operation}",` + saving,
	"PUT /api/v1/spaces/{space}/transfers/{transfer}":                  `{"version":1,` + saving,
	"POST /api/v1/spaces/{space}/transfers/{transfer}/deletion":        `{"version":1}`,
	"PUT /api/v1/spaces/{space}/accounts/{account}/limit":              `{"version":0,"amount":"100"}`,
	"GET /api/v1/spaces/{space}/budgets/{budget}":                      "",
	"PUT /api/v1/spaces/{space}/budgets/{budget}":                      `{"version":2,"lines":[{"category_id":"{category}","amounts":` + amounts + `}]}`,
	"POST /api/v1/spaces/{space}/budgets/{budget}/deletion":            `{"version":2}`,
	"GET /api/v1/spaces/{space}/budgets/{budget}/comparison/{until}":   "",
	"POST /api/v1/spaces/{space}/budgets/{budget}/adoption":            `{"operation":"{operation}","version":2}`,
	"POST /api/v1/spaces/{space}/budgets/{budget}/export":              `{}`,
	"POST /api/v1/spaces/{space}/transactions/export":                  `{"from":"2026-01-01","to":""}`,
	"GET /api/v1/spaces/{space}/recurring":                             "",
	"GET /api/v1/spaces/{space}/reserves":                              "",
	"POST /api/v1/spaces/{space}/recurring":                            `{"operation":"{operation}","payments":["{transaction}"],` + rent,
	"PUT /api/v1/spaces/{space}/recurring/{recurring}":                 `{"version":1,` + rent,
	"POST /api/v1/spaces/{space}/recurring/{recurring}/deletion":       `{"version":1}`,
	"GET /api/v1/spaces/{space}/scenarios":                             "",
	"POST /api/v1/spaces/{space}/scenarios":                            `{"operation":"{operation}",` + bike,
	"PUT /api/v1/spaces/{space}/scenarios/{scenario}":                  `{"version":1,` + bike,
	"POST /api/v1/spaces/{space}/scenarios/{scenario}/deletion":        `{"version":1}`,
	"POST /api/v1/spaces/{space}/scenarios/{scenario}/comparison":      `{"today":"2026-03-15","first_month":"2026-01"}`,
	"GET /api/v1/spaces/{space}/goals":                                 "",
	"POST /api/v1/spaces/{space}/goals":                                `{"operation":"{operation}",` + car,
	"PUT /api/v1/spaces/{space}/goals/{goal}":                          `{"version":1,` + car,
	"POST /api/v1/spaces/{space}/goals/{goal}/deletion":                `{"version":1}`,
	"GET /api/v1/spaces/{space}/trend":                                 "",
	"GET /api/v1/spaces/{space}/kept-forecasts":                        "",
	"POST /api/v1/spaces/{space}/kept-forecasts":                       `{"operation":"{operation}","note":"Secret","first_month":""}`,
	"POST /api/v1/spaces/{space}/kept-forecasts/{kept}/comparison":     `{"complete":[]}`,
	"POST /api/v1/spaces/{space}/kept-forecasts/{kept}/deletion":       `{}`,
	"POST /api/v1/spaces/{space}/scenarios/{scenario}/draft":           `{"operation":"{operation}","today":"{adopted}-15","first_month":"{adopted}"}`,
}

const car = `"name":"Car","amount":"20000","currency":"CHF","due":"2027-06-30","account_id":"","parts":[{"account_id":"{account}","amount":"10"}]}`

const bike = `"name":"Bike","changes":[{"kind":"once","category_id":"{category}","from":"2026-05","amount":"900","note":"Secret"}]}`

// statementFile is a text file with one payment.
var statementFile = `{"operation":"{operation}","account_id":"{account}","file":"` +
	base64.StdEncoding.EncodeToString([]byte("Date;Text;Amount\n2026-01-02;Secret shop;-5.50\n")) + `",
	"mapping":{"separator":";","currency":"CHF","dates":"ymd","decimal":".","booked":{"title":"Date"},"amount":{"title":"Amount"},"texts":[{"title":"Text"}]}}`

const spending = `"kind":"expense","date":"2026-01-02","account_id":"{account}","to_account_id":"","amount":"",
	"parts":[{"category_id":"{category}","amount":"5.5"}],"refunds":""}`

const rent = `"state":"confirmed","counterparty":"Landlord","category_id":"{category}","interval":1,"due":"2026-01-31","amount":"1500","currency":"CHF"}`

const saving = `"state":"confirmed","from_id":"{account}","to_id":"{savings}","interval":1,"due":"2026-01-25","amount":"100","currency":"CHF"}`

const amounts = `["1","2","3","4","5","6","7","8","9","10","11","12.05"]`

// budgetYears makes sure that every budget has its own year.
var budgetYears atomic.Int64

// rateDays makes sure that every rate has its own day.
var rateDays atomic.Int64

// fill replaces the placeholders with new content of the shared space. It
// adds only what the placeholders in need ask for, so that each route is
// checked quickly.
func (h household) fill(t *testing.T, who, need string) func(string) string {
	t.Helper()
	needs := func(names ...string) bool {
		return slices.ContainsFunc(names, func(name string) bool { return strings.Contains(need, name) })
	}
	path := "/api/v1/spaces/" + h.shared
	_, category, _ := h.people["owner"].do("POST", path+"/categories", `{"operation":"`+uuid.New().String()+`","type":"expense","name":"X","parent_id":""}`)
	values := []string{"{account}", h.newAccount(t), "{category}", category["id"].(string), "{month}", "2026-01", "{operation}", uuid.New().String()}
	_, created, _ := h.people["owner"].do("POST", path+"/transactions",
		`{"operation":"`+uuid.New().String()+`",`+strings.NewReplacer(append([]string{"{account}", h.newAccount(t)}, values[2:]...)...).Replace(spending))
	id, ok := created["id"].(string)
	if !ok {
		t.Fatal(created)
	}
	values = append(values, "{transaction}", id)
	if needs("{member}") {
		name := "guest " + uuid.New().String()
		guest := &client{t: t, handler: h.people["owner"].handler}
		if status, body, _ := guest.do("POST", "/api/v1/invitation/person", newPerson(h.invite(t, "owner", "editor"), name)); status != 201 {
			t.Fatal(status, body)
		}
		values = append(values, "{member}", h.member(t, name))
	}
	if needs("{invitation}") {
		h.invite(t, "owner", "viewer")
		_, body, _ := h.people["owner"].do("GET", path+"/invitations", "")
		open := body["invitations"].([]any)
		values = append(values, "{invitation}", open[len(open)-1].(map[string]any)["id"].(string))
	}
	if needs("{rate}", "{day}") {
		day := func() string {
			return time.Date(2000, 1, int(rateDays.Add(1)), 0, 0, 0, 0, time.UTC).Format(time.DateOnly)
		}
		rate := h.post(t, "owner", path+"/rates", `{"operation":"{operation}","date":"`+day()+`","base":"EUR","quote":"CHF","value":"0.9","source":"Bank"}`)
		values = append(values, "{rate}", rate["id"].(string), "{day}", day())
	}
	if needs("{import}", "{review}") {
		draft := h.post(t, "owner", path+"/imports", strings.ReplaceAll(statementFile, "{account}", h.newAccount(t)))
		values = append(values, "{import}", draft["id"].(string), "{review}", draft["review"].(string))
	}
	if needs("{rule}", "{rules}") {
		var rules []map[string]any
		h.list(t, "owner", path+"/rules", `{"operation":"`+uuid.New().String()+`","enabled":true,"text":"x","category_id":"`+category["id"].(string)+`"}`, &rules)
		ids := []string{}
		for _, r := range rules {
			ids = append(ids, r["id"].(string))
		}
		order, err := json.Marshal(ids)
		if err != nil {
			t.Fatal(err)
		}
		values = append(values, "{rule}", ids[0], "{rules}", string(order))
	}
	year := func() string { return fmt.Sprintf("%d-04", 2000+budgetYears.Add(1)) }
	if needs("{budget}", "{until}", "{free}") {
		first := year()
		budget := h.post(t, "owner", path+"/budgets", `{"operation":"{operation}","first_month":"`+first+`"}`)["id"].(string)
		if status, got, _ := h.people["owner"].do("PUT", path+"/budgets/"+budget, `{"version":1,"lines":[{"movement":"sent","amounts":`+amounts+`}]}`); status != 200 {
			t.Fatal(got)
		}
		values = append(values, "{budget}", budget, "{until}", first, "{free}", year())
	}
	if needs("{recurring}") {
		if status, got, _ := h.people["owner"].do("POST", path+"/recurring", strings.NewReplacer(values...).Replace(`{"operation":"`+uuid.New().String()+`",`+rent)); status != 204 {
			t.Fatal(got)
		}
		_, all, _ := h.people["owner"].do("GET", path+"/recurring", "")
		for _, r := range all["confirmed"].([]any) {
			if r := r.(map[string]any); r["category_id"] == category["id"] {
				values = append(values, "{recurring}", r["id"].(string))
			}
		}
	}
	if needs("{savings}", "{transfer}") {
		values = append(values, "{savings}", h.newAccount(t))
		if status, got, _ := h.people["owner"].do("POST", path+"/transfers", strings.NewReplacer(values...).Replace(`{"operation":"`+uuid.New().String()+`",`+saving)); status != 204 {
			t.Fatal(got)
		}
		_, transfers, _ := h.people["owner"].do("GET", path+"/transfers", "")
		for _, one := range transfers["confirmed"].([]any) {
			if one := one.(map[string]any); one["from_id"] == values[1] {
				values = append(values, "{transfer}", one["id"].(string))
			}
		}
	}
	if needs("{scenario}") {
		scenario := h.post(t, "owner", path+"/scenarios", strings.NewReplacer(values...).Replace(`{"operation":"`+uuid.New().String()+`",`+bike))
		values = append(values, "{scenario}", scenario["id"].(string))
	}
	if needs("{goal}") {
		one := h.post(t, "owner", path+"/goals", strings.NewReplacer(values...).Replace(`{"operation":"`+uuid.New().String()+`",`+car))
		values = append(values, "{goal}", one["id"].(string))
	}
	if needs("{kept}") {
		one := h.post(t, "owner", path+"/kept-forecasts", `{"operation":"`+uuid.New().String()+`","note":"Secret"}`)
		values = append(values, "{kept}", one["id"].(string))
	}
	if needs("{adopted}") {
		adopted := year()
		plan := h.post(t, "owner", path+"/budgets", `{"operation":"{operation}","first_month":"`+adopted+`"}`)["id"].(string)
		if status, got, _ := h.people["owner"].do("PUT", path+"/budgets/"+plan, `{"version":1,"lines":[{"movement":"sent","amounts":`+amounts+`}]}`); status != 200 {
			t.Fatal(got)
		}
		if status, got, _ := h.people["owner"].do("POST", path+"/budgets/"+plan+"/adoption", `{"operation":"`+uuid.New().String()+`","version":2}`); status >= 300 {
			t.Fatal(got)
		}
		values = append(values, "{adopted}", adopted)
	}
	if needs("{proposal}") { // an agent proposes an expense
		ctx := t.Context()
		person, err := h.app.Identity().Authenticate(ctx, h.people["owner"].cookie.Value)
		if err != nil {
			t.Fatal(err)
		}
		bot, _, err := h.app.Agents().Create(ctx, person.ID, agent.Input{Name: "Proposer", Grants: []agent.GrantInput{{SpaceID: h.shared, Level: agent.Propose}}})
		if err != nil {
			t.Fatal(err)
		}
		scope, _, err := h.app.Agents().Scope(ctx, bot, h.shared, space.View)
		if err != nil {
			t.Fatal(err)
		}
		p, err := h.app.Ledger().Propose(ctx, scope, uuid.New().String(), ledger.ProposeRecord, ledger.Input{Kind: ledger.Spending, Date: "2026-01-02",
			AccountID: values[1], Parts: []ledger.InputPart{{CategoryID: values[3], Amount: "12.50"}}}, "", "")
		if err != nil {
			t.Fatal(err)
		}
		values = append(values, "{proposal}", p.ID, "{hash}", p.Hash)
	}
	if needs("{duplicate}") { // the same expense twice, from the same account
		twice := strings.NewReplacer(append([]string{"{account}", h.newAccount(t)}, values[2:]...)...).Replace(spending)
		for range 2 {
			h.post(t, "owner", path+"/transactions", `{"operation":"`+uuid.New().String()+`",`+twice)
		}
		_, unusual, _ := h.people["owner"].do("GET", path+"/unusual?today=2026-01-20", "")
		for _, one := range unusual["findings"].([]any) {
			if one := one.(map[string]any); one["kind"] == "duplicate" {
				values = append(values, "{duplicate}", one["subject"].(string))
			}
		}
	}
	if needs("{other}", "{movement}", "{counterpart}") {
		other := h.ownSpace(t, who)
		values = append(values, "{other}", other,
			"{movement}", h.movement(t, "owner", h.shared, "sent"), "{counterpart}", h.movement(t, who, other, "received"))
	}
	if needs("{proposed}", "{fingerprint}") { // last, because anything new changes the proposal
		proposed := `{"today":"2026-03-15","first_month":"` + year() + `","accounts":["` + created["account_id"].(string) + `"],"months":["2026-01"]}`
		fingerprint := h.post(t, "owner", path+"/budget-proposal", proposed)["fingerprint"].(string)
		values = append(values, "{proposed}", proposed, "{fingerprint}", fingerprint)
	}
	return strings.NewReplacer(values...).Replace
}

// list posts a command whose answer is a list.
func (h household) list(t *testing.T, who, path, body string, to any) {
	t.Helper()
	r := httptest.NewRequest("POST", path, strings.NewReader(body))
	r.Host = "127.0.0.1:7420"
	r.Header.Set("Origin", origin)
	r.Header.Set("Content-Type", "application/json")
	r.AddCookie(h.people[who].cookie)
	w := httptest.NewRecorder()
	h.people[who].handler.ServeHTTP(w, r)
	if err := json.Unmarshal(w.Body.Bytes(), to); err != nil || w.Code != http.StatusCreated {
		t.Fatal(w.Code, w.Body, err)
	}
}

// newAccount adds an empty account to the shared space.
func (h household) newAccount(t *testing.T) string {
	t.Helper()
	_, got, _ := h.people["owner"].do("POST", "/api/v1/spaces/"+h.shared+"/accounts", `{"operation":"`+uuid.New().String()+`",
		"kind":"cash","currency":"CHF","name":"Purse","institution":"","reference":"","opening_balance":"0","opening_date":"2026-01-01"}`)
	id, ok := got["id"].(string)
	if !ok {
		t.Fatal(got)
	}
	return id
}

// TestSpaceRoutes checks every route below a space for every role. A new
// route fails here until it has a case.
func TestSpaceRoutes(t *testing.T) {
	t.Parallel()
	routes := newAPI(Config{App: newApp(t)}, localDoor(7420), nil).spaceRoutes
	for pattern := range spaceCases {
		if _, ok := routes[pattern]; !ok {
			t.Errorf("%s no longer exists", pattern)
		}
	}
	// Each request adds accounts, which slows down the following ones. So the
	// routes are spread over several households.
	const households = 8
	names := slices.Sorted(maps.Keys(routes))
	for first := range households {
		t.Run(fmt.Sprint("household ", first), func(t *testing.T) {
			t.Parallel()
			h := newHousehold(t)
			for i := first; i < len(names); i += households {
				h.checkRoute(t, names[i], routes[names[i]])
			}
		})
	}
}

func (h household) checkRoute(t *testing.T, pattern string, needs space.Capability) {
	t.Helper()
	mayUse := map[space.Capability][]string{
		space.View:    {"viewer", "reviewer", "editor", "owner"},
		space.Prepare: {"reviewer", "editor", "owner"},
		space.Post:    {"editor", "owner"},
		space.Manage:  {"owner"},
	}
	body, ok := spaceCases[pattern]
	if !ok {
		t.Errorf("%s has no case", pattern)
		return
	}
	if mayUse[needs] == nil {
		t.Errorf("%s: unknown capability %d", pattern, needs)
	}
	method, path, _ := strings.Cut(pattern, " ")
	switch path[strings.LastIndex(path, "/"):] {
	case "/candidates", "/link", "/unlinking":
		path = strings.Replace(path, "{transaction}", "{movement}", 1)
	case "/model": // only for a transaction in the inbox
		path = strings.Replace(path, "{transaction}", "{unsorted}", 1)
	}
	request := func(who, id string) (int, map[string]any) {
		need := path + body
		if strings.Contains(path+body, "{unsorted}") {
			need += "{import}"
		}
		fill := h.fill(t, who, need)
		if strings.HasSuffix(path, "/undoing") {
			h.post(t, "owner", "/api/v1/spaces/"+h.shared+"/imports/"+fill("{import}")+"/booking", fill(`{"operation":"{operation}","review":"{review}"}`))
			fill = strings.NewReplacer("{import}", fill("{import}"), "{operation}", uuid.New().String()).Replace
		}
		if strings.Contains(path+body, "{unsorted}") {
			at := "/api/v1/spaces/" + h.shared + "/imports/" + fill("{import}")
			h.post(t, "owner", at+"/booking", fill(`{"operation":"{operation}","review":"{review}"}`))
			_, page, _ := h.people["owner"].do("GET", at+"/rows", "")
			fill = strings.NewReplacer("{unsorted}", page["rows"].([]any)[0].(map[string]any)["transaction_id"].(string),
				"{category}", fill("{category}"), "{operation}", uuid.New().String()).Replace
		}
		status, got, _ := h.people[who].do(method, fill(strings.Replace(path, "{space}", id, 1)), fill(body))
		return status, got
	}

	// The owner comes last, because the request may change something.
	leaving := strings.HasSuffix(path, "/leaving")
	for _, who := range []string{"viewer", "reviewer", "editor", "owner"} {
		if leaving && who == "owner" {
			if status, got := request(who, h.shared); status != 409 || code(got) != "last_owner" {
				t.Errorf("the last owner left: %d %v", status, got)
			}
			h.setRole(t, "editor", "owner")
		}
		status, got := request(who, h.shared)
		if leaving {
			h.afterLeaving(t, who)
		}
		if slices.Contains(mayUse[needs], who) {
			if status >= 300 {
				t.Errorf("%s as %s: %d %v", pattern, who, status, got)
			}
		} else if status != 403 || code(got) != "role_insufficient" {
			t.Errorf("%s as %s: %d %v", pattern, who, status, got)
		}
	}

	// Strangers get the same answer for existing and invented spaces.
	missing, want := request("stranger", "00000000-0000-7000-8000-000000000000")
	if missing != 404 || code(want) != "space_not_found" {
		t.Errorf("%s for an unknown space: %d %v", pattern, missing, want)
	}
	for _, who := range []string{"stranger", "editor", "reviewer", "viewer"} {
		if status, got := request(who, h.private); status != missing || !reflect.DeepEqual(got, want) {
			t.Errorf("%s reveals a private space to %s: %d %v", pattern, who, status, got)
		}
	}
	if status, got := request("stranger", h.shared); status != missing || !reflect.DeepEqual(got, want) {
		t.Errorf("%s reveals a shared space: %d %v", pattern, status, got)
	}
	// The owner of both spaces cannot reach content through the wrong one.
	for name, want := range map[string]string{"{account}": "account_not_found", "{transaction}": "transaction_not_found", "{movement}": "transaction_not_found",
		"{rate}": "rate_not_found", "{import}": "import_not_found", "{rule}": "rule_not_found", "{budget}": "budget_not_found", "{recurring}": "recurring_not_found",
		"{transfer}": "transfer_not_found", "{scenario}": "scenario_not_found", "{goal}": "goal_not_found",
		"{kept}": "kept_forecast_not_found", "{proposal}": "proposal_not_found",
		"{member}": "member_not_found", "{invitation}": "invitation_invalid"} {
		if !strings.Contains(path, name) && (name != "{account}" || !strings.HasSuffix(path, "/transactions") && pattern != "POST /api/v1/spaces/{space}/imports") {
			continue
		}
		if status, got := request("owner", h.private); status != 404 || code(got) != want {
			t.Errorf("%s mixes spaces: %d %v", pattern, status, got)
		}
	}
	signedOut := &client{t: t, handler: h.people["owner"].handler}
	if status, _, _ := signedOut.do(method, strings.Replace(path, "{space}", h.shared, 1), body); status != 401 {
		t.Errorf("%s signed out: %d", pattern, status)
	}
}

// Routes outside of spaces have no automatic check, so each needs a review
// that it returns nothing about other people.
func TestReviewedRoutes(t *testing.T) {
	t.Parallel()
	want := []string{"POST /api/v1/invitation/membership", "GET /api/v1/settings", "PUT /api/v1/settings", "PUT /api/v1/appearance",
		"PUT /api/v1/password", "GET /api/v1/sessions", "POST /api/v1/sessions/{session}/ending", "GET /api/v1/activity", "PUT /api/v1/defaults", "GET /api/v1/people",
		"POST /api/v1/people/{person}/blocking", "POST /api/v1/people/{person}/unblocking", "POST /api/v1/people/{person}/administration",
		"GET /api/v1/backups", "PUT /api/v1/backups", "POST /api/v1/backups",
		"GET /api/v1/together/{month}", "PUT /api/v1/together",
		"GET /api/v1/spaces", "POST /api/v1/spaces",
		"GET /api/v1/agents", "POST /api/v1/agents", "PUT /api/v1/agents/{agent}", "POST /api/v1/agents/{agent}/renewal",
		"POST /api/v1/agents/{agent}/revocation", "DELETE /api/v1/session", "DELETE /api/v1/sessions", "/api/"}
	if got := newAPI(Config{App: newApp(t)}, localDoor(7420), nil).privateRoutes; !slices.Equal(got, want) {
		t.Errorf("got %v", got)
	}
}

func TestSpaces(t *testing.T) {
	t.Parallel()
	h := newHousehold(t)
	names := func(who string) (out []string) {
		r := httptest.NewRequest("GET", "/api/v1/spaces", nil)
		r.Host = "127.0.0.1:7420"
		r.AddCookie(h.people[who].cookie)
		w := httptest.NewRecorder()
		h.people[who].handler.ServeHTTP(w, r)
		var list []space.Space
		if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
			t.Fatal(err, w.Body)
		}
		for _, s := range list {
			out = append(out, s.Name+" "+string(s.Role))
		}
		return out
	}
	for who, want := range map[string][]string{
		"owner":    {"Privat owner", "Home owner"},
		"viewer":   {"Home viewer", "Personal owner"},
		"stranger": {"Personal owner"},
	} {
		if got := names(who); !slices.Equal(got, want) {
			t.Errorf("%s sees %v, want %v", who, got, want)
		}
	}

	anna := h.people["owner"]
	for body, want := range map[string]string{
		`{"kind":"shared","name":" ","currency":"CHF","fiscal_year_start_month":1}`:                               "space_invalid",
		`{"kind":"shared","name":"` + strings.Repeat("x", 65) + `","currency":"CHF","fiscal_year_start_month":1}`: "space_invalid",
		`{"kind":"public","name":"X","currency":"CHF","fiscal_year_start_month":1}`:                               "space_invalid",
		`{"kind":"shared","name":"X","currency":"XXX","fiscal_year_start_month":1}`:                               "space_invalid",
		`{"kind":"shared","name":"X","currency":"CHF","fiscal_year_start_month":13}`:                              "space_invalid",
		`{"kind":"shared","name":"X","currency":"CHF","fiscal_year_start_month":1,"role":"owner"}`:                "invalid_request",
	} {
		if _, got, _ := anna.do("POST", "/api/v1/spaces", body); code(got) != want {
			t.Errorf("%.80s: %v", body, got)
		}
	}
	status, created, _ := anna.do("POST", "/api/v1/spaces", `{"kind":"shared","name":" Club ","currency":"USD","fiscal_year_start_month":4}`)
	if status != http.StatusCreated || created["name"] != "Club" || created["role"] != "owner" {
		t.Fatal(status, created)
	}
	path := "/api/v1/spaces/" + created["id"].(string)
	change := `{"version":1,"name":"Choir","currency":"EUR","fiscal_year_start_month":1}`
	if status, got, _ := anna.do("PUT", path, change); status != 200 || got["name"] != "Choir" || got["version"] != 2.0 {
		t.Fatal(status, got)
	}
	if status, got, _ := anna.do("PUT", path, change); status != 409 || code(got) != "changed_meanwhile" {
		t.Fatal(status, got)
	}
}

// TestDescription keeps docs/api/openapi.json in step with the routes.
func TestDescription(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile("../../../docs/api/openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	var described []string
	for path, item := range doc["paths"].(map[string]any) {
		for method := range item.(map[string]any) {
			if method != "parameters" {
				described = append(described, strings.ToUpper(method)+" "+path)
			}
		}
	}
	a := newAPI(Config{App: newApp(t)}, localDoor(7420), nil)
	routes := slices.Concat(a.publicRoutes, a.privateRoutes)
	for pattern := range a.spaceRoutes {
		routes = append(routes, pattern)
	}
	routes = slices.DeleteFunc(routes, func(r string) bool { return r == "/api/" })
	slices.Sort(described)
	slices.Sort(routes)
	if !slices.Equal(described, routes) {
		t.Errorf("described %v\nregistered %v", described, routes)
	}

	var check func(v any)
	check = func(v any) {
		switch v := v.(type) {
		case map[string]any:
			if ref, ok := v["$ref"].(string); ok {
				var at any = doc
				for part := range strings.SplitSeq(strings.TrimPrefix(ref, "#/"), "/") {
					at, _ = at.(map[string]any)[part]
				}
				if at == nil {
					t.Errorf("%s does not exist", ref)
				}
			}
			for _, child := range v {
				check(child)
			}
		case []any:
			for _, child := range v {
				check(child)
			}
		}
	}
	check(doc)
}
