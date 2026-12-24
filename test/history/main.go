// Command history stores the data of the program as it is now, so that later
// versions can prove that they still update it (TestEveryEarlierSchema in
// internal/instance). Run "make history" before adding a migration.
//
// It starts the finished executable, records an invented household over the
// API like a browser would, and stores the database without its encryption and
// compressed. Older programs can do less, so each part says from which schema
// on it exists.
package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"uuid"

	"github.com/ncruces/go-sqlite3/driver"
	_ "github.com/ncruces/go-sqlite3/vfs/adiantum"

	"github.com/pblumer/moolah/internal/vault"
)

const (
	passphrase = "synthetic passphrase"
	password   = "synthetic password"
)

func main() {
	log.SetFlags(0)
	binary := flag.String("binary", "", "the executable to run")
	output := flag.String("output", "", "folder for schema-NN.db.gz")
	raw := flag.String("directory", "", "also copy the whole encrypted data directory into this new folder")
	flag.Parse()
	if *binary == "" || *output == "" || flag.NArg() > 0 {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(*binary, *output, *raw); err != nil {
		log.Fatal(err)
	}
}

func run(binary, output, raw string) (err error) {
	work, err := os.MkdirTemp("", "history-*")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(work)) }()
	secret, data := filepath.Join(work, "passphrase"), filepath.Join(work, "data")
	if err := os.WriteFile(secret, []byte(passphrase), 0o600); err != nil {
		return err
	}
	options := []string{"--data-dir", data, "--passphrase-file", secret}
	if out, err := exec.Command(binary, append([]string{"init"}, options...)...).CombinedOutput(); err != nil {
		return fmt.Errorf("init: %w: %s", err, out)
	}
	schema, err := export(data, "")
	if err != nil {
		return err
	}
	if err := record(binary, options, data, schema); err != nil {
		return err
	}
	if raw != "" {
		if err := os.CopyFS(raw, os.DirFS(data)); err != nil {
			return err
		}
	}
	path := filepath.Join(output, fmt.Sprintf("schema-%02d.db.gz", schema))
	if _, err := export(data, path); err != nil {
		return err
	}
	log.Print(path)
	return nil
}

// export writes the database without encryption to a compressed file, unless
// path is empty, and returns its schema.
func export(data, path string) (schema int, err error) {
	keys, err := os.ReadFile(filepath.Join(data, "instance", "keys.json"))
	if err != nil {
		return 0, err
	}
	v, err := vault.Unlock(keys, passphrase)
	if err != nil {
		return 0, err
	}
	key := v.DatabaseKey()
	source := url.URL{Scheme: "file", Opaque: filepath.ToSlash(filepath.Join(data, "instance", "data.db")),
		RawQuery: url.Values{"vfs": {"adiantum"}, "hexkey": {hex.EncodeToString(key[:])}}.Encode()}
	db, err := driver.Open(source.String())
	if err != nil {
		return 0, err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	if err := db.QueryRow("SELECT count(*) FROM schema_migration").Scan(&schema); err != nil || path == "" {
		return schema, err
	}
	plain := filepath.Join(data, "plain.db")
	if _, err := db.Exec("VACUUM INTO ?", "file:"+filepath.ToSlash(plain)+"?vfs=os"); err != nil {
		return 0, err
	}
	content, err := os.ReadFile(plain)
	if err != nil {
		return 0, err
	}
	var out bytes.Buffer
	w, err := gzip.NewWriterLevel(&out, gzip.BestCompression)
	if err != nil {
		return 0, err
	}
	if _, err := w.Write(content); err != nil {
		return 0, err
	}
	if err := w.Close(); err != nil {
		return 0, err
	}
	return schema, os.WriteFile(path, out.Bytes(), 0o644)
}

// record runs the server and fills it.
func record(binary string, options []string, data string, schema int) (err error) {
	cmd := exec.Command(binary, append([]string{"serve", "--port", "0"}, options...)...)
	cmd.Stderr = os.Stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	defer func() {
		stopped := cmd.Process.Signal(os.Interrupt)
		if stopped != nil { // Windows
			stopped = cmd.Process.Kill()
		}
		err = errors.Join(err, stopped, cmd.Wait())
	}()
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		return err
	}
	base := regexp.MustCompile(`http://127\.0\.0\.1:\d+`).FindString(line)
	link, err := os.ReadFile(filepath.Join(data, "setup-link"))
	if err != nil {
		return err
	}
	_, token, _ := strings.Cut(strings.TrimSpace(string(link)), "#setup=")

	// A failed call ends the recording.
	defer func() {
		if failed, ok := recover().(callError); ok {
			err = failed
		}
	}()
	h := &household{person: newPerson(base), schema: schema}
	h.call("POST", "owner", object{"setup_token": token, "login_name": "anna", "password": password, "settings": settings})
	h.furnish()
	return nil
}

type object = map[string]any

var settings = object{"locale": "de", "time_zone": "Europe/Zurich", "currency": "CHF", "fiscal_year_start_month": 1}

type callError struct{ error }

// person is somebody with a browser.
type person struct {
	base   string
	client *http.Client
}

func newPerson(base string) person {
	jar, _ := cookiejar.New(nil) // never fails
	return person{base, &http.Client{Jar: jar, Timeout: time.Minute}}
}

func (p person) request(method, path string, body any, header map[string]string) any {
	content, err := json.Marshal(body)
	if err != nil {
		panic(callError{err})
	}
	r, err := http.NewRequest(method, p.base+path, bytes.NewReader(content))
	if err != nil {
		panic(callError{err})
	}
	r.Header.Set("Content-Type", "application/json")
	for name, value := range header {
		r.Header.Set(name, value)
	}
	res, err := p.client.Do(r)
	if err != nil {
		panic(callError{err})
	}
	defer func() { _ = res.Body.Close() }()
	answer, err := io.ReadAll(res.Body)
	if err != nil || res.StatusCode >= 300 {
		panic(callError{fmt.Errorf("%s %s %s: %d %s", method, path, content, res.StatusCode, answer)})
	}
	var out any
	_ = json.Unmarshal(answer, &out) // some answers are empty
	return out
}

func (p person) call(method, path string, body any) any {
	return p.request(method, "/api/v1/"+path, body, map[string]string{"Origin": p.base})
}

// get follows names and positions into an answer.
func get(v any, path ...any) any {
	for _, step := range path {
		switch step := step.(type) {
		case string:
			m, _ := v.(object)
			v = m[step]
		case int:
			list, _ := v.([]any)
			if step >= len(list) {
				panic(callError{fmt.Errorf("no %v in %v", path, v)})
			}
			v = list[step]
		}
	}
	return v
}

type household struct {
	person
	schema int
	home   string // the private space
}

// post records something in the private space.
func (h *household) post(path string, body object) any {
	return h.in(h.home, path, body)
}

func (h *household) in(space, path string, body object) any {
	if body["operation"] == nil {
		body["operation"] = uuid.New().String()
	}
	return h.call("POST", "spaces/"+space+"/"+path, body)
}

func (h *household) furnish() {
	h.home = get(h.call("GET", "spaces", nil), 0, "id").(string)
	shared := get(h.call("POST", "spaces", object{"kind": "shared", "name": "Family", "currency": "CHF", "fiscal_year_start_month": 1}), "id").(string)
	if h.schema < 6 {
		return
	}

	// Accounts and categories
	account := func(space, name, kind, currency, opening string) string {
		return get(h.in(space, "accounts", object{"name": name, "kind": kind, "currency": currency, "institution": "Test bank",
			"reference": "4242", "opening_balance": opening, "opening_date": "2025-01-01"}), "id").(string)
	}
	bank, card := account(h.home, "Main", "bank", "CHF", "4200.00"), account(h.home, "Card", "card", "CHF", "-250.40")
	savings, purse := account(h.home, "Savings", "bank", "CHF", "12000.00"), account(shared, "Joint purse", "cash", "CHF", "150.00")
	yen := account(h.home, "Yen", "cash", "JPY", "30000")
	old := h.post("accounts", object{"name": "Old", "kind": "cash", "currency": "CHF", "institution": "", "reference": "",
		"opening_balance": "0.00", "opening_date": "2025-01-01"})
	h.call("PUT", "spaces/"+h.home+"/accounts/"+get(old, "id").(string)+"/state", object{"version": get(old, "version"), "closed": true, "confirmed": true})
	categories := h.call("GET", "spaces/"+h.home+"/categories", nil).([]any)
	if len(categories) == 0 {
		h.post("categories/starter", object{"operation": uuid.New().String()})
		categories = h.call("GET", "spaces/"+h.home+"/categories", nil).([]any)
	}
	top := func(kind string, position int) string {
		for _, c := range categories {
			if get(c, "type") == kind && get(c, "parent_id") == nil && get(c, "uncategorized") != true {
				if position == 0 {
					return get(c, "id").(string)
				}
				position--
			}
		}
		panic(callError{errors.New("too few categories")})
	}
	wages, rent, food, fun := top("income", 0), top("expense", 0), top("expense", 1), top("expense", 2)
	h.post("categories", object{"type": "expense", "name": "Market", "parent_id": food})
	if h.schema < 7 {
		return
	}

	// A year, with corrections
	entry := func(kind, day, category, amount, from string) object {
		o := object{"kind": kind, "date": day, "account_id": bank, "to_account_id": "", "amount": "", "refunds": "",
			"parts": []object{{"category_id": category, "amount": amount}}}
		if h.schema >= 11 {
			o["labels"] = object{"note": "", "counterparty": from, "tags": []string{}}
		}
		return o
	}
	between := func(kind, day, amount, to string) object {
		return object{"kind": kind, "date": day, "account_id": bank, "to_account_id": to, "amount": amount, "parts": []object{}, "refunds": ""}
	}
	for month := 1; month <= 12; month++ {
		day := func(d int) string { return fmt.Sprintf("2025-%02d-%02d", month, d) }
		h.post("transactions", entry("income", day(25), wages, "6200.00", "Employer"))
		h.post("transactions", entry("expense", day(1), rent, "1650.00", "Landlord"))
		groceries := entry("expense", day(9), food, fmt.Sprintf("%d.35", 400+7*month), "Grocer")
		groceries["account_id"] = card
		h.post("transactions", groceries)
		h.post("transactions", entry("expense", day(12), fun, "45.00", "Phone company"))
		h.post("transactions", between("transfer", day(26), "500.00", savings))
	}
	h.post("transactions", entry("expense", "2025-12-19", fun, "2900.00", "Bicycle shop")) // unusual
	dinner := h.post("transactions", entry("expense", "2025-12-20", fun, "86.50", "Bistro"))
	id := get(dinner, "id").(string)
	refund := entry("refund", "2025-12-21", fun, "20.00", "Bistro")
	refund["refunds"] = id
	h.post("transactions", refund)
	correction := entry("expense", "2025-12-20", fun, "68.50", "")
	delete(correction, "labels")
	correction["operation"], correction["version"] = uuid.New().String(), get(dinner, "version")
	h.call("PUT", "spaces/"+h.home+"/transactions/"+id, correction)
	wrong := h.post("transactions", entry("expense", "2025-12-22", fun, "9.00", "Mistake"))
	h.post("transactions/"+get(wrong, "id").(string)+"/deletion", object{"version": get(wrong, "version")})
	if h.schema < 8 {
		return
	}

	// Between spaces and currencies
	sent := between("sent", "2025-12-27", "200.00", "")
	sent["other_space_id"], sent["other_account_id"] = shared, purse
	h.post("transactions", sent)
	if h.schema < 9 {
		return
	}
	exchange := between("exchange", "2025-11-03", "100.00", yen)
	exchange["to_amount"] = "17000"
	h.post("transactions", exchange)
	abroad := entry("expense", "2025-11-04", fun, "46.80", "Hotel")
	abroad["original_amount"], abroad["original_currency"] = "50.00", "EUR"
	h.post("transactions", abroad)
	rate := h.post("rates", object{"date": "2025-01-01", "base": "JPY", "quote": "CHF", "value": "0.0058", "source": "Test bank"})
	h.call("PUT", "spaces/"+h.home+"/rates/"+get(rate, "id").(string), object{"operation": uuid.New().String(), "value": "0.0059", "source": "Test bank"})
	if h.schema < 11 {
		return
	}
	h.call("PUT", "appearance", object{"theme": "ledger", "scheme": "dark"})
	h.call("PUT", "spaces/"+h.home+"/transactions/"+id+"/labels", object{"operation": uuid.New().String(), "revision": 1,
		"note": "Dinner with friends", "counterparty": "Bistro", "tags": []string{"friends", "out"}})
	if h.schema < 12 {
		return
	}

	// Imports: one booked, one undone, one draft
	if h.schema >= 14 {
		h.post("rules", object{"enabled": true, "counterparty": "Baker*", "text": "", "min": "", "max": "", "currency": "CHF",
			"account_id": "", "category_id": food, "set_counterparty": "Baker", "tags": []string{"bread"}})
	}
	if h.schema >= 15 {
		h.change(h.home, object{"keep_originals": true})
	}
	if h.schema >= 35 {
		h.change(h.home, object{"keep_months": 12})
	}
	statement := func(rows ...string) any {
		file := base64.StdEncoding.EncodeToString([]byte("Datum;Text;Name;Betrag\n" + strings.Join(rows, "\n")))
		return h.post("imports", object{"account_id": bank, "file": file, "part": 0, "mapping": object{
			"separator": ";", "currency": "CHF", "dates": "ymd", "decimal": ".", "booked": object{"title": "Datum"},
			"amount": object{"title": "Betrag"}, "counterparty": object{"title": "Name"}, "texts": []object{{"title": "Text"}}}})
	}
	book := func(review any) string {
		id := get(review, "id").(string)
		h.post("imports/"+id+"/booking", object{"review": get(review, "review")})
		return id
	}
	three := statement("2025-10-11;Bread;Baker 12;-7.40", "2025-10-12;By phone;Somebody;-31.00", "2025-12-20;Dinner;Bistro;-68.50")
	known := object{"number": 3, "action": "connect", "category_id": "", "transaction_id": id}
	if h.schema >= 13 {
		known["transfer_account_id"] = ""
	}
	book(h.call("PUT", "spaces/"+h.home+"/imports/"+get(three, "id").(string)+"/rows", object{"review": get(three, "review"), "rows": []object{known}}))
	undone := book(statement("2025-10-13;Bread;Baker 7;-5.20"))
	h.post("imports/"+undone+"/undoing", object{})
	statement("2025-10-14;Fruit;Market;-12.00")
	if h.schema < 17 {
		return
	}

	// Budgets
	budget := h.post("budgets", object{"first_month": "2026-01", "copy_of": ""})
	months := func(amount string) []string { return strings.Split(strings.Repeat(amount+" ", 12), " ")[:12] }
	path := "spaces/" + h.home + "/budgets/" + get(budget, "id").(string)
	filled := h.call("PUT", path, object{"version": get(budget, "version"), "lines": []object{
		{"category_id": wages, "amounts": months("6200.00")}, {"category_id": rent, "amounts": months("1650.00")},
		{"category_id": food, "amounts": months("420.00")}, {"movement": "sent", "amounts": months("200.00")}}})
	h.post("budgets/"+get(budget, "id").(string)+"/adoption", object{"version": get(filled, "version")})
	h.post("budgets", object{"first_month": "2026-01", "copy_of": get(budget, "id")})
	if h.schema >= 18 {
		h.post("recurring", object{"state": "confirmed", "counterparty": "Landlord", "category_id": rent, "interval": 1,
			"due": "2025-12-01", "amount": "1650.00", "currency": "CHF", "payments": []string{}})
	}
	if h.schema >= 19 {
		wanted := object{"today": "2026-01-15", "first_month": "2027-01", "accounts": []string{bank, card}, "span": 12,
			"months": []string{}, "left_out": []string{}, "season": []string{}}
		proposed := h.call("POST", "spaces/"+h.home+"/budget-proposal", wanted)
		h.post("budget-proposal/draft", object{"fingerprint": get(proposed, "fingerprint"), "settings": wanted})
	}
	if h.schema >= 20 {
		h.post("transfers", object{"state": "confirmed", "from_id": bank, "to_id": savings, "interval": 1, "due": "2025-12-26",
			"amount": "500.00", "currency": "CHF", "payments": []string{}})
		h.call("PUT", "spaces/"+h.home+"/accounts/"+bank+"/limit", object{"version": 0, "amount": "1000.00"})
	}
	if h.schema >= 21 {
		found := h.call("GET", "spaces/"+h.home+"/unusual?today=2025-12-31", nil)
		h.call("POST", "spaces/"+h.home+"/unusual/fine", object{"today": "2025-12-31", "kind": get(found, "findings", 0, "kind"),
			"subject": get(found, "findings", 0, "subject"), "fine": true})
	}
	if h.schema >= 22 {
		h.post("scenarios", object{"name": "A new car", "changes": []object{{"kind": "once", "category_id": fun, "recurring_id": "",
			"from": "2026-06", "to": "", "amount": "9000", "note": ""}}})
	}
	if h.schema >= 23 {
		h.post("goals", object{"name": "Holiday", "amount": "3000", "currency": "CHF", "due": "2030-08-01", "account_id": "",
			"parts": []object{{"account_id": savings, "amount": "800"}}})
		h.post("goals", object{"name": "Yen", "amount": "90000", "currency": "JPY", "due": "", "account_id": yen, "parts": []object{}})
	}
	if h.schema >= 24 {
		h.post("kept-forecasts", object{"note": "Before the car", "first_month": "2026-01", "complete": []string{}})
	}
	h.helpers(shared, bank, food)
}

// change sets something of a space and keeps the rest.
func (h *household) change(space string, with object) {
	current := h.call("GET", "spaces/"+space, nil).(object)
	body := object{"version": current["version"], "name": current["name"], "currency": current["currency"],
		"fiscal_year_start_month": current["fiscal_year_start_month"]}
	for _, name := range []string{"keep_originals", "keep_months", "model_address", "model_name"} {
		if v, ok := current[name]; ok {
			body[name] = v
		}
	}
	for name, v := range with {
		body[name] = v
	}
	h.call("PUT", "spaces/"+space, body)
}

// helpers are agents, a language model and other people.
func (h *household) helpers(shared, account, category string) {
	if h.schema < 25 {
		return
	}
	agent := h.call("POST", "agents", object{"name": "Helper", "grants": []object{{"space_id": h.home, "level": "book",
		"accounts": []string{account}, "categories": []string{category}, "max": "50.00", "per_day": 5}}})
	tool := func(name string, args object) any {
		args["space_id"] = h.home
		answer := h.request("POST", "/mcp", object{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": object{"name": name, "arguments": args}},
			map[string]string{"Authorization": "Bearer " + get(agent, "token").(string), "Accept": "application/json, text/event-stream",
				"MCP-Protocol-Version": "2025-11-25"})
		result := get(answer, "result", "structuredContent")
		if result == nil {
			panic(callError{fmt.Errorf("%s: %v", name, answer)})
		}
		return result
	}
	expense := func(amount string) object {
		return object{"operation": uuid.New().String(), "kind": "expense", "date": "2025-12-28", "account_id": account,
			"parts": []object{{"category_id": category, "amount": amount}}, "counterparty": "Bakery"}
	}
	if h.schema >= 26 {
		tool("search_transactions", object{"text": "Bistro"})
	}
	if h.schema >= 27 {
		tool("record_transaction", expense("4.20"))
	}
	if h.schema >= 28 {
		for _, amount := range []string{"70.00", "80.00", "90.00"} {
			tool("record_transaction", expense(amount))
		}
		proposals := h.call("GET", "spaces/"+h.home+"/proposals", nil)
		for i, decision := range []string{"approval", "refusal"} {
			one := get(proposals, i)
			h.call("POST", "spaces/"+h.home+"/proposals/"+get(one, "id").(string)+"/"+decision, object{"hash": get(one, "hash")})
		}
	}
	if h.schema >= 29 {
		h.change(h.home, object{"model_address": "http://127.0.0.1:11434", "model_name": "invented"})
	}
	if h.schema >= 31 {
		invited := h.call("POST", "spaces/"+shared+"/invitations", object{"role": "editor"})
		newPerson(h.base).call("POST", "invitation/person", object{"token": get(invited, "token"), "login_name": "bea", "password": password, "settings": settings})
		h.call("POST", "spaces/"+shared+"/invitations", object{"role": "viewer"})
		for _, p := range get(h.call("GET", "people", nil), "people").([]any) {
			if get(p, "login_name") == "bea" {
				h.call("POST", "people/"+get(p, "id").(string)+"/blocking", nil)
			}
		}
	}
	if h.schema >= 32 {
		h.call("PUT", "together", object{"currency": "CHF", "spaces": []string{h.home, shared}})
	}
}
