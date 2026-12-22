package httpserver

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"uuid"

	"github.com/pblumer/moolah/internal/importer"
)

// TestImport goes through the whole process with the API only.
// TestImport runs alone: it reads the log of the whole package.
func TestImport(t *testing.T) {
	h := newHousehold(t)
	path := "/api/v1/spaces/" + h.shared
	file, err := os.ReadFile("../../../testdata/statements/camt-08.xml")
	if err != nil {
		t.Fatal(err)
	}
	account := h.newAccount(t)
	upload := `{"operation":"{operation}","account_id":"` + account + `","file":"` + base64.StdEncoding.EncodeToString(file) + `"}`

	var logged bytes.Buffer
	log.SetOutput(&logged)
	defer log.SetOutput(os.Stderr)

	draft := h.post(t, "reviewer", path+"/imports", upload)
	at := path + "/imports/" + draft["id"].(string)
	if draft["state"] != "draft" || fmt.Sprint(draft["states"], draft["results"]) != "map[new:6] map[book:6]" || draft["account_ending"] != "2957" {
		t.Fatal(draft)
	}
	_, page, _ := h.people["viewer"].do("GET", at+"/rows?state=new&after=3", "")
	rows := page["rows"].([]any)
	row := rows[0].(map[string]any)
	if len(rows) != 3 || page["review"] != draft["review"] || row["counterparty"] != "Buchladen Exemple" ||
		fmt.Sprint(row["amount"], row["original"]) != "map[amount:-47.55 currency:CHF] map[amount:-50.00 currency:EUR]" {
		t.Error(page)
	}
	if _, got, _ := h.people["viewer"].do("GET", at+"/rows?state=faulty", ""); len(got["rows"].([]any)) != 0 {
		t.Error(got)
	}
	if status, _, _ := h.people["viewer"].do("GET", at+"/rows?after=x", ""); status != 400 {
		t.Error("cursor:", status)
	}
	booking := `{"operation":"` + uuid.New().String() + `","review":"` + draft["review"].(string) + `"}`
	if status, got, _ := h.people["reviewer"].do("POST", at+"/booking", booking); status != 403 || code(got) != "role_insufficient" {
		t.Error("a reviewer booked:", status, got)
	}
	for range 2 { // the answer of the first one got lost
		if status, got, _ := h.people["editor"].do("POST", at+"/booking", booking); status != 200 || got["state"] != "booked" || got["line_count"] != 6.0 || got["booked_by"] != "editor" {
			t.Fatal(status, got)
		}
	}
	_, page, _ = h.people["viewer"].do("GET", at+"/rows", "")
	transaction := page["rows"].([]any)[0].(map[string]any)["transaction_id"].(string)

	// The second draft shows which transactions are meant.
	second := h.post(t, "editor", path+"/imports", upload)
	_, page, _ = h.people["viewer"].do("GET", path+"/imports/"+second["id"].(string)+"/rows", "")
	row = page["rows"].([]any)[0].(map[string]any)
	if second["booked_as"] != draft["id"] || row["state"] != "present" || row["match"].(map[string]any)["id"] != transaction {
		t.Error(second, row)
	}

	_, current, _ := h.people["editor"].do("GET", path+"/transactions/"+transaction, "")
	h.post(t, "editor", path+"/transactions/"+transaction+"/deletion", `{"operation":"{operation}","version":"`+current["version"].(string)+`"}`)
	if status, got, _ := h.people["editor"].do("POST", at+"/undoing", `{"operation":"`+uuid.New().String()+`"}`); status != 200 || got["state"] != "undone" {
		t.Error(status, got)
	}
	if strings.Contains(logged.String(), "Buchladen") || logged.Len() > 0 {
		t.Error("log:", logged.String())
	}
}

// TestImportTransfer connects the statements of two accounts.
func TestImportTransfer(t *testing.T) {
	t.Parallel()
	h := newHousehold(t)
	path := "/api/v1/spaces/" + h.shared
	bank, card := h.newAccount(t), h.newAccount(t)
	prepare := func(account, row string) (map[string]any, string) {
		file := base64.StdEncoding.EncodeToString([]byte("Date;Amount;Text;Balance\n" + row + "\n"))
		draft := h.post(t, "reviewer", path+"/imports", `{"operation":"{operation}","account_id":"`+account+`","file":"`+file+`","mapping":{
			"separator":";","currency":"CHF","dates":"ymd","decimal":".","booked":{"title":"Date"},"amount":{"title":"Amount"},
			"texts":[{"title":"Text"}],"balance":{"title":"Balance"}}}`)
		return draft, path + "/imports/" + draft["id"].(string)
	}
	row := func(at string) map[string]any {
		_, page, _ := h.people["viewer"].do("GET", at+"/rows", "")
		return page["rows"].([]any)[0].(map[string]any)
	}
	choose := func(at string, draft map[string]any, choice string) (int, map[string]any) {
		status, got, _ := h.people["reviewer"].do("PUT", at+"/rows", `{"review":"`+draft["review"].(string)+`","rows":[{"number":1,`+choice+`}]}`)
		return status, got
	}
	_, atFirst := prepare(bank, "2026-01-30;-120.50;Card bill;879.50")
	second, atSecond := prepare(card, "2026-02-02;120.50;Payment;0")
	if got := row(atSecond); got["reason"] != "other_draft" || fmt.Sprint(got["counterparts"]) != "[map[account_id:"+bank+" date:2026-01-30]]" {
		t.Error(got)
	}
	if status, got := choose(atSecond, second, `"action":"book","transfer_account_id":"`+card+`"`); status != 422 {
		t.Error("transfer to itself:", status, got)
	}
	_, first, _ := h.people["viewer"].do("GET", atFirst, "")
	status, first := choose(atFirst, first, `"action":"book"`)
	if status != 200 {
		t.Fatal(first)
	}
	h.post(t, "editor", atFirst+"/booking", `{"operation":"{operation}","review":"`+first["review"].(string)+`"}`)
	got := row(atSecond)
	transaction := got["counterparts"].([]any)[0].(map[string]any)["transaction"].(map[string]any)
	if got["reason"] != "other_account" || transaction["kind"] != "expense" {
		t.Fatal(got)
	}
	_, second, _ = h.people["viewer"].do("GET", atSecond, "")
	if status, second = choose(atSecond, second, `"action":"connect","transaction_id":"`+transaction["id"].(string)+`"`); status != 200 {
		t.Fatal(second)
	}
	h.post(t, "editor", atSecond+"/booking", `{"operation":"{operation}","review":"`+second["review"].(string)+`"}`)
	if _, got, _ := h.people["viewer"].do("GET", path+"/transactions/"+transaction["id"].(string), ""); got["kind"] != "transfer" || got["to_account_id"] != card {
		t.Error(got)
	}

	w, r := httptest.NewRecorder(), httptest.NewRequest("GET", atFirst+"/reconciliation", nil)
	r.Host = "127.0.0.1:7420"
	r.AddCookie(h.people["viewer"].cookie)
	h.people["viewer"].handler.ServeHTTP(w, r)
	var periods []any
	if err := json.Unmarshal(w.Body.Bytes(), &periods); err != nil {
		t.Fatal(err, w.Body)
	}
	if want := "map[changed:[] closing:map[bank:879.50 difference:1000.00 ledger:-120.50] from:2026-01-30 left_out:0 " +
		"opening:map[bank:1000.00 difference:1000.00 ledger:0.00] suggested_opening:map[amount:1000.00 date:2026-01-29] to:2026-01-30 unconfirmed:[]]"; len(periods) != 1 || fmt.Sprint(periods[0]) != want {
		t.Errorf("%v", periods)
	}
}

func TestRefusedUploads(t *testing.T) {
	t.Parallel()
	h := newHousehold(t)
	owner, path, account := h.people["owner"], "/api/v1/spaces/"+h.shared+"/imports", h.newAccount(t)
	upload := func(content []byte, change ...func(*http.Request)) (int, map[string]any) {
		status, got, _ := owner.do("POST", path, `{"operation":"`+uuid.New().String()+`","account_id":"`+account+`","file":"`+
			base64.StdEncoding.EncodeToString(content)+`"}`, change...)
		return status, got
	}
	header := func(name, value string) func(*http.Request) {
		return func(r *http.Request) { r.Header.Set(name, value) }
	}
	big := bytes.Repeat([]byte("x"), importer.MaxBytes+20_000)
	for name, c := range map[string]struct {
		content []byte
		change  func(*http.Request)
		status  int
		code    string
	}{
		"other site":      {[]byte("x"), header("Origin", "http://example.com"), 403, "foreign_origin"},
		"form":            {[]byte("x"), header("Content-Type", "multipart/form-data; boundary=x"), 415, "json_required"},
		"file as it is":   {[]byte("x"), header("Content-Type", "application/xml"), 415, "json_required"},
		"signed out":      {[]byte("x"), header("Cookie", ""), 401, "not_signed_in"},
		"too large":       {big, nil, 413, "file_too_large"},
		"PDF":             {[]byte("%PDF-1.7 secret"), nil, 422, "pdf_unreadable"},
		"damaged":         {[]byte(`<Document xmlns="urn:iso:std:iso:20022:tech:xsd:camt.053.001.08"><secret>`), nil, 422, "file_damaged"},
		"unknown version": {[]byte(`<Document xmlns="urn:iso:std:iso:20022:tech:xsd:camt.053.001.13"/>`), nil, 422, "file_version"},
		"no mapping":      {[]byte("a;b"), nil, 422, "mapping_invalid"},
	} {
		change := c.change
		if change == nil {
			change = func(*http.Request) {}
		}
		status, got := upload(c.content, change)
		if status != c.status || code(got) != c.code {
			t.Errorf("%s: %d %v", name, status, got)
		}
		if text, _ := json.Marshal(got); strings.Contains(string(text), "secret") {
			t.Errorf("%s: the answer quotes the file", name)
		}
	}
	// Looking at columns keeps nothing and has the same limits.
	columns := func(content []byte) (int, map[string]any) {
		status, got, _ := owner.do("POST", path+"/columns", `{"file":"`+base64.StdEncoding.EncodeToString(content)+`"}`)
		return status, got
	}
	if status, got := columns([]byte("Date;Text\n2.1.26;<b>x</b>\n")); status != 200 || fmt.Sprint(got) != "map[rows:[map[cells:[Date Text] line:1] map[cells:[2.1.26 <b>x</b>] line:2]] separator:;]" {
		t.Error(status, got)
	}
	if status, got := columns(big); status != 413 || code(got) != "file_too_large" {
		t.Error(status, got)
	}
	if status, got := columns([]byte("<Document>")); status != 422 || code(got) != "file_format" {
		t.Error(status, got)
	}
	// Other routes keep their small limit.
	if status, got, _ := owner.do("POST", "/api/v1/spaces", `{"name":"`+strings.Repeat("x", maxJSONBytes)+`"}`); status != 400 || code(got) != "invalid_request" {
		t.Error(status, got)
	}
}

// TestOriginal checks that a browser can only download the file.
func TestOriginal(t *testing.T) {
	t.Parallel()
	h := newHousehold(t)
	content := "Date;Text;Amount\n2026-01-02;<script>alert(1)</script>;-5.50\n"
	body := strings.NewReplacer("{account}", h.newAccount(t), "{operation}", uuid.New().String(),
		base64.StdEncoding.EncodeToString([]byte("Date;Text;Amount\n2026-01-02;Secret shop;-5.50\n")), base64.StdEncoding.EncodeToString([]byte(content))).Replace(statementFile)
	imports := "/api/v1/spaces/" + h.shared + "/imports"
	draft := h.post(t, "owner", imports, body)
	if draft["original_size"] != float64(len(content)) {
		t.Error(draft["original_size"])
	}
	path := imports + "/" + draft["id"].(string) + "/original"
	r := httptest.NewRequest("GET", path, nil)
	r.Host = "127.0.0.1:7420"
	r.AddCookie(h.people["owner"].cookie)
	w := httptest.NewRecorder()
	h.people["owner"].handler.ServeHTTP(w, r)
	if w.Code != 200 || w.Body.String() != content {
		t.Errorf("%d %q", w.Code, w.Body)
	}
	for name, want := range map[string]string{"Content-Type": "application/octet-stream", "Cache-Control": "no-store",
		"Content-Disposition": `attachment; filename="statement.csv"`} {
		if got := w.Header().Get(name); got != want {
			t.Errorf("%s: %q", name, got)
		}
	}
	if status, got, _ := h.people["owner"].do("POST", path+"/deletion", "{}"); status != 204 {
		t.Error(status, got)
	}
	if status, got, _ := h.people["owner"].do("GET", path, ""); status != 404 || code(got) != "original_not_kept" {
		t.Error(status, got)
	}
}

// TestImportPDF reads the file in another process.
func TestImportPDF(t *testing.T) {
	t.Parallel()
	h := newHousehold(t)
	account := h.newAccount(t)
	imports := "/api/v1/spaces/" + h.shared + "/imports"
	body := func(path string) string {
		file, err := os.ReadFile("../../../testdata/" + path)
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprintf(`{"account_id": %q, "operation": %q, "file": %q}`, account, uuid.New(), base64.StdEncoding.EncodeToString(file))
	}
	draft := h.post(t, "owner", imports, body("statements/cumulus.pdf"))
	_, list, _ := h.people["owner"].do("GET", imports+"/"+draft["id"].(string)+"/rows", "")
	if rows, _ := list["rows"].([]any); draft["format"] != "pdf" || draft["account_ending"] != "1234" || len(rows) != 8 {
		t.Errorf("%v %v, %d rows", draft["format"], draft["account_ending"], len(rows))
	}
	for path, want := range map[string]string{"pdf/browser.pdf": "pdf_layout", "pdf/password.pdf": "pdf_password", "pdf/scan.pdf": "pdf_no_text",
		"pdf/unreadable.pdf": "pdf_unreadable"} {
		if status, got, _ := h.people["owner"].do("POST", imports, body(path)); status != 422 || code(got) != want {
			t.Errorf("%s: %d %v", path, status, got)
		}
	}
}
