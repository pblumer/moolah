package smoke

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/ncruces/go-sqlite3/driver"
	_ "github.com/ncruces/go-sqlite3/vfs/adiantum"

	"github.com/pblumer/moolah/internal/vault"
	"github.com/pblumer/moolah/test/household"
)

// mark is in every text that this test makes up itself.
const mark = "Quittenbrot"

// output collects what the program writes for whoever started it.
type output struct {
	mu   sync.Mutex
	text bytes.Buffer
}

func (o *output) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.text.Write(p)
}

func (o *output) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.text.String()
}

// secrets are texts that must never be in the output.
type secrets map[string]bool

// add takes every text of a JSON value.
func (s secrets) add(v any) {
	switch v := v.(type) {
	case string:
		// Words such as "bank" say nothing; short amounts could be part of a time.
		if utf8.RuneCountInString(v) >= 4 && !slices.Contains(words, v) {
			s[v] = true
		}
	case []any:
		for _, one := range v {
			s.add(one)
		}
	case map[string]any:
		for _, one := range v {
			s.add(one)
		}
	}
}

// words are values of the API that the program may also write itself.
var words = []string{"refused", "running"}

func (s secrets) check(t *testing.T, what, out string) {
	t.Helper()
	folded := strings.ToLower(out)
	for secret := range s {
		if strings.Contains(folded, strings.ToLower(secret)) {
			t.Errorf("%s: %q is in the output", what, secret)
		}
	}
	if t.Failed() {
		t.Log(out)
	}
}

// variants returns a request body with one value after the other replaced by
// texts that do not belong there.
func variants(body []byte) []string {
	var tree any
	if json.Unmarshal(body, &tree) != nil {
		return nil
	}
	var out []string
	var visit func(v any, set func(any))
	visit = func(v any, set func(any)) {
		replace := func(with ...any) {
			for _, w := range with {
				set(w)
				if text, err := json.Marshal(tree); err == nil {
					out = append(out, string(text))
				}
			}
			set(v)
		}
		switch v := v.(type) {
		case map[string]any:
			for _, name := range slices.Sorted(maps.Keys(v)) {
				visit(v[name], func(to any) { v[name] = to })
			}
			replace(mark)
		case []any:
			for i := range v {
				visit(v[i], func(to any) { v[i] = to })
			}
			replace(mark, []any{mark})
		case string:
			replace(mark, v+mark, mark+"\x00\"'\n%s", nil)
		default:
			replace(mark, -1, 1e30)
		}
	}
	visit(tree, func(to any) { tree = to })
	text := string(body)
	return append(out, text[:len(text)/2]+mark, text+mark, `{"`+mark+`":1}`)
}

var (
	id    = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)
	param = regexp.MustCompile(`\{\w+\}`)
)

// reads returns the addresses of all routes that change nothing, for records
// that the calls name.
func reads(t *testing.T, calls []household.Call) []string {
	t.Helper()
	content, err := os.ReadFile("../../docs/api/openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	var api struct {
		Paths map[string]struct {
			Get *struct{ Parameters []struct{ Name string } }
		}
	}
	if err := json.Unmarshal(content, &api); err != nil {
		t.Fatal(err)
	}
	// Which record a parameter means is seen from what is before it.
	known := map[string]string{"together/": "2025-12", "months/": "2025-12", "comparison/": "2026-03"}
	for _, c := range calls {
		for _, at := range id.FindAllStringIndex(c.Path, -1) {
			parts := strings.Split(c.Path[:at[0]], "/")
			if kind := parts[len(parts)-2] + "/"; known[kind] == "" {
				known[kind] = c.Path[at[0]:at[1]]
			}
		}
	}
	var out []string
	for path, routes := range api.Paths {
		get := routes.Get
		if get == nil {
			continue
		}
		full, before := "", path
		for at := param.FindStringIndex(before); at != nil; at = param.FindStringIndex(before) {
			parts := strings.Split(before[:at[0]], "/")
			value := known[parts[len(parts)-2]+"/"]
			if value == "" {
				t.Errorf("%s: nothing known for %s", path, before[at[0]:at[1]])
			}
			full, before = full+before[:at[0]]+value, before[at[1]:]
		}
		full += before
		out = append(out, full, full+"?today=2025-12-31", full+"?text="+mark, full+"?"+mark+"=1",
			strings.Replace(full, known["spaces/"], mark, 1), full[:strings.LastIndex(full, "/")+1]+mark)
		for _, p := range get.Parameters {
			if p.Name != "" {
				out = append(out, full+"?"+p.Name+"="+mark, full+"?today=2025-12-31&"+p.Name+"="+url.QueryEscape(mark+"\x00'\"%"))
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// TestOutput uses the program for everything it can do, and more often in ways
// that it refuses. What people entered, amounts and secrets stay out of its
// output, which often ends in the log of the system.
func TestOutput(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	file := func(name, content string) string {
		path := filepath.Join(root, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	const passphrase = "passphrase with " + mark
	private := secrets{mark: true}
	data := []string{"--data-dir", filepath.Join(root, "data"), "--passphrase-file", file("passphrase", passphrase)}

	// Here somebody without a terminal gets the recovery key, and nothing else.
	created := must(t, append([]string{"init"}, data...)...)
	key := regexp.MustCompile(`AGE-SECRET-KEY-\S+`).FindString(created)
	private.check(t, "init", created)
	private.add(key)

	serve := func(args ...string) (*output, string, func()) {
		t.Helper()
		var out output
		cmd := command(t, append(append([]string{"serve", "--port", "0"}, data...), args...)...)
		cmd.Stdout, cmd.Stderr = &out, &out
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cmd.Process.Kill() })
		for range 300 {
			if base := regexp.MustCompile(`http://127\.0\.0\.1:\d+`).FindString(out.String()); base != "" && strings.HasSuffix(out.String(), "\n") {
				return &out, base, func() { stop(t, cmd) }
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatalf("no address in %q", out.String())
		return nil, "", nil
	}
	out, base, end := serve()
	link, err := os.ReadFile(filepath.Join(root, "data", "setup-link"))
	if err != nil {
		t.Fatal(err)
	}
	_, token, _ := strings.Cut(strings.TrimSpace(string(link)), "#setup=")

	var calls []household.Call
	if err := household.Record(base, token, 1<<30, func(c household.Call) { calls = append(calls, c) }); err != nil {
		t.Fatal(err)
	}
	var agent string
	for _, c := range calls {
		for _, content := range [][]byte{c.Body, c.Answer} {
			var v any
			if json.Unmarshal(content, &v) == nil {
				private.add(v)
			}
		}
		if token, ok := strings.CutPrefix(c.Header["Authorization"], "Bearer "); ok {
			agent = token
		}
		for name, value := range c.Header {
			if name == "Authorization" {
				private.add(value)
			}
		}
	}
	if agent == "" || len(private) < 200 {
		t.Fatalf("too little was recorded: %d texts", len(private))
	}
	private.check(t, "main tasks", out.String())

	// One call of each kind, with everything wrong in turn.
	anna, origin := calls[0].Client, map[string]string{"Origin": base}
	ask := func(c household.Call, path, body string) int {
		t.Helper()
		r, err := http.NewRequest(c.Method, base+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Content-Type", "application/json")
		for name, value := range c.Header {
			r.Header.Set(name, value)
		}
		res, err := c.Client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		_, err = io.Copy(io.Discard, res.Body)
		if err := errors.Join(err, res.Body.Close()); err != nil {
			t.Fatal(err)
		}
		return res.StatusCode
	}
	asked := 0
	all := func(want func(status int, what string)) {
		done := map[string]bool{}
		for _, c := range calls {
			kind := c.Method + " " + id.ReplaceAllString(c.Path, "ID")
			if c.Path == "/mcp" {
				kind += regexp.MustCompile(`"name":"\w+"`).FindString(string(c.Body))
			}
			if done[kind] {
				continue
			}
			done[kind] = true
			for _, body := range append(variants(c.Body), string(c.Body)) {
				want(ask(c, c.Path, body), kind+" "+body)
				asked++
			}
			for _, one := range id.FindAllString(c.Path, -1) {
				path := strings.Replace(c.Path, one, mark, 1)
				want(ask(c, path, string(c.Body)), c.Method+" "+path)
				asked++
			}
		}
		for _, path := range reads(t, calls) {
			want(ask(household.Call{Client: anna, Method: "GET"}, path, ""), "GET "+path)
			asked++
		}
	}
	all(func(status int, what string) {
		if status >= 500 {
			t.Errorf("%s: %d", what, status)
		}
	})
	stranger := household.Call{Client: new(http.Client), Method: "POST", Header: origin}
	for path, body := range map[string]string{
		"/api/v1/session":    `{"login_name":"` + mark + `","password":"wrong ` + mark + `"}`,
		"/api/v1/unlock":     `{"passphrase":"wrong ` + mark + `"}`,
		"/api/v1/invitation": `{"token":"` + mark + `"}`,
	} {
		if status := ask(stranger, path, body); status < 401 || status >= 500 { // 400 would mean that nobody looked at it
			t.Errorf("%s: %d", path, status)
		}
	}
	t.Logf("%d requests, %d texts", asked, len(private))
	private.check(t, "refused requests", out.String())

	// A backup that fails is written down with the reason.
	folder := filepath.Join(root, "backups")
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	plan, err := json.Marshal(map[string]any{"folder": folder, "days": 0, "keep": 3})
	if err != nil {
		t.Fatal(err)
	}
	if status := ask(household.Call{Client: anna, Method: "PUT", Header: origin}, "/api/v1/backups", string(plan)); status >= 300 {
		t.Fatalf("plan for backups: %d", status)
	}
	if err := os.Remove(folder); err != nil {
		t.Fatal(err)
	}
	if status := ask(household.Call{Client: anna, Method: "POST", Header: origin}, "/api/v1/backups", ""); status >= 300 {
		t.Fatalf("backup: %d", status)
	}
	for range 100 {
		if strings.Contains(out.String(), "backup: ") {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !strings.Contains(out.String(), "backup: ") {
		t.Error("the failed backup is not in the output")
	}
	private.check(t, "backup", out.String())

	// The connection of an agent.
	cmd := command(t, "mcp", "--address", base, "--token-file", file("agent", agent))
	cmd.Stdin = strings.NewReader(mark + "\n" + `{"jsonrpc":"2.0","id":1,"method":"` + mark + `"}` + "\n" + `{"jsonrpc":"2.0","id":2,"method":"tools/list"}` + "\n")
	var log bytes.Buffer
	cmd.Stderr = &log // its standard output is the answer to the agent
	_ = cmd.Run()
	private.check(t, "mcp", log.String())
	log.Reset()
	cmd = command(t, "mcp", "--address", base, "--token-file", file("wrong agent", mark))
	cmd.Stdin, cmd.Stderr = strings.NewReader(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`+"\n"), &log
	_ = cmd.Run()
	private.check(t, "mcp with a wrong key", log.String())

	// Something in the data is broken, so that requests end with an error that
	// the program did not expect. It writes these down.
	breakData(t, filepath.Join(root, "data"), passphrase)
	failed := 0
	all(func(status int, _ string) {
		if status == http.StatusInternalServerError {
			failed++
		}
	})
	if n := strings.Count(out.String(), "internal error"); failed == 0 || n < failed {
		t.Errorf("%d of %d errors are in the output:\n%s", n, failed, out)
	}
	private.check(t, "internal errors", out.String())
	end()
	private.check(t, "end", out.String())

	// The other commands, with the broken data and with wrong secrets.
	backup, wrong := filepath.Join(root, "a.backup"), file("wrong", "another "+mark)
	restored := filepath.Join(root, "restored")
	statement := file("statement", "Datum;Text;Betrag\n2025-12-28;"+mark+";-1234.55\n")
	private.add("1234.55")
	for _, args := range [][]string{
		append([]string{"check"}, data...),
		append([]string{"backup", "--output", backup}, data...),
		{"restore", "--input", backup, "--data-dir", restored, "--passphrase-file", wrong},
		{"restore", "--input", backup, "--data-dir", restored, "--recovery-key-file", file("recovery", key), "--new-passphrase-file", wrong},
		{"restore", "--input", statement, "--data-dir", filepath.Join(root, "none"), "--passphrase-file", wrong},
		append([]string{"compare", "--other", restored}, data...),
		append([]string{"password", "--login", "anna", "--new-password-file", file("password", "new password "+mark)}, data...),
		append([]string{"passphrase", "--new-passphrase-file", wrong}, data...),
		append([]string{"serve", "--port", "0"}, data...), // with the former passphrase
		{"structure", "--input", statement},
	} {
		private := private
		if args[0] == "structure" { // titles such as "Text" are what it is for
			private = secrets{mark: true, "1234": true, key: true}
		}
		out, _ := finish(t, args...)
		if out == "" {
			t.Errorf("%s says nothing", args[0])
		}
		t.Logf("%s: %s", args[0], out)
		private.check(t, args[0], out)
	}
}

// breakData takes away a table while the program runs.
func breakData(t *testing.T, data, passphrase string) {
	t.Helper()
	keys, err := os.ReadFile(filepath.Join(data, "instance", "keys.json"))
	if err != nil {
		t.Fatal(err)
	}
	v, err := vault.Unlock(keys, passphrase)
	if err != nil {
		t.Fatal(err)
	}
	key := v.DatabaseKey()
	source := url.URL{Scheme: "file", Opaque: filepath.ToSlash(filepath.Join(data, "instance", "data.db")), RawQuery: url.Values{"vfs": {"adiantum"}, "hexkey": {hex.EncodeToString(key[:])}}.Encode()}
	db, err := driver.Open(source.String())
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec("PRAGMA busy_timeout=10000; ALTER TABLE posting RENAME TO " + mark)
	if err := errors.Join(err, db.Close()); err != nil {
		t.Fatal(err)
	}
}
