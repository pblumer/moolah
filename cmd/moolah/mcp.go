package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/pblumer/moolah/internal/branding"
)

// The command "mcp" lets an MCP client that starts programs, such as Claude
// Desktop or Claude Code, reach a running instance (ADR-0015, M5.6). It reads
// messages from stdin, one per line, sends each to /mcp of the instance with
// the token of the agent, and writes the answers to stdout. It opens no
// database: everything is checked by the instance.

const (
	// maxMessage is what /mcp accepts in one request.
	maxMessage  = 1 << 20
	callTimeout = 2 * time.Minute
)

var (
	addressVariable = strings.ToUpper(branding.Command) + "_ADDRESS"
	tokenVariable   = strings.ToUpper(branding.Command) + "_TOKEN"
)

func (a app) mcp(ctx context.Context, args []string) error {
	// No data directory: this command opens no database.
	o := &options{FlagSet: flag.NewFlagSet(branding.Command+" mcp", flag.ContinueOnError)}
	o.SetOutput(a.stderr)
	address := o.String("address", os.Getenv(addressVariable), "address of the instance, such as http://127.0.0.1:7420 (or "+addressVariable+")")
	tokenFile := o.String("token-file", "", "read the key of the agent from this file instead of "+tokenVariable)
	if ok, err := a.parse(o, args); !ok {
		return err
	}
	endpoint, err := mcpEndpoint(*address)
	if err != nil {
		return err
	}
	token := os.Getenv(tokenVariable)
	if *tokenFile != "" {
		if token, err = readSecretFile(*tokenFile); err != nil {
			return err
		}
	}
	if token == "" {
		_, _ = fmt.Fprintf(a.stderr, "the key of the agent is required: set %s or use --token-file\n", tokenVariable)
		return errUsage
	}
	f := forwarder{endpoint: endpoint, token: strings.TrimSpace(token), client: &http.Client{Timeout: callTimeout}, out: a.stdout, log: a.stderr}
	return f.run(ctx, a.stdin)
}

// mcpEndpoint accepts only the loopback address of an instance; remote
// access needs its own decision (M6).
func mcpEndpoint(address string) (string, error) {
	if address == "" {
		return "", fmt.Errorf("the address of the instance is required: set %s or use --address", addressVariable)
	}
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "http" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.Trim(u.Path, "/") != "" {
		return "", fmt.Errorf("%q is not an address such as http://127.0.0.1:7420", address)
	}
	host := u.Hostname()
	if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return "", fmt.Errorf("%q is not on this computer; only 127.0.0.1 is supported", address)
	}
	if u.Port() == "" {
		return "", fmt.Errorf("%q needs a port", address)
	}
	return "http://" + u.Host + "/mcp", nil
}

type forwarder struct {
	endpoint, token string
	client          *http.Client
	out, log        io.Writer

	mu      sync.Mutex // guards writing and version
	version string     // negotiated by initialize; sent with later requests
}

func (f *forwarder) run(ctx context.Context, in io.Reader) error {
	lines := bufio.NewScanner(in)
	lines.Buffer(make([]byte, 64<<10), maxMessage)
	var wg sync.WaitGroup
	defer wg.Wait()
	for lines.Scan() {
		message := bytes.TrimSpace(lines.Bytes())
		if len(message) == 0 {
			continue
		}
		message = bytes.Clone(message)
		// initialize decides the version that later requests name, so it
		// goes alone; the others may overlap, like over HTTP.
		if isInitialize(message) {
			wg.Wait()
			f.forward(ctx, message)
			continue
		}
		wg.Go(func() { f.forward(ctx, message) })
	}
	if err := lines.Err(); err != nil {
		return fmt.Errorf("read a message: %w", err)
	}
	return nil
}

type rpc struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	// Since 2026-07-28 every request names its version; over HTTP it goes
	// into a header as well.
	Params *struct {
		Meta map[string]any `json:"_meta"`
		// What a call names, for the header Mcp-Name.
		Name string `json:"name"`
		URI  string `json:"uri"`
	} `json:"params,omitempty"`
	Result *struct {
		ProtocolVersion string `json:"protocolVersion"`
	} `json:"result,omitempty"`
}

func isInitialize(message []byte) bool {
	var m rpc
	return json.Unmarshal(message, &m) == nil && m.Method == "initialize"
}

// forward sends one message. Answers go to stdout; a failure is answered as
// a JSON-RPC error if the message expects an answer.
func (f *forwarder) forward(ctx context.Context, message []byte) {
	var m rpc
	_ = json.Unmarshal(message, &m)
	version := ""
	if m.Params != nil {
		version, _ = m.Params.Meta["io.modelcontextprotocol/protocolVersion"].(string)
	}
	answer, err := f.send(ctx, message, m.headers(version))
	if err != nil {
		what := "a message of the client"
		if slices.Contains(logged, m.Method) {
			what = m.Method
		}
		f.mu.Lock()
		_, _ = fmt.Fprintf(f.log, "%s mcp: %s: %v\n", branding.Command, what, err)
		f.mu.Unlock()
		if len(m.ID) == 0 {
			return
		}
		answer, _ = json.Marshal(map[string]any{"jsonrpc": "2.0", "id": m.ID,
			"error": map[string]any{"code": -32603, "message": explain(err)}})
	}
	if len(answer) == 0 {
		return // a notification or a response of the client
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if m.Method == "initialize" {
		var reply rpc
		if json.Unmarshal(answer, &reply) == nil && reply.Result != nil {
			f.version = reply.Result.ProtocolVersion
		}
	}
	var compact bytes.Buffer
	if json.Compact(&compact, answer) != nil {
		compact.Reset()
		compact.Write(answer)
	}
	compact.WriteByte('\n')
	_, _ = f.out.Write(compact.Bytes())
}

// logged are the methods that can be named in the log: clients keep it, so
// nothing else of a message belongs there.
var logged = []string{"initialize", "notifications/initialized", "ping", "tools/list", "tools/call"}

// answerError is an answer that is not the one to a message. Its text can
// repeat the message, so only the client gets it.
type answerError struct{ status, text string }

func (e answerError) Error() string { return "the instance answered " + e.status }

func explain(err error) string {
	if e, ok := errors.AsType[answerError](err); ok {
		return e.Error() + ": " + e.text
	}
	return err.Error()
}

var errRefused = errors.New("the instance refused the key: it is unknown, expired, renewed or revoked")

// headers are those HTTP needs besides the body: since 2026-07-28 the
// version, the method and the name of what is called, as in the message.
func (m rpc) headers(version string) http.Header {
	h := http.Header{}
	if version != "" {
		h.Set("MCP-Protocol-Version", version)
	}
	if m.Method != "" {
		h.Set("Mcp-Method", m.Method)
	}
	if m.Params != nil {
		switch m.Method {
		case "tools/call", "prompts/get":
			h.Set("Mcp-Name", m.Params.Name)
		case "resources/read":
			h.Set("Mcp-Name", m.Params.URI)
		}
	}
	return h
}

// send posts one message with its headers. Without a version of its own, it
// names the one initialize negotiated.
func (f *forwarder) send(ctx context.Context, message []byte, headers http.Header) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, f.endpoint, bytes.NewReader(message))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+f.token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	for name, values := range headers {
		req.Header[name] = values
	}
	f.mu.Lock()
	if req.Header.Get("MCP-Protocol-Version") == "" && f.version != "" {
		req.Header.Set("MCP-Protocol-Version", f.version)
	}
	f.mu.Unlock()
	res, err := f.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("the instance cannot be reached at %s: %w", f.endpoint, err)
	}
	defer func() { _ = res.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(res.Body, maxMessage+1))
	if err != nil {
		return nil, err
	}
	switch {
	case res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden:
		return nil, errRefused
	case res.StatusCode == http.StatusAccepted:
		return nil, nil
	case res.StatusCode != http.StatusOK:
		return nil, answerError{res.Status, string(bytes.TrimSpace(body[:min(len(body), 200)]))}
	case len(body) > maxMessage:
		return nil, errors.New("the answer is too large")
	}
	return body, nil
}
