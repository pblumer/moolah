package httpserver

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pblumer/moolah/internal/app"
	"github.com/pblumer/moolah/internal/privatefile"
	"github.com/pblumer/moolah/internal/privatefile/privatetest"
)

const publicName = "moolah.example.net"

var testRemote = Remote{Address: PublicAddress{host: publicName, name: publicName}}

// bothDoors returns a browser at each door of one instance.
func bothDoors(t *testing.T, a *app.App) (local, remote *client) {
	t.Helper()
	config := Config{Assets: testAssets, App: a, Remote: &testRemote, port: 7420}
	uploads := make(chan struct{}, 1)
	here, err := newHandler(config, localDoor(7420), uploads)
	if err != nil {
		t.Fatal(err)
	}
	there, err := newHandler(config, testRemote.door(), uploads)
	if err != nil {
		t.Fatal(err)
	}
	return &client{t: t, handler: here}, &client{t: t, handler: there, remote: true}
}

func TestPublicAddress(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"https://moolah.example.net":        "https://moolah.example.net",
		"https://Moolah.Example.Net/":       "https://moolah.example.net",
		"https://moolah.example.net:443":    "https://moolah.example.net",
		"https://laptop.tail1.ts.net:8443/": "https://laptop.tail1.ts.net:8443",
	} {
		if got, err := ParsePublicAddress(in); err != nil || got.String() != want {
			t.Errorf("%q: %v %v", in, got, err)
		}
	}
	for _, in := range []string{
		"", "moolah.example.net", "http://moolah.example.net", "https://", "https://moolah", "https://localhost", "https://a.localhost",
		"https://127.0.0.1", "https://[::1]", "https://192.168.1.2:7443", "https://a@b.example", "https://b.example/path", "https://b.example?x",
		"https://b.example?", "https://b.example#x", "https://b.example#", "https://b.example:0", "https://b.example:70000", "https://b.example:", "https://b..example",
		"https://b.example.", "https://-b.example", "https://*.example", "https://bücher.example", "https://b.example,c.example", "https://b.example c",
	} {
		if got, err := ParsePublicAddress(in); err == nil {
			t.Errorf("%q accepted as %v", in, got)
		}
	}
}

// TestRemoteHasLess checks what the remote door refuses, before and after the
// instance is open.
func TestRemoteHasLess(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	token, err := a.SetupToken(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	local, remote := bothDoors(t, a)
	expect := func(state string) {
		t.Helper()
		if status, body, _ := remote.do("GET", "/api/v1/session", ""); status != 200 || body["state"] != state || len(body) != 1 {
			t.Fatalf("%d %v, want only %s", status, body, state)
		}
	}
	expect("closed")
	setup := `{"setup_token":"` + token + `","passphrase":"` + passphrase + `"}`
	if status, body, _ := remote.do("POST", "/api/v1/setup/prepare", setup); status != 403 || code(body) != "only_on_computer" {
		t.Fatal(status, body)
	}
	_, body, _ := local.do("POST", "/api/v1/setup/prepare", setup)
	key, _ := body["recovery_key"].(string)
	finish := strings.TrimSuffix(owner(token), "}") + `,"confirmation":"` + app.Confirmation(key) + `"}`
	if status, body, _ := remote.do("POST", "/api/v1/setup/finish", finish); status != 403 || code(body) != "only_on_computer" {
		t.Fatal(status, body)
	}
	if status, body, _ := local.do("POST", "/api/v1/setup/finish", finish); status != 201 {
		t.Fatal(status, body)
	}
	expect("signed_out")

	// Every public route was looked at for the remote door. These are closed.
	closed := map[string]bool{"POST /api/v1/setup/prepare": true, "POST /api/v1/setup/finish": true, "POST /api/v1/unlock": true, "POST /api/v1/owner": true}
	for _, route := range newAPI(Config{App: a, Remote: &testRemote}, testRemote.door(), nil).publicRoutes {
		method, path, _ := strings.Cut(route, " ")
		if _, body, _ := remote.do(method, path, "{}"); (code(body) == "only_on_computer") != closed[route] {
			t.Errorf("%s: %v", route, body)
		}
	}
	for _, path := range []string{"/mcp", "/healthz"} {
		for _, method := range []string{"GET", "POST"} {
			if status, _, _ := remote.do(method, path, "{}", func(r *http.Request) { r.Header.Set("Authorization", "Bearer x") }); status != 404 && status != 405 {
				t.Errorf("%s %s: %d", method, path, status)
			}
		}
	}
	if status, _, header := remote.do("GET", "/", ""); status != 200 || header.Get("Strict-Transport-Security") != strictTransport {
		t.Error(status, header)
	}
	if _, _, header := local.do("GET", "/", ""); header.Get("Strict-Transport-Security") != "" {
		t.Error("the local door speaks HTTP")
	}
}

// TestLockedRemote checks that an instance without owner tells nothing more.
func TestLockedRemote(t *testing.T) {
	t.Parallel()
	_, _, a := newInstance(t)
	_, remote := bothDoors(t, a)
	for _, close := range []func() error{func() error { return nil }, a.Close} { // needs an owner, then locked
		if err := close(); err != nil {
			t.Fatal(err)
		}
		if _, body, _ := remote.do("GET", "/api/v1/session", ""); body["state"] != "closed" || len(body) != 1 {
			t.Error(body)
		}
		if status, body, _ := remote.do("POST", "/api/v1/unlock", `{"passphrase":"`+passphrase+`"}`); status != 403 || code(body) != "only_on_computer" {
			t.Error(status, body)
		}
	}
}

func TestRemoteNames(t *testing.T) {
	t.Parallel()
	_, remote := bothDoors(t, newApp(t))
	for _, host := range []string{"127.0.0.1:7420", "localhost:7420", "localhost", publicName + ":7443", "x." + publicName, publicName + ".evil.example", "192.168.1.10", ""} {
		if status, _, _ := remote.do("GET", "/", "", func(r *http.Request) { r.Host = host }); status != http.StatusMisdirectedRequest {
			t.Errorf("host %q: %d", host, status)
		}
	}
	for _, proto := range [][]string{nil, {"http"}, {"https", "http"}, {"https,http"}, {""}} {
		if status, _, _ := remote.do("GET", "/", "", func(r *http.Request) { r.Header["X-Forwarded-Proto"] = proto }); status != http.StatusForbidden {
			t.Errorf("forwarded with %q: %d", proto, status)
		}
	}
	for _, origin := range []string{"", "null", origin, "http://" + publicName, "https://" + publicName + ":7443", "https://evil.example"} {
		if status, body, _ := remote.do("POST", "/api/v1/session", signIn, func(r *http.Request) { r.Header.Set("Origin", origin) }); status != 403 || code(body) != "foreign_origin" {
			t.Errorf("origin %q: %d %v", origin, status, body)
		}
	}
}

func TestSessionsOfOneDoor(t *testing.T) {
	t.Parallel()
	_, token, a := newInstance(t)
	local, remote := bothDoors(t, a)
	if status, body, _ := local.do("POST", "/api/v1/owner", owner(token)); status != 201 {
		t.Fatal(status, body)
	}
	if status, body, _ := remote.do("POST", "/api/v1/session", signIn); status != 200 {
		t.Fatal(status, body)
	}
	if !remote.cookie.Secure || !strings.HasPrefix(remote.cookie.Name, "__Host-") || remote.cookie.Path != "/" {
		t.Errorf("%v", remote.cookie)
	}
	// Also under the name the other door expects.
	for _, name := range []string{localDoor(7420).cookieName(), testRemote.door().cookieName()} {
		for _, c := range []struct{ at, from *client }{{local, remote}, {remote, local}} {
			visitor := &client{t: t, handler: c.at.handler, remote: c.at.remote, cookie: &http.Cookie{Name: name, Value: c.from.cookie.Value}}
			if status, body, _ := visitor.do("GET", "/api/v1/settings", ""); status != 401 || code(body) != "not_signed_in" {
				t.Errorf("%s, remote %v: %d %v", name, c.at.remote, status, body)
			}
		}
	}
	_, body, _ := local.do("GET", "/api/v1/sessions", "")
	sessions, _ := body["sessions"].([]any)
	if len(sessions) != 2 {
		t.Fatal(body)
	}
	for _, one := range sessions {
		if one := one.(map[string]any); one["remote"] == one["current"] {
			t.Error(one)
		}
	}
	// Links lead to the address for other devices, agents to the computer.
	_, body, _ = local.do("POST", "/api/v1/spaces", `{"kind":"shared","name":"Home","currency":"CHF","fiscal_year_start_month":1}`)
	id, _ := body["id"].(string)
	for _, c := range []*client{local, remote} {
		if status, body, _ := c.do("POST", "/api/v1/spaces/"+id+"/invitations", `{"role":"viewer"}`); status != 201 || body["address"] != "https://"+publicName {
			t.Error(status, body)
		}
		if _, body, _ := c.do("GET", "/api/v1/agents", ""); body["address"] != "http://127.0.0.1:7420/mcp" {
			t.Error(body)
		}
	}
	if status, _, _ := remote.do("DELETE", "/api/v1/session", ""); status != 204 || remote.cookie != nil {
		t.Error(status, remote.cookie)
	}
	if status, _, _ := local.do("GET", "/api/v1/settings", ""); status != 200 {
		t.Error("signing out at one door ended the other session", status)
	}
}

// TestRemoteGuesses runs alone, like TestRateLimitResponse.
func TestRemoteGuesses(t *testing.T) {
	_, token, a := newInstance(t)
	local, remote := bothDoors(t, a)
	if status, body, _ := local.do("POST", "/api/v1/owner", owner(token)); status != 201 {
		t.Fatal(status, body)
	}
	last := 0
	for range 6 {
		last, _, _ = remote.do("POST", "/api/v1/session", `{"login_name":"anna","password":"wrong password"}`)
	}
	if last != 429 {
		t.Fatal(last)
	}
	if status, body, _ := local.do("POST", "/api/v1/session", signIn); status != 200 {
		t.Fatal("delayed at the computer itself", status, body)
	}
}

// issue writes a certificate that is its own authority.
func issue(t *testing.T, dir string, serial int64, change func(*x509.Certificate)) (certFile, keyFile string, pool *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	c := &x509.Certificate{SerialNumber: big.NewInt(serial), DNSNames: []string{publicName}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, IsCA: true, BasicConstraintsValid: true}
	if change != nil {
		change(c)
	}
	der, err := x509.CreateCertificate(rand.Reader, c, c, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	private, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	certFile, keyFile = filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	chain := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	if err := os.WriteFile(certFile, chain, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: private}), 0o600); err != nil {
		t.Fatal(err)
	}
	pool = x509.NewCertPool()
	pool.AppendCertsFromPEM(chain)
	return certFile, keyFile, pool
}

func TestRefusedCertificates(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(*x509.Certificate){
		"expired":        func(c *x509.Certificate) { c.NotAfter = time.Now().Add(-time.Minute) },
		"not yet valid":  func(c *x509.Certificate) { c.NotBefore = time.Now().Add(time.Minute) },
		"another name":   func(c *x509.Certificate) { c.DNSNames = []string{"example.net"} },
		"not for server": func(c *x509.Certificate) { c.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth} },
	} {
		cert, key, _ := issue(t, t.TempDir(), 1, change)
		if _, err := LoadCertificate(cert, key, testRemote.Address); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	cert, key, _ := issue(t, t.TempDir(), 1, nil)
	other, otherKey, _ := issue(t, t.TempDir(), 2, nil)
	if _, err := LoadCertificate(cert, key, testRemote.Address); err != nil {
		t.Error(err)
	}
	for _, files := range [][2]string{{cert, otherKey}, {other, key}, {cert, cert}, {"missing", key}, {cert, "missing"}} {
		if _, err := LoadCertificate(files[0], files[1], testRemote.Address); err == nil {
			t.Errorf("%v accepted", files)
		}
	}
	if runtime.GOOS != "windows" {
		for _, mode := range []os.FileMode{0o640, 0o604} {
			if err := os.Chmod(key, mode); err != nil {
				t.Fatal(err)
			}
			if _, err := LoadCertificate(cert, key, testRemote.Address); !errors.Is(err, privatefile.ErrNotPrivate) {
				t.Errorf("key with mode %o: %v", mode, err)
			}
		}
	}
	privatetest.Share(t, key)
	if _, err := LoadCertificate(cert, key, testRemote.Address); !errors.Is(err, privatefile.ErrNotPrivate) {
		t.Errorf("shared key: %v", err)
	}
}

// TestHTTPS runs both doors and connects like a device in the network.
func TestHTTPS(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cert, key, pool := issue(t, dir, 1, nil)
	certificate, err := LoadCertificate(cert, key, testRemote.Address)
	if err != nil {
		t.Fatal(err)
	}
	var later atomic.Int64
	certificate.now = func() time.Time { return time.Now().Add(time.Duration(later.Load())) }

	local, err := Listen(0)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := ListenRemote("127.0.0.1:0", certificate)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	remote := Remote{Address: testRemote.Address, Certificate: certificate}
	go func() {
		done <- Serve(ctx, local, ln, Config{Assets: testAssets, App: newApp(t), Remote: &remote})
	}()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()

	get := func(host string, change func(*tls.Config)) (*http.Response, error) {
		config := &tls.Config{RootCAs: pool, ServerName: publicName}
		if change != nil {
			change(config)
		}
		transport := &http.Transport{TLSClientConfig: config, ForceAttemptHTTP2: true, DisableKeepAlives: true,
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return new(net.Dialer).DialContext(ctx, "tcp", ln.Addr().String())
			}}
		req, err := http.NewRequest("GET", "https://"+publicName+"/", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Host = host
		res, err := (&http.Client{Transport: transport, Timeout: 10 * time.Second}).Do(req)
		if err == nil {
			_, _ = io.Copy(io.Discard, res.Body)
			_ = res.Body.Close()
		}
		return res, err
	}
	serial := func() int64 {
		t.Helper()
		res, err := get(publicName, nil)
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != 200 || res.TLS.Version != tls.VersionTLS13 {
			t.Fatal(res.StatusCode, res.TLS.Version)
		}
		return res.TLS.PeerCertificates[0].SerialNumber.Int64()
	}
	if got := serial(); got != 1 {
		t.Fatal(got)
	}
	if res, err := get("evil.example", nil); err != nil || res.StatusCode != http.StatusMisdirectedRequest {
		t.Errorf("other host: %v %v", res, err)
	}
	if _, err := get(publicName, func(c *tls.Config) { c.MaxVersion = tls.VersionTLS12 }); err == nil {
		t.Error("TLS 1.2 accepted")
	}
	for _, name := range []string{"evil.example", "127.0.0.1"} { // the second one is not sent, like a scan by address
		seen := false
		_, err := get(publicName, func(c *tls.Config) {
			c.ServerName, c.InsecureSkipVerify = name, true
			c.VerifyConnection = func(tls.ConnectionState) error { seen = true; return nil }
		})
		if err == nil || seen {
			t.Errorf("%s got the certificate: %v", name, err)
		}
	}
	if res, err := http.Get("http://" + ln.Addr().String() + "/"); err != nil || res.StatusCode != 400 {
		t.Errorf("plain HTTP: %v %v", res, err)
	} else {
		_ = res.Body.Close()
	}

	// A renewed certificate counts without a restart, a broken one never.
	if err := os.WriteFile(cert, []byte("half written"), 0o600); err != nil {
		t.Fatal(err)
	}
	later.Add(int64(certificateCheck))
	if got := serial(); got != 1 {
		t.Fatal(got)
	}
	_, _, pool = issue(t, dir, 2, func(c *x509.Certificate) { c.NotAfter = time.Now().Add(3 * time.Hour) })
	later.Add(int64(certificateCheck))
	if got := serial(); got != 2 {
		t.Fatal(got)
	}
	later.Add(int64(4 * time.Hour))
	if _, err := get(publicName, nil); err == nil {
		t.Error("expired certificate still used")
	}
}

func TestRemoteNeedsHTTPS(t *testing.T) {
	t.Parallel()
	if ln, err := ListenRemote("0.0.0.0:0", nil); err == nil {
		_ = ln.Close()
		t.Error("listens on the network without HTTPS")
	}
	for _, c := range []struct {
		address string
		remote  *Remote
	}{{"0.0.0.0:0", &testRemote}, {"127.0.0.1:0", nil}} {
		local, err := Listen(0)
		if err != nil {
			t.Fatal(err)
		}
		ln, err := net.Listen("tcp4", c.address)
		if err != nil {
			t.Fatal(err)
		}
		if err := Serve(t.Context(), local, ln, Config{Assets: testAssets, App: newApp(t), Remote: c.remote}); err == nil {
			t.Errorf("served on %s with %v", c.address, c.remote)
		}
	}
}

func TestConnectionLimit(t *testing.T) {
	t.Parallel()
	ln, err := Listen(0)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	_ = server.Listener.Close()
	server.Listener = limited(ln, 2)
	server.Start()
	defer server.Close()
	var idle []net.Conn
	for range 2 {
		c, err := net.Dial("tcp", ln.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		idle = append(idle, c)
	}
	time.Sleep(50 * time.Millisecond) // until both are accepted
	client := http.Client{Timeout: 200 * time.Millisecond}
	if res, err := client.Get(server.URL); err == nil {
		_ = res.Body.Close()
		t.Error("a third connection was served")
	}
	for _, c := range idle {
		_ = c.Close()
	}
	client.Timeout = 10 * time.Second
	res, err := client.Get(server.URL)
	if err != nil {
		t.Fatalf("no room after others left: %v", err)
	}
	_ = res.Body.Close()
}
