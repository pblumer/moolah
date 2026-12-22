// Package httpserver delivers the embedded UI and the API on the loopback interface.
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
		"img-src 'self'; font-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"
)

// Types are explicit because mime.TypeByExtension depends on the host system.
var contentTypes = map[string]string{
	".html":  "text/html; charset=utf-8",
	".css":   "text/css; charset=utf-8",
	".js":    "text/javascript; charset=utf-8",
	".json":  "application/json",
	".svg":   "image/svg+xml",
	".woff2": "font/woff2",
}

// Listen opens a loopback listener. Port 0 selects a free port.
// There is deliberately no way to pass another address.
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
}

// Serve handles requests until ctx is cancelled, then shuts down gracefully.
func Serve(ctx context.Context, ln net.Listener, config Config) error {
	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok || !addr.IP.IsLoopback() {
		_ = ln.Close()
		return fmt.Errorf("refusing to serve on non-loopback address %s", ln.Addr())
	}
	handler, err := NewHandler(config, addr.Port)
	if err != nil {
		_ = ln.Close()
		return err
	}
	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    maxHeaderBytes,
	}

	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()

	select {
	case err := <-served:
		return err
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		_ = srv.Close()
		return fmt.Errorf("shut down: %w", err)
	}
	if err := <-served; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// NewHandler registers one exact route per embedded file, so directories are
// never listed. The port is needed to validate the Host header.
func NewHandler(config Config, port int) (http.Handler, error) {
	assets, hosts := config.Assets, localHosts(port)
	mux := http.NewServeMux()
	rest := newAPI(config.App, hosts)
	mux.Handle("/api/", rest)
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

	index, err := renderIndex(assets)
	if err != nil {
		return nil, err
	}
	mux.Handle("GET /{$}", staticFile("index.html", index))

	err = fs.WalkDir(assets, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || name == "index.html" {
			return err
		}
		if contentTypes[path.Ext(name)] == "" {
			return nil // placeholder or unexpected file: do not serve it
		}
		data, err := fs.ReadFile(assets, name)
		if err != nil {
			return err
		}
		mux.Handle("GET /"+name, staticFile(name, data))
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read embedded frontend: %w", err)
	}

	return secureHeaders(requireHost(hosts, http.MaxBytesHandler(mux, maxUploadBytes))), nil
}

func renderIndex(assets fs.FS) ([]byte, error) {
	src, err := fs.ReadFile(assets, "index.html")
	if errors.Is(err, fs.ErrNotExist) {
		return nil, errors.New("this build contains no frontend; run \"make build\"")
	}
	if err != nil {
		return nil, fmt.Errorf("read embedded frontend: %w", err)
	}
	tmpl, err := template.New("index").Parse(string(src))
	if err != nil {
		return nil, fmt.Errorf("parse index.html: %w", err)
	}
	var out bytes.Buffer
	if err := tmpl.Execute(&out, struct{ Name string }{branding.Name}); err != nil {
		return nil, fmt.Errorf("render index.html: %w", err)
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
