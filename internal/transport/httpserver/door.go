package httpserver

import (
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pblumer/moolah/internal/identity"
)

// The program has two doors (ADR-0016): the local one on 127.0.0.1, and, only
// if somebody asks for it, one for other devices. Which door a request came
// through is a property of its listener, never of a header.

const (
	// maxConnections bounds each door separately.
	maxConnections = 200
	// strictTransport lasts 30 days from the last visit. It is for this name
	// only, but there for every port.
	strictTransport = "max-age=2592000"
)

// door says what a listener accepts.
type door struct {
	kind identity.Door
	// hosts are the values of Host, and origins those of Origin.
	hosts, origins map[string]bool
	// proxied means that a program on this computer provides the HTTPS.
	proxied bool
}

func localDoor(port int) door {
	d := door{kind: identity.Local, hosts: localHosts(port), origins: map[string]bool{}}
	for host := range d.hosts {
		d.origins["http://"+host] = true
	}
	return d
}

func (d door) remote() bool { return d.kind == identity.Remote }

// Remote says how other devices get in.
type Remote struct {
	Address     PublicAddress
	Certificate *Certificate // nil if a proxy on this computer provides HTTPS
}

func (r Remote) door() door {
	return door{kind: identity.Remote, hosts: map[string]bool{r.Address.host: true},
		origins: map[string]bool{r.Address.String(): true}, proxied: r.Certificate == nil}
}

// PublicAddress is the one address of the remote door.
type PublicAddress struct {
	host string // with the port, unless it is 443
	name string
}

// String returns the address without a slash at the end, like an origin.
func (a PublicAddress) String() string { return "https://" + a.host }

var errPublicAddress = errors.New("the public address must look like https://moolah.example.net, optionally with a port")

// ParsePublicAddress accepts only a name with HTTPS. An IP address or
// localhost would mix up the two doors, or has no certificate that devices
// trust.
func ParsePublicAddress(text string) (PublicAddress, error) {
	u, err := url.Parse(strings.ToLower(text))
	if err != nil || u.Scheme != "https" || u.User != nil || u.Opaque != "" || u.ForceQuery || u.RawQuery != "" ||
		strings.Contains(text, "#") || strings.Trim(u.Path, "/") != "" {
		return PublicAddress{}, errPublicAddress
	}
	a := PublicAddress{name: u.Hostname()}
	// Not letters outside ASCII either: browsers send such names encoded.
	valid := len(a.name) <= 253 && strings.Contains(a.name, ".") && net.ParseIP(a.name) == nil
	for label := range strings.SplitSeq(a.name, ".") {
		valid = valid && label != "" && len(label) <= 63 && strings.Trim(label, "abcdefghijklmnopqrstuvwxyz0123456789-") == "" &&
			label[0] != '-' && label[len(label)-1] != '-'
	}
	if !valid || strings.HasSuffix(a.name, ".localhost") {
		return PublicAddress{}, errPublicAddress
	}
	a.host = a.name
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return PublicAddress{}, errPublicAddress
		}
		if n != 443 {
			a.host = net.JoinHostPort(a.name, strconv.Itoa(n))
		}
	} else if strings.HasSuffix(u.Host, ":") {
		return PublicAddress{}, errPublicAddress
	}
	return a, nil
}

// requireHTTPS refuses what a proxy received without HTTPS. The header only
// ever refuses; it opens nothing.
func requireHTTPS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Values("X-Forwarded-Proto"); len(got) != 1 || got[0] != "https" {
			http.Error(w, "only over HTTPS; the proxy has to set X-Forwarded-Proto", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func strictTransportSecurity(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Strict-Transport-Security", strictTransport)
		next.ServeHTTP(w, r)
	})
}

// cookieName is neutral, because the product name may change. Browsers accept
// the prefix of the remote door only with Secure and for this host alone.
func (d door) cookieName() string {
	if d.remote() {
		return "__Host-finance_session"
	}
	return "finance_session"
}

// cookie cannot be Secure at the local door, which speaks HTTP; see ADR-0008.
func (d door) cookie(token string) *http.Cookie {
	return &http.Cookie{Name: d.cookieName(), Value: token, Path: "/", HttpOnly: true, Secure: d.remote(), SameSite: http.SameSiteStrictMode}
}

func (d door) token(r *http.Request) string {
	if c, err := r.Cookie(d.cookieName()); err == nil {
		return c.Value
	}
	return ""
}

// listener hands out at most a number of connections at a time. The others
// wait until one ends, which the timeouts of the server make sure of.
type listener struct {
	net.Listener
	slots  chan struct{}
	closed chan struct{}
	once   sync.Once
}

func limited(ln net.Listener, connections int) *listener {
	return &listener{Listener: ln, slots: make(chan struct{}, connections), closed: make(chan struct{})}
}

func (l *listener) Accept() (net.Conn, error) {
	select {
	case l.slots <- struct{}{}:
	case <-l.closed:
		return nil, net.ErrClosed
	}
	c, err := l.Listener.Accept()
	if err != nil {
		<-l.slots
		return nil, err
	}
	return &connection{Conn: c, free: sync.OnceFunc(func() { <-l.slots })}, nil
}

func (l *listener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return l.Listener.Close()
}

type connection struct {
	net.Conn
	free func()
}

func (c *connection) Close() error {
	defer c.free()
	return c.Conn.Close()
}

// quiet drops the lines about failed handshakes: anybody on the network can
// cause them, and they contain addresses. Certificate reports what is wrong
// with the certificate.
type quiet struct{ io.Writer }

func (q quiet) Write(line []byte) (int, error) {
	if strings.Contains(string(line), "TLS handshake error") {
		return len(line), nil
	}
	return q.Writer.Write(line)
}

// newServer has the limits of a door. Phones on a slow network need more time
// than a browser on the same computer.
func newServer(handler http.Handler, remote *Remote) *http.Server {
	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    maxHeaderBytes,
	}
	if remote != nil {
		srv.ReadTimeout, srv.WriteTimeout, srv.IdleTimeout = time.Minute, 2*time.Minute, 30*time.Second
		srv.ErrorLog = log.New(quiet{log.Writer()}, "", log.LstdFlags)
		if remote.Certificate != nil {
			srv.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS13, GetCertificate: remote.Certificate.get}
		}
	}
	return srv
}

// ListenRemote opens the listener for other devices. Without a certificate it
// is on the loopback interface, for a proxy.
func ListenRemote(address string, certificate *Certificate) (net.Listener, error) {
	ln, err := net.Listen("tcp", address)
	if err != nil {
		return nil, err
	}
	if err := checkRemote(ln, certificate); err != nil {
		return nil, errors.Join(err, ln.Close())
	}
	return ln, nil
}

func checkRemote(ln net.Listener, certificate *Certificate) error {
	if certificate == nil && !isLoopback(ln) {
		return fmt.Errorf("refusing to serve without HTTPS on non-loopback address %s", ln.Addr())
	}
	return nil
}

func isLoopback(ln net.Listener) bool {
	addr, ok := ln.Addr().(*net.TCPAddr)
	return ok && addr.IP.IsLoopback()
}
