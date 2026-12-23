// Package httpserver delivers the embedded UI and the API: on the loopback
// interface, and to other devices if somebody asks for it (ADR-0016).
package httpserver

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"net"
	"net/http"
	"path"
	"strconv"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/pblumer/moolah/internal/app"
	"github.com/pblumer/moolah/internal/branding"
	"github.com/pblumer/moolah/internal/importer"
	"github.com/pblumer/moolah/internal/transport/mcpserver"
)

const (
	// maxUploadBytes is enough for a statement file in base64. Only signed-in
	// people reach the route that reads this much; api.read has the limits of
	// the others.
	maxUploadBytes  = importer.MaxBytes/3*4 + maxJSONBytes
	maxHeaderBytes  = 16 << 10
	shutdownTimeout = 5 * time.Second

	contentSecurityPolicy = "default-src 'none'; script-src 'self'; style-src 'self'; " +
		"img-src 'self'; font-src 'self'; connect-src 'self'; manifest-src 'self'; worker-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"
)

// Types are explicit because mime.TypeByExtension depends on the host system.
var contentTypes = map[string]string{
	".html":        "text/html; charset=utf-8",
	".css":         "text/css; charset=utf-8",
	".js":          "text/javascript; charset=utf-8",
	".json":        "application/json",
	".svg":         "image/svg+xml",
	".png":         "image/png",
	".webmanifest": "application/manifest+json",
	".woff2":       "font/woff2",
}

// Listen opens a loopback listener. Port 0 selects a free port.
// There is deliberately no way to pass another address; see ListenRemote.
func Listen(port int) (net.Listener, error) {
	if port < 0 || port > 65535 {
		return nil, fmt.Errorf("port %d is outside 0-65535", port)
	}
	return net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
}

// Config says what to serve.
type Config struct {
	Assets fs.FS
	App    *app.App
	Remote *Remote // nil unless other devices may get in
	port   int     // of the local door
}

// Serve handles requests until ctx is cancelled, then shuts down gracefully.
// The second listener is for other devices and nil without config.Remote.
func Serve(ctx context.Context, local, remote net.Listener, config Config) error {
	servers, err := prepare(local, remote, config)
	if err != nil {
		_ = local.Close()
		if remote != nil {
			_ = remote.Close()
		}
		return err
	}
	served := make(chan error, len(servers))
	for _, s := range servers {
		go func() { served <- s.run() }()
	}
	open := len(servers)
	select {
	case err = <-served: // one door alone is not what was asked for
		open--
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	for _, s := range servers {
		if failed := s.srv.Shutdown(shutdownCtx); failed != nil {
			_ = s.srv.Close()
			err = errors.Join(err, fmt.Errorf("shut down: %w", failed))
		}
	}
	for range open {
		if ended := <-served; !errors.Is(ended, http.ErrServerClosed) {
			err = errors.Join(err, ended)
		}
	}
	return err
}

// served is one door.
type served struct {
	srv *http.Server
	ln  net.Listener
}

func (s served) run() error {
	if s.srv.TLSConfig != nil {
		return s.srv.ServeTLS(s.ln, "", "")
	}
	return s.srv.Serve(s.ln)
}

func prepare(local, remote net.Listener, config Config) ([]served, error) {
	if !isLoopback(local) {
		return nil, fmt.Errorf("refusing to serve on non-loopback address %s", local.Addr())
	}
	if (remote == nil) != (config.Remote == nil) {
		return nil, errors.New("the door to other devices needs a listener and an address")
	}
	uploads := make(chan struct{}, 1)
	config.port = local.Addr().(*net.TCPAddr).Port
	handler, err := newHandler(config, localDoor(config.port), uploads)
	if err != nil {
		return nil, err
	}
	out := []served{{newServer(handler, nil), limited(local, maxConnections)}}
	if remote == nil {
		return out, nil
	}
	if err := checkRemote(remote, config.Remote.Certificate); err != nil {
		return nil, err
	}
	if handler, err = newHandler(config, config.Remote.door(), uploads); err != nil {
		return nil, err
	}
	return append(out, served{newServer(handler, config.Remote), limited(remote, maxConnections)}), nil
}

// NewHandler serves the local door. The port is needed to validate the Host
// header.
func NewHandler(config Config, port int) (http.Handler, error) {
	config.port = port
	return newHandler(config, localDoor(port), make(chan struct{}, 1))
}

// newHandler registers one exact route per embedded file, so directories are
// never listed. The doors share uploads, see api.
func newHandler(config Config, d door, uploads chan struct{}) (http.Handler, error) {
	assets := config.Assets
	mux := http.NewServeMux()
	rest := newAPI(config, d, uploads)
	mux.Handle("/api/", rest)
	// Agents stay on the computer itself.
	if !d.remote() {
		var agents mcpserver.Authenticator
		var tools func(*mcp.Server)
		if config.App != nil {
			agents, tools = mcpAgents{config.App}, rest.tools
		}
		mux.Handle("/mcp", mcpserver.New(agents, tools))
		mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			_, _ = w.Write([]byte(`{"status":"ok"}` + "\n"))
		})
	}

	index, err := renderPage(assets, "index.html")
	if errors.Is(err, fs.ErrNotExist) {
		return nil, errors.New("this build contains no frontend; run \"make build\"")
	}
	if err != nil {
		return nil, err
	}
	mux.Handle("GET /{$}", staticFile("index.html", index))
	mux.Handle("GET /"+manifestName, staticFile(manifestName, manifest()))

	err = fs.WalkDir(assets, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || name == "index.html" {
			return err
		}
		if contentTypes[path.Ext(name)] == "" {
			return nil // placeholder or unexpected file: do not serve it
		}
		read := fs.ReadFile
		if path.Ext(name) == ".html" {
			read = renderPage
		}
		data, err := read(assets, name)
		if err != nil {
			return err
		}
		mux.Handle("GET /"+name, staticFile(name, data))
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read embedded frontend: %w", err)
	}

	inner := http.MaxBytesHandler(mux, maxUploadBytes)
	if d.proxied {
		inner = requireHTTPS(inner)
	}
	if d.remote() {
		inner = strictTransportSecurity(inner)
	}
	return secureHeaders(requireHost(d.hosts, inner)), nil
}

// renderPage puts the name of the product into a page.
func renderPage(assets fs.FS, name string) ([]byte, error) {
	src, err := fs.ReadFile(assets, name)
	if err != nil {
		return nil, fmt.Errorf("read embedded frontend: %w", err)
	}
	tmpl, err := template.New(name).Parse(string(src))
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", name, err)
	}
	var out bytes.Buffer
	if err := tmpl.Execute(&out, struct{ Name string }{branding.Name}); err != nil {
		return nil, fmt.Errorf("render %s: %w", name, err)
	}
	return out.Bytes(), nil
}

func staticFile(name string, data []byte) http.Handler {
	sum := sha256.Sum256(data)
	etag := `"` + hex.EncodeToString(sum[:16]) + `"`
	contentType := contentTypes[path.Ext(name)]
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("Cache-Control", "no-cache") // revalidate with the ETag
		w.Header().Set("ETag", etag)
		http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(data))
	})
}

// localHosts lists the names under which a browser may address the instance.
func localHosts(port int) map[string]bool {
	p := strconv.Itoa(port)
	allowed := map[string]bool{"localhost:" + p: true, "127.0.0.1:" + p: true}
	if port == 80 { // browsers omit the default port
		allowed["localhost"], allowed["127.0.0.1"] = true, true
	}
	return allowed
}

// requireHost defeats DNS rebinding: a foreign site that resolves to
// 127.0.0.1 still sends its own name in the Host header.
func requireHost(allowed map[string]bool, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !allowed[r.Host] {
			http.Error(w, "unknown host", http.StatusMisdirectedRequest)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func secureHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", contentSecurityPolicy)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}
