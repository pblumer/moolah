// Package smoke launches a finished executable the way a user would.
// Set SMOKE_BINARY to its absolute path; "make smoke" does this.
package smoke

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pblumer/moolah/internal/privatefile"
	"github.com/pblumer/moolah/internal/privatefile/privatetest"
)

const passphrase = "synthetic passphrase"

// command prepares a run without PATH or HOME: the program must not depend on
// Node or any other tool, nor write outside the given data directory.
func command(t *testing.T, args ...string) *exec.Cmd {
	t.Helper()
	binary := os.Getenv("SMOKE_BINARY")
	if binary == "" {
		t.Skip("SMOKE_BINARY is not set")
	}
	cmd := exec.Command(binary, args...)
	cmd.Dir = t.TempDir()
	cmd.Env = []string{"SYSTEMROOT=" + os.Getenv("SYSTEMROOT")}
	return cmd
}

// finish runs a command to its end.
func finish(t *testing.T, args ...string) (string, error) {
	t.Helper()
	cmd := command(t, args...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	return out.String(), err
}

func must(t *testing.T, args ...string) string {
	t.Helper()
	out, err := finish(t, args...)
	if err != nil {
		t.Fatalf("%v: %v\n%s", args, err, out)
	}
	return out
}

// start launches the server and returns its address.
func start(t *testing.T, args ...string) (*exec.Cmd, string) {
	t.Helper()
	cmd, base, _ := launch(t, args...)
	return cmd, base
}

// launch also returns the rest of the output.
func launch(t *testing.T, args ...string) (*exec.Cmd, string, *bufio.Reader) {
	t.Helper()
	cmd := command(t, append([]string{"serve", "--port", "0"}, args...)...)
	cmd.Stderr = os.Stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	watchdog := time.AfterFunc(30*time.Second, func() { _ = cmd.Process.Kill() })
	t.Cleanup(func() { watchdog.Stop(); _ = cmd.Process.Kill() })
	out := bufio.NewReader(stdout)
	line, err := out.ReadString('\n')
	if err != nil {
		t.Fatalf("no startup message: %v", err)
	}
	base := regexp.MustCompile(`http://127\.0\.0\.1:\d+`).FindString(line)
	if base == "" {
		t.Fatalf("no loopback address in %q", line)
	}
	return cmd, base, out
}

// stop ends the server the way a user would, where the system allows it.
func stop(t *testing.T, cmd *exec.Cmd) {
	t.Helper()
	if runtime.GOOS == "windows" { // no portable interrupt for a child process
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return
	}
	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Errorf("did not exit cleanly: %v", err)
	}
}

// browser keeps cookies and sends the headers a page of the instance would.
type browser struct {
	t      *testing.T
	client *http.Client
	base   string
}

func newBrowser(t *testing.T, base string) browser {
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return browser{t, &http.Client{Jar: jar}, base}
}

func (b browser) call(method, path, body string) (int, string) {
	b.t.Helper()
	req, err := http.NewRequest(method, b.base+path, strings.NewReader(body))
	if err != nil {
		b.t.Fatal(err)
	}
	req.Header.Set("Origin", b.base)
	req.Header.Set("Content-Type", "application/json")
	res, err := b.client.Do(req)
	if err != nil {
		b.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	out, err := io.ReadAll(res.Body)
	if err != nil {
		b.t.Fatal(err)
	}
	return res.StatusCode, string(out)
}

func (b browser) expectState(state string) {
	b.t.Helper()
	if status, body := b.call("GET", "/api/v1/session", ""); status != 200 || !strings.Contains(body, `"state":"`+state+`"`) {
		b.t.Fatalf("state: %d %s, want %s", status, body, state)
	}
}

func get(t *testing.T, url, host string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = host
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, string(body)
}

func TestInterface(t *testing.T) {
	t.Parallel()
	data := filepath.Join(t.TempDir(), "data")
	cmd, base := start(t, "--data-dir", data)
	if status, _ := get(t, base+"/healthz", ""); status != 200 {
		t.Errorf("health: status %d", status)
	}
	status, page := get(t, base+"/", "")
	if status != 200 || strings.Contains(page, "{{") {
		t.Errorf("page: status %d, body %q", status, page)
	}
	// Everything the page refers to must be inside the executable.
	refs := regexp.MustCompile(`(?:src|href)="(/[^"]+)"`).FindAllStringSubmatch(page, -1)
	if len(refs) < 2 {
		t.Errorf("page refers to %d assets, expected script and stylesheet", len(refs))
	}
	refs = append(refs, []string{"", "/locales/en.json"}, []string{"", "/locales/de.json"})
	for _, ref := range refs {
		if status, _ := get(t, base+ref[1], ""); status != 200 {
			t.Errorf("%s: status %d", ref[1], status)
		}
	}
	if status, _ := get(t, base+"/", "attacker.example"); status != http.StatusMisdirectedRequest {
		t.Errorf("foreign host: status %d", status)
	}
	stop(t, cmd)
	want := []string{"lock"}
	if runtime.GOOS == "windows" {
		// stop kills the program there, so it cannot remove the link. The link
		// is useless by then: its token existed only in memory.
		want = append(want, "setup-link")
	}
	entries, err := os.ReadDir(data)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	if !slices.Equal(got, want) {
		t.Errorf("without setup, got files %v, want %v", got, want)
	}
}

// TestData follows the life of an instance, including a crash and a restore
// into an empty directory with each of the two secrets.
func TestData(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	path := func(name string) string { return filepath.Join(root, name) }
	write := func(name, content string) string {
		if err := os.WriteFile(path(name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return path(name)
	}
	secret := write("passphrase", passphrase+"\n")
	wrong := write("wrong", "another passphrase\n")
	data := []string{"--data-dir", path("data"), "--passphrase-file", secret}

	out := must(t, append([]string{"init"}, data...)...)
	key := regexp.MustCompile(`AGE-SECRET-KEY-\S+`).FindString(out)
	if key == "" {
		t.Fatalf("no recovery key in %q", out)
	}
	recovery := write("recovery", key)

	cmd, base := start(t, data...)
	if status, _ := get(t, base+"/healthz", ""); status != 200 {
		t.Errorf("health: status %d", status)
	}
	if out, err := finish(t, append([]string{"serve", "--port", "0"}, data...)...); err == nil || !strings.Contains(out, "in use") {
		t.Errorf("second process on the same data: %v %s", err, out)
	}
	_ = cmd.Process.Kill() // crash
	_ = cmd.Wait()
	cmd, _ = start(t, data...)
	stop(t, cmd)

	if out, err := finish(t, "serve", "--port", "0", "--data-dir", path("data"), "--passphrase-file", wrong); err == nil {
		t.Errorf("wrong passphrase accepted: %s", out)
	}
	must(t, append([]string{"backup", "--output", path("a.backup")}, data...)...)
	must(t, "restore", "--input", path("a.backup"), "--data-dir", path("r1"), "--passphrase-file", secret)
	must(t, "restore", "--input", path("a.backup"), "--data-dir", path("r2"), "--recovery-key-file", recovery, "--new-passphrase-file", wrong)
	cmd, _ = start(t, "--data-dir", path("r1"), "--passphrase-file", secret)
	stop(t, cmd)
	cmd, _ = start(t, "--data-dir", path("r2"), "--passphrase-file", wrong)
	stop(t, cmd)
}

// TestSignIn creates the owner with the setup link, which is written to a
// private file because standard output is not a terminal here.
func TestSignIn(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	secret := filepath.Join(root, "passphrase")
	password := filepath.Join(root, "password")
	for path, content := range map[string]string{secret: passphrase, password: "another password"} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	data := []string{"--data-dir", filepath.Join(root, "data"), "--passphrase-file", secret}
	must(t, append([]string{"init"}, data...)...)

	cmd, base := start(t, data...)
	linkFile := filepath.Join(root, "data", "setup-link")
	link, err := os.ReadFile(linkFile)
	if err != nil {
		t.Fatal(err)
	}
	_, token, ok := strings.Cut(strings.TrimSpace(string(link)), "#setup=")
	if !ok {
		t.Fatalf("unexpected link %q", link)
	}
	b := newBrowser(t, base)
	b.expectState("needs_owner")
	if status, body := b.call("POST", "/api/v1/owner",
		`{"setup_token":"`+token+`","login_name":"Anna","password":"synthetic password",
		"settings":{"locale":"de","time_zone":"Europe/Zurich","currency":"CHF","fiscal_year_start_month":1}}`); status != 201 {
		t.Fatalf("create owner: %d %s", status, body)
	}
	if _, err := os.Stat(linkFile); !os.IsNotExist(err) {
		t.Errorf("setup link still there: %v", err)
	}
	b.expectState("signed_in")
	stop(t, cmd)

	must(t, append([]string{"password", "--login", "anna", "--new-password-file", password}, data...)...)
	cmd, base = start(t, data...)
	b.base = base // another port; browsers share cookies between ports
	b.expectState("signed_out")
	if status, _ := b.call("POST", "/api/v1/session", `{"login_name":"anna","password":"synthetic password"}`); status != 401 {
		t.Errorf("old password: %d", status)
	}
	if status, _ := b.call("POST", "/api/v1/session", `{"login_name":"anna","password":"another password"}`); status != 200 {
		t.Errorf("new password: %d", status)
	}
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	_, base = start(t, data...)
	b.base = base
	b.expectState("signed_in") // the session survives a crash
}

// TestUpdate opens data that the program wrote at the end of M1, with its
// encryption, and follows it through a backup to another place.
func TestUpdate(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	secret, password := filepath.Join(root, "passphrase"), filepath.Join(root, "password")
	for path, content := range map[string]string{secret: passphrase, password: "another password"} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	old, restored, file := filepath.Join(root, "old"), filepath.Join(root, "restored"), filepath.Join(root, "a.backup")
	if err := os.CopyFS(old, os.DirFS("testdata/m1")); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" { // the first start with this version sets the rights
		privatetest.Share(t, old)
	} else if err := os.Chmod(old, 0o700); err != nil {
		t.Fatal(err)
	}
	data, other := []string{"--data-dir", old, "--passphrase-file", secret}, []string{"--data-dir", restored, "--passphrase-file", secret}
	if out := must(t, append([]string{"check"}, data...)...); !strings.Contains(out, "an earlier version") {
		t.Error(out)
	}
	cmd, _ := start(t, data...)
	stop(t, cmd)
	paths := []string{old}
	if runtime.GOOS == "windows" { // elsewhere nobody gets past the directory
		paths = append(paths, filepath.Join(old, "instance", "keys.json"), filepath.Join(old, "instance", "data.db"))
	}
	for _, path := range paths {
		if err := privatefile.Check(path); err != nil {
			t.Error(err)
		}
	}
	if out := must(t, append([]string{"check"}, data...)...); !strings.Contains(out, "2 spaces") || !strings.Contains(out, "No problems found.") {
		t.Error(out)
	}
	must(t, append([]string{"backup", "--output", file}, data...)...)
	must(t, append([]string{"restore", "--input", file}, other...)...)
	compare := append([]string{"compare", "--other", restored}, data...)
	if out := must(t, compare...); !strings.Contains(out, "The two directories contain the same.") {
		t.Error(out)
	}
	must(t, append([]string{"password", "--login", "anna", "--new-password-file", password}, other...)...)
	out, err := finish(t, compare...)
	if err == nil || !strings.Contains(out, "person: 0 only in the first, 0 only in the second, 1 different") || !strings.Contains(out, "do not contain the same") {
		t.Errorf("%v %s", err, out)
	}
}

// TestPDF starts the executable a second time, by itself.
func TestPDF(t *testing.T) {
	t.Parallel()
	file := func(name string) string {
		path, err := filepath.Abs("../../testdata/pdf/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return path
	}
	report := must(t, "structure", "--input", file("browser.pdf"))
	if !strings.Contains(report, "[Betrag CHF]") || strings.Contains(report, "Markt") {
		t.Errorf("%s", report)
	}
	if out, err := finish(t, "structure", "--input", file("password.pdf")); err == nil || !strings.Contains(out, "password") {
		t.Errorf("%v %s", err, out)
	}
}

// reachable tries a port at an address of this computer.
func reachable(address string) bool {
	c, err := net.DialTimeout("tcp", address, 2*time.Second)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

// networkAddresses returns those under which other devices could reach this
// computer, after checking that a test like the one below can notice it.
func networkAddresses(t *testing.T) []string {
	t.Helper()
	all, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, a := range all {
		network, ok := a.(*net.IPNet)
		if !ok || network.IP.IsLoopback() || network.IP.IsLinkLocalUnicast() {
			continue
		}
		ln, err := net.Listen("tcp", net.JoinHostPort(network.IP.String(), "0"))
		if err != nil {
			continue
		}
		if reachable(ln.Addr().String()) {
			out = append(out, network.IP.String())
		}
		_ = ln.Close()
	}
	return out
}

// TestOnlyThisComputer checks that nothing listens for other devices unless
// somebody asks for it, and that a proxy on this computer changes nothing.
func TestOnlyThisComputer(t *testing.T) {
	t.Parallel()
	addresses := networkAddresses(t)
	if len(addresses) == 0 {
		t.Skip("this computer has no address in a network")
	}
	_, base := start(t, "--data-dir", filepath.Join(t.TempDir(), "a"))
	_, proxied, others := startRemote(t, "--data-dir", filepath.Join(t.TempDir(), "b"), "--public-url", "https://"+publicName, "--proxy-port", "0")
	for _, address := range []string{base, proxied, "http://" + others} {
		_, port, err := net.SplitHostPort(strings.TrimPrefix(address, "http://"))
		if err != nil {
			t.Fatal(err)
		}
		for _, ip := range addresses {
			if reachable(net.JoinHostPort(ip, port)) {
				t.Errorf("port %s can be reached at %s", port, ip)
			}
		}
	}
}

const publicName = "moolah.example.net"

// startRemote is like start, and returns where the door for other devices
// listens as well.
func startRemote(t *testing.T, args ...string) (cmd *exec.Cmd, base, others string) {
	t.Helper()
	cmd, base, out := launch(t, args...)
	for range 3 { // there can be a line about the setup before
		line, err := out.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(line, "Other devices: https://"+publicName+"/") {
			return cmd, base, regexp.MustCompile(`127\.0\.0\.1:\d+`).FindString(line)
		}
	}
	t.Fatal("the door for other devices is not mentioned")
	return nil, "", ""
}

// TestOtherDevices signs in over HTTPS with a certificate made for this test.
func TestOtherDevices(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	cert, key, pool := certificate(t, root)
	secret := filepath.Join(root, "passphrase")
	if err := os.WriteFile(secret, []byte(passphrase), 0o600); err != nil {
		t.Fatal(err)
	}
	data := []string{"--data-dir", filepath.Join(root, "data"), "--passphrase-file", secret}
	must(t, append([]string{"init"}, data...)...)
	remote := append([]string{"--public-url", "https://" + publicName, "--listen", "127.0.0.1:0", "--tls-cert", cert, "--tls-key", key}, data...)
	cmd, base, others := startRemote(t, remote...)

	link, err := os.ReadFile(filepath.Join(root, "data", "setup-link"))
	if err != nil {
		t.Fatal(err)
	}
	_, token, _ := strings.Cut(strings.TrimSpace(string(link)), "#setup=")
	owner := `{"setup_token":"` + token + `","login_name":"Anna","password":"synthetic password",
		"settings":{"locale":"de","time_zone":"Europe/Zurich","currency":"CHF","fiscal_year_start_month":1}}`
	phone := newBrowser(t, "https://"+publicName)
	phone.client.Transport = &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, "tcp", others)
	}}
	phone.expectState("closed")
	if status, body := phone.call("POST", "/api/v1/owner", owner); status != 403 || !strings.Contains(body, "only_on_computer") {
		t.Errorf("setup from another device: %d %s", status, body)
	}
	if status, body := newBrowser(t, base).call("POST", "/api/v1/owner", owner); status != 201 {
		t.Fatalf("%d %s", status, body)
	}
	if status, body := phone.call("POST", "/api/v1/session", `{"login_name":"anna","password":"synthetic password"}`); status != 200 {
		t.Errorf("%d %s", status, body)
	}
	phone.expectState("signed_in")
	stop(t, cmd)

	privatetest.Share(t, key)
	if out, err := finish(t, append([]string{"serve", "--port", "0"}, remote...)...); err == nil || !strings.Contains(out, "other users can access it") {
		t.Errorf("key that others can read: %v %s", err, out)
	}
}

func certificate(t *testing.T, dir string) (certFile, keyFile string, pool *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	c := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: []string{publicName}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true}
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
	for path, content := range map[string][]byte{certFile: chain, keyFile: pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: private})} {
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	pool = x509.NewCertPool()
	pool.AppendCertsFromPEM(chain)
	return certFile, keyFile, pool
}
