// Package mcpserver serves the tools of the program to agents over MCP
// (ADR-0015). It is an adapter: every tool calls an application service with
// the scope of the agent, so it cannot do more than the services allow.
package mcpserver

import (
	"context"
	"crypto/sha256"
	"errors"
	"net/http"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/pblumer/moolah/internal/branding"
	"github.com/pblumer/moolah/internal/buildinfo"
)

// ErrRefused is the answer for a token that is unknown, expired or revoked.
var ErrRefused = errors.New("mcpserver: token refused")

// Agent is the principal of a request.
type Agent struct {
	ID string
	// Principal is what the authenticator knows of the agent, for the tools.
	Principal any
}

// Authenticator finds the agent of a token and audits its calls. It gets only
// the SHA-256 hash, so the token itself is never kept or compared.
type Authenticator interface {
	Agent(ctx context.Context, hash [sha256.Size]byte) (Agent, error)
	// Called records a call of a tool with its outcome: "success", "denied"
	// or "failure". The space is "" for a tool without one.
	Called(ctx context.Context, agent Agent, spaceID, tool, outcome string) error
}

// maxBody limits one request. Tool inputs are small.
const maxBody = 1 << 20

type agentKey struct{}

// AgentOf returns the agent of a tool call.
func AgentOf(ctx context.Context) (Agent, bool) {
	a, ok := ctx.Value(agentKey{}).(Agent)
	return a, ok
}

// called audits a call. Without a record the call fails.
func called(ctx context.Context, agents Authenticator, spaceID, tool, outcome string) error {
	agent, ok := AgentOf(ctx)
	if !ok || agents == nil {
		return ErrRefused
	}
	return agents.Called(ctx, agent, spaceID, tool, outcome)
}

// Version is the output of get_version.
type Version struct {
	Program string `json:"program" jsonschema:"name of the program"`
	Version string `json:"version" jsonschema:"version of the program"`
}

// New returns the handler of /mcp with get_version and the tools that
// register adds. Without an authenticator every request is refused.
func New(agents Authenticator, register func(*mcp.Server)) http.Handler {
	server := mcp.NewServer(&mcp.Implementation{Name: branding.Name, Version: buildinfo.Version}, nil)
	mcp.AddTool(server, &mcp.Tool{Name: "get_version", Description: "The name and version of the program.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, Version, error) {
			if err := called(ctx, agents, "", "get_version", "success"); err != nil {
				return nil, Version{}, err
			}
			return nil, Version{Program: branding.Name, Version: buildinfo.Version}, nil
		})
	if register != nil {
		register(server)
	}
	tools := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true, MaxRequestBodyBytes: maxBody})

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// No web page may call it, whatever its origin.
		if r.Header.Get("Origin") != "" || r.Header.Get("Sec-Fetch-Site") != "" {
			http.Error(w, "browsers may not call this", http.StatusForbidden)
			return
		}
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || token == "" || agents == nil {
			refuse(w)
			return
		}
		agent, err := agents.Agent(r.Context(), sha256.Sum256([]byte(token)))
		if err != nil {
			refuse(w)
			return
		}
		r.Header.Del("Cookie") // a session never counts here
		tools.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), agentKey{}, agent)))
	})
}

func refuse(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", `Bearer realm="mcp"`)
	http.Error(w, "a valid agent token is needed", http.StatusUnauthorized)
}
