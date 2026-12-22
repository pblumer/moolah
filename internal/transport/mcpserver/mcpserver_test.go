package mcpserver

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/pblumer/moolah/internal/buildinfo"
)

type agents map[[sha256.Size]byte]Agent

func (a agents) Agent(_ context.Context, hash [sha256.Size]byte) (Agent, error) {
	if agent, ok := a[hash]; ok {
		return agent, nil
	}
	return Agent{}, ErrRefused
}

func (a agents) Called(context.Context, Agent, string, string, string) error { return nil }

const token = "a-token-for-the-test"

// withHeader adds a header to every request of the client and notes the
// protocol versions it sends.
type withHeader struct {
	name, value string
	versions    *[]string
}

func (h withHeader) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set(h.name, h.value)
	if v := r.Header.Get("Mcp-Protocol-Version"); v != "" && h.versions != nil {
		*h.versions = append(*h.versions, v)
	}
	return http.DefaultTransport.RoundTrip(r)
}

func connect(t *testing.T, url string, header withHeader) (*mcp.ClientSession, error) {
	t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	return client.Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: url, MaxRetries: -1,
		HTTPClient: &http.Client{Transport: header}}, nil)
}

// TestVersion calls the tool with the client of the SDK.
func TestVersion(t *testing.T) {
	server := httptest.NewServer(New(agents{sha256.Sum256([]byte(token)): {ID: "agent-1"}}, nil))
	defer server.Close()

	var versions []string
	session, err := connect(t, server.URL, withHeader{"Authorization", "Bearer " + token, &versions})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Close() }()
	tools, err := session.ListTools(t.Context(), nil)
	if err != nil || len(tools.Tools) != 1 || tools.Tools[0].Name != "get_version" {
		t.Fatal(tools, err)
	}
	res, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "get_version"})
	if err != nil || res.IsError {
		t.Fatal(res, err)
	}
	content, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var got Version
	if err := json.Unmarshal(content, &got); err != nil || got.Version != buildinfo.Version || got.Program == "" {
		t.Fatal(string(content), err)
	}
	// The version of ADR-0015, without a session.
	if len(versions) == 0 || versions[len(versions)-1] != "2026-07-28" || session.ID() != "" {
		t.Error(versions, session.ID())
	}
}

// TestRefused sends requests that must not reach a tool.
func TestRefused(t *testing.T) {
	for name, handler := range map[string]http.Handler{
		"no agents": New(nil, nil),
		"agents":    New(agents{sha256.Sum256([]byte(token)): {ID: "agent-1"}}, nil),
	} {
		server := httptest.NewServer(handler)
		for _, header := range []withHeader{{"Authorization", "", nil}, {"Authorization", "Bearer ", nil}, {"Authorization", "Bearer other", nil},
			{"Authorization", "Basic " + token, nil}, {"Cookie", "session=" + token, nil}} {
			if session, err := connect(t, server.URL, header); err == nil {
				_ = session.Close()
				if name == "no agents" || header.value != "Bearer "+token {
					t.Errorf("%s: %v connected", name, header)
				}
			}
		}
		server.Close()
	}

	server := httptest.NewServer(New(agents{sha256.Sum256([]byte(token)): {ID: "agent-1"}}, nil))
	defer server.Close()
	call := `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`
	for name, c := range map[string]struct {
		method string
		header map[string]string
		want   int
	}{
		"web page":       {"POST", map[string]string{"Origin": "http://127.0.0.1:7421"}, http.StatusForbidden},
		"same origin":    {"POST", map[string]string{"Sec-Fetch-Site": "same-origin"}, http.StatusForbidden},
		"no token":       {"POST", nil, http.StatusUnauthorized},
		"token in query": {"POST", map[string]string{"X-Query": "1"}, http.StatusUnauthorized},
		"get":            {"GET", map[string]string{"Authorization": "Bearer " + token}, http.StatusMethodNotAllowed},
	} {
		url := server.URL
		if name == "token in query" {
			url += "?token=" + token
		}
		req, err := http.NewRequestWithContext(t.Context(), c.method, url, strings.NewReader(call))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		for k, v := range c.header {
			req.Header.Set(k, v)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		if res.StatusCode != c.want {
			t.Errorf("%s: %d, want %d", name, res.StatusCode, c.want)
		}
		if c.want == http.StatusUnauthorized && !strings.HasPrefix(res.Header.Get("WWW-Authenticate"), "Bearer") {
			t.Errorf("%s: %q", name, res.Header.Get("WWW-Authenticate"))
		}
	}
}

// TestOlderVersions checks that a client which only speaks an older version
// of the protocol gets the same tools, without a session, and only with a
// token (ADR-0015).
func TestOlderVersions(t *testing.T) {
	server := httptest.NewServer(New(agents{sha256.Sum256([]byte(token)): {ID: "agent-1"}}, nil))
	defer server.Close()

	post := func(version, auth, body string) (*http.Response, map[string]any) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), "POST", server.URL, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("Authorization", auth)
		if version != "" {
			req.Header.Set("Mcp-Protocol-Version", version)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		var answer map[string]any
		if res.StatusCode == http.StatusOK {
			if err := json.NewDecoder(res.Body).Decode(&answer); err != nil {
				t.Fatal(err)
			}
		}
		return res, answer
	}

	for _, version := range []string{"2024-11-05", "2025-03-26", "2025-06-18", "2025-11-25"} {
		initialize := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"` + version +
			`","capabilities":{},"clientInfo":{"name":"old","version":"1"}}}`
		if res, _ := post("", "", initialize); res.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s without a token: %d", version, res.StatusCode)
		}
		res, answer := post("", "Bearer "+token, initialize)
		result, _ := answer["result"].(map[string]any)
		if res.StatusCode != http.StatusOK || result["protocolVersion"] != version || res.Header.Get("Mcp-Session-Id") != "" {
			t.Errorf("%s: %d %v %q", version, res.StatusCode, answer, res.Header.Get("Mcp-Session-Id"))
			continue
		}
		res, answer = post(version, "Bearer "+token, `{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`)
		result, _ = answer["result"].(map[string]any)
		tools, _ := result["tools"].([]any)
		if res.StatusCode != http.StatusOK || len(tools) != 1 {
			t.Errorf("%s: tools %d %v", version, res.StatusCode, answer)
		}
	}
}
