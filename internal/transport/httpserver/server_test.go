package httpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/pblumer/moolah/internal/branding"
)

var testAssets = fstest.MapFS{
	"index.html":       {Data: []byte(`<title>{{.Name}}</title>`)},
	"unreachable.html": {Data: []byte(`<h1>{{.Name}}</h1>`)},
	"icons/192.png":    {Data: []byte("\x89PNG")},
	"js/main.js":       {Data: []byte(`export {};`)},
	"locales/en.json":  {Data: []byte(`{}`)},
	".gitkeep":         {Data: nil},
	"notes/secret.txt": {Data: []byte("x")},
}

func request(t *testing.T, method, host, target string, header ...string) *http.Response {
	t.Helper()
	h, err := NewHandler(Config{Assets: testAssets, App: newApp(t)}, 7420)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(method, target, nil)
	r.Host = host
	for i := 0; i+1 < len(header); i += 2 {
		r.Header.Set(header[i], header[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w.Result()
}

func TestRoutes(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		method, target string
		status         int
		contentType    string
	}{
		{"GET", "/", 200, "text/html; charset=utf-8"},
		{"HEAD", "/", 200, "text/html; charset=utf-8"},
		{"GET", "/js/main.js", 200, "text/javascript; charset=utf-8"},
		{"GET", "/locales/en.json", 200, "application/json"},
		{"GET", "/icons/192.png", 200, "image/png"},
		{"GET", "/manifest.webmanifest", 200, "application/manifest+json"},
		{"GET", "/healthz", 200, "application/json"},
		{"GET", "/js/", 404, ""},
		{"GET", "/.gitkeep", 404, ""},
		{"GET", "/notes/secret.txt", 404, ""},
		{"GET", "/missing", 404, ""},
		{"POST", "/", 405, ""},
		{"DELETE", "/healthz", 405, ""},
	} {
		t.Run(tc.method+" "+tc.target, func(t *testing.T) {
			res := request(t, tc.method, "127.0.0.1:7420", tc.target)
			if res.StatusCode != tc.status {
				t.Fatalf("status = %d, want %d", res.StatusCode, tc.status)
			}
			if got := res.Header.Get("Content-Type"); tc.contentType != "" && got != tc.contentType {
				t.Errorf("content type = %q, want %q", got, tc.contentType)
			}
		})
	}
}

// TestAgentsWithoutTokens checks that /mcp refuses everything without an open
// instance, and that the host check comes first.
func TestAgentsWithoutTokens(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		host   string
		header []string
		want   int
	}{
		{"127.0.0.1:7420", []string{"Authorization", "Bearer anything"}, http.StatusUnauthorized},
		{"127.0.0.1:7420", []string{"Origin", "http://127.0.0.1:7420", "Authorization", "Bearer anything"}, http.StatusForbidden},
		{"evil.example:7420", []string{"Authorization", "Bearer anything"}, http.StatusMisdirectedRequest},
	} {
		if res := request(t, "POST", c.host, "/mcp", c.header...); res.StatusCode != c.want {
			t.Errorf("%v: %d, want %d", c, res.StatusCode, c.want)
		}
	}
}

func TestPagesContainProductName(t *testing.T) {
	t.Parallel()
	for _, path := range []string{"/", "/unreachable.html", "/manifest.webmanifest"} {
		body, _ := io.ReadAll(request(t, "GET", "localhost:7420", path).Body)
		if !strings.Contains(string(body), branding.Name) || strings.Contains(string(body), "{{") {
			t.Errorf("%s: %s", path, body)
		}
	}
}

func TestHostValidation(t *testing.T) {
	t.Parallel()
	for host, want := range map[string]int{
		"127.0.0.1:7420":             200,
		"localhost:7420":             200,
		"localhost":                  421,
		"localhost:7421":             421,
		"attacker.example:7420":      421,
		"localhost.attacker.example": 421,
		"192.168.1.10:7420":          421,
		"":                           421,
	} {
		if got := request(t, "GET", host, "/healthz").StatusCode; got != want {
			t.Errorf("host %q: status = %d, want %d", host, got, want)
		}
	}
}

func TestSecurityHeadersOnEveryResponse(t *testing.T) {
	t.Parallel()
	for _, res := range []*http.Response{
		request(t, "GET", "localhost:7420", "/"),
		request(t, "GET", "localhost:7420", "/missing"),
		request(t, "GET", "attacker.example", "/"),
	} {
		csp := res.Header.Get("Content-Security-Policy")
		if !strings.Contains(csp, "default-src 'none'") || strings.Contains(csp, "unsafe") {
			t.Errorf("status %d: weak CSP %q", res.StatusCode, csp)
		}
		if res.Header.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("status %d: nosniff missing", res.StatusCode)
		}
		if res.Header.Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("status %d: CORS must stay disabled", res.StatusCode)
		}
	}
}

func TestAssetRevalidation(t *testing.T) {
	t.Parallel()
	etag := request(t, "GET", "localhost:7420", "/js/main.js").Header.Get("ETag")
	if etag == "" {
		t.Fatal("no ETag")
	}
	if got := request(t, "GET", "localhost:7420", "/js/main.js", "If-None-Match", etag).StatusCode; got != 304 {
		t.Fatalf("status = %d, want 304", got)
	}
}

// TestManifest checks that the files the manifest names are part of the page.
func TestManifest(t *testing.T) {
	t.Parallel()
	var m struct{ Icons []struct{ Src, Sizes string } }
	if err := json.Unmarshal(manifest(), &m); err != nil || len(m.Icons) != 3 {
		t.Fatal(m, err)
	}
	for _, icon := range m.Icons {
		f, err := os.Open(filepath.Join("../../../web/static", icon.Src))
		if err != nil {
			t.Fatal(err)
		}
		size, err := png.DecodeConfig(f)
		_ = f.Close()
		if err != nil || fmt.Sprintf("%dx%d", size.Width, size.Height) != icon.Sizes {
			t.Errorf("%s: %dx%d, %v", icon.Src, size.Width, size.Height, err)
		}
	}
}

func TestMissingFrontendIsAnError(t *testing.T) {
	t.Parallel()
	if _, err := NewHandler(Config{Assets: fstest.MapFS{".gitkeep": {}}}, 7420); err == nil {
		t.Fatal("expected an error for a build without frontend")
	}
}

func TestListenRejectsInvalidPort(t *testing.T) {
	t.Parallel()
	for _, port := range []int{-1, 65536} {
		if ln, err := Listen(port); err == nil {
			_ = ln.Close()
			t.Errorf("port %d accepted", port)
		}
	}
}

func TestServeRefusesNonLoopback(t *testing.T) {
	t.Parallel()
	ln, err := net.Listen("tcp4", "0.0.0.0:0")
	if err != nil {
		t.Skip(err)
	}
	if err := Serve(t.Context(), ln, nil, Config{Assets: testAssets, App: newApp(t)}); err == nil {
		t.Fatal("served on a non-loopback address")
	}
}

func TestServeStopsWithContext(t *testing.T) {
	t.Parallel()
	ln, err := Listen(0)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, ln, nil, Config{Assets: testAssets, App: newApp(t)}) }()

	res, err := http.Get("http://" + ln.Addr().String() + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("status = %d", res.StatusCode)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("server did not stop")
	}
}
