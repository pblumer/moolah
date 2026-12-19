package httpserver

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"testing"
	"uuid"

	"github.com/pblumer/moolah/internal/importer"
)

// TestImport goes through the whole process with the API only.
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

func TestRefusedUploads(t *testing.T) {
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
		"PDF":             {[]byte("%PDF-1.7 secret"), nil, 422, "file_format"},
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
