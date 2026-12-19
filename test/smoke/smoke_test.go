// Package smoke launches a finished executable the way a user would.
// Set SMOKE_BINARY to its absolute path; "make smoke" does this.
package smoke

import (
	"bufio"
	"bytes"
	"io"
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
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Fatalf("no startup message: %v", err)
	}
	base := regexp.MustCompile(`http://127\.0\.0\.1:\d+`).FindString(line)
	if base == "" {
		t.Fatalf("no loopback address in %q", line)
	}
	return cmd, base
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
