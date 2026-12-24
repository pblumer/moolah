package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/pblumer/moolah/internal/privatefile"
	"github.com/pblumer/moolah/internal/privatefile/privatetest"
)

func TestMCPEndpoint(t *testing.T) {
	t.Parallel()
	for address, want := range map[string]string{
		"http://127.0.0.1:7420":         "http://127.0.0.1:7420/mcp",
		"http://127.0.0.1:7420/":        "http://127.0.0.1:7420/mcp",
		"http://localhost:8000":         "http://localhost:8000/mcp",
		"http://[::1]:7420":             "http://[::1]:7420/mcp",
		"":                              "",
		"http://192.168.1.2:7420":       "",
		"http://example.com:7420":       "",
		"https://127.0.0.1:7420":        "",
		"http://127.0.0.1":              "",
		"http://127.0.0.1:7420/api":     "",
		"http://user:pw@127.0.0.1:7420": "",
		"http://127.0.0.1:7420/?a=b":    "",
		"127.0.0.1:7420":                "",
	} {
		got, err := mcpEndpoint(address)
		if got != want || (want == "") != (err != nil) {
			t.Errorf("%q: %q %v, want %q", address, got, err, want)
		}
	}
}

// TestForward stands in for the instance: it checks what arrives and answers
// as /mcp does.
func TestForward(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var versions []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret key" || r.Header.Get("Origin") != "" || r.URL.Path != "/mcp" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		body, _ := io.ReadAll(r.Body)
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		_ = json.Unmarshal(body, &m)
		mu.Lock()
		versions = append(versions, m.Method+"="+r.Header.Get("MCP-Protocol-Version"))
		if r.Header.Get("Mcp-Method") != m.Method {
			t.Errorf("Mcp-Method %q for %s", r.Header.Get("Mcp-Method"), m.Method)
		}
		if m.Method == "tools/call" && r.Header.Get("Mcp-Name") != "list_spaces" {
			t.Errorf("Mcp-Name %q", r.Header.Get("Mcp-Name"))
		}
		mu.Unlock()
		switch {
		case strings.Contains(string(body), "private words"):
			http.Error(w, "not known: private words", http.StatusBadRequest)
		case len(m.ID) == 0:
			w.WriteHeader(http.StatusAccepted)
		case m.Method == "initialize":
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":` + string(m.ID) + `,"result":{"protocolVersion":"2025-11-25"}}`))
		default:
			_, _ = w.Write([]byte("{\n  \"jsonrpc\": \"2.0\", \"id\": " + string(m.ID) + ", \"result\": {}\n}"))
		}
	}))
	t.Cleanup(server.Close)

	dir := t.TempDir()
	keyFile := filepath.Join(dir, "key")
	if err := os.WriteFile(keyFile, []byte("secret key\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	run := func(input string, args ...string) (string, string, error) {
		var out, log bytes.Buffer
		a := app{stdin: strings.NewReader(input), stdout: &out, stderr: &log}
		err := a.run(t.Context(), append([]string{"mcp", "--address", server.URL}, args...))
		return out.String(), log.String(), err
	}

	input := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}
{"jsonrpc":"2.0","method":"notifications/initialized"}

{"jsonrpc":"2.0","id":2,"method":"tools/list"}
`
	// A client of 2026-07-28 names the version in every request.
	newer := `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"list_spaces","_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}}
`
	out, log, err := run(input, "--token-file", keyFile)
	if err != nil || log != "" {
		t.Fatal(err, log)
	}
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], `"id":1`) || lines[1] != `{"jsonrpc":"2.0","id":2,"result":{}}` {
		t.Errorf("answers: %q", out)
	}
	mu.Lock()
	if strings.Join(versions, " ") != "initialize= notifications/initialized=2025-11-25 tools/list=2025-11-25" &&
		strings.Join(versions, " ") != "initialize= tools/list=2025-11-25 notifications/initialized=2025-11-25" {
		t.Errorf("versions: %v", versions)
	}
	mu.Unlock()

	mu.Lock()
	versions = nil
	mu.Unlock()
	if out, _, err := run(newer, "--token-file", keyFile); err != nil || !strings.Contains(out, `"id":3`) {
		t.Fatal(out, err)
	}
	mu.Lock()
	if strings.Join(versions, " ") != "tools/call=2026-07-28" {
		t.Errorf("versions: %v", versions)
	}
	mu.Unlock()

	// A wrong key is answered as an error of each request, and said once
	// for each on stderr.
	wrong := filepath.Join(dir, "wrong")
	if err := os.WriteFile(wrong, []byte("wrong"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, log, err = run(`{"jsonrpc":"2.0","id":"a","method":"tools/list"}`+"\n", "--token-file", wrong)
	if err != nil || !strings.Contains(out, `"id":"a"`) || !strings.Contains(out, `"error"`) || !strings.Contains(log, "refused the key") {
		t.Errorf("wrong key: %q %q %v", out, log, err)
	}

	// The log of the client does not get what a message contains.
	out, log, err = run(`{"jsonrpc":"2.0","id":4,"method":"private words","params":{"text":"private words"}}`+"\n"+`private words`+"\n", "--token-file", keyFile)
	if err != nil || !strings.Contains(out, "400 Bad Request: not known: private words") || strings.Contains(log, "private") || strings.Count(log, "a message of the client: the instance answered 400") != 2 {
		t.Errorf("unknown message: %q %q %v", out, log, err)
	}

	open := filepath.Join(dir, "open")
	if err := os.WriteFile(open, []byte("secret key"), 0o600); err != nil {
		t.Fatal(err)
	}
	privatetest.Share(t, open)
	if _, _, err := run("", "--token-file", open); !errors.Is(err, privatefile.ErrNotPrivate) {
		t.Errorf("a key that others can read: %v", err)
	}
	if _, _, err := run(""); err == nil {
		t.Error("no key, no error")
	}
}
