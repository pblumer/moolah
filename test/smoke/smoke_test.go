// Package smoke launches a finished executable the way a user would.
// Set SMOKE_BINARY to its absolute path; "make smoke" does this.
package smoke

import (
	"bufio"
	"io"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestBinary(t *testing.T) {
	binary := os.Getenv("SMOKE_BINARY")
	if binary == "" {
		t.Skip("SMOKE_BINARY is not set")
	}

	cmd := exec.Command(binary, "serve", "--port", "0")
	cmd.Dir = t.TempDir()
	// No PATH: the program must not depend on Node or any other tool.
	cmd.Env = []string{"SYSTEMROOT=" + os.Getenv("SYSTEMROOT")}
	cmd.Stderr = os.Stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	watchdog := time.AfterFunc(30*time.Second, func() { _ = cmd.Process.Kill() })
	defer watchdog.Stop()
	defer func() { _ = cmd.Process.Kill() }()

	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Fatalf("no startup message: %v", err)
	}
	base := regexp.MustCompile(`http://127\.0\.0\.1:\d+`).FindString(line)
	if base == "" {
		t.Fatalf("no loopback address in %q", line)
	}

	get := func(target, host string) (int, string) {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, base+target, nil)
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

	if status, _ := get("/healthz", ""); status != 200 {
		t.Errorf("health: status %d", status)
	}
	status, page := get("/", "")
	if status != 200 || strings.Contains(page, "{{") {
		t.Errorf("page: status %d, body %q", status, page)
	}
	// Everything the page refers to must be inside the executable.
	refs := regexp.MustCompile(`(?:src|href)="(/[^"]+)"`).FindAllStringSubmatch(page, -1)
	if len(refs) < 2 {
		t.Errorf("page refers to %d assets, expected script and stylesheet", len(refs))
	}
	for _, target := range []string{"/locales/en.json", "/locales/de.json"} {
		refs = append(refs, []string{"", target})
	}
	for _, ref := range refs {
		if status, _ := get(ref[1], ""); status != 200 {
			t.Errorf("%s: status %d", ref[1], status)
		}
	}
	if status, _ := get("/", "attacker.example"); status != http.StatusMisdirectedRequest {
		t.Errorf("foreign host: status %d", status)
	}

	if runtime.GOOS == "windows" {
		return // no portable interrupt for a child process; killed above
	}
	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Errorf("did not exit cleanly: %v", err)
	}
}
