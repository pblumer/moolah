package httpserver

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// waitForBackup reads the status until no backup runs.
func waitForBackup(t *testing.T, c *client) map[string]any {
	t.Helper()
	for range 2000 {
		status, body, _ := c.do("GET", "/api/v1/backups", "")
		if status != 200 {
			t.Fatal(status, body)
		}
		if body["running"] == false && (body["last"] != nil || body["failure"] != nil) {
			return body
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("the backup does not end")
	return nil
}

// TestBackups goes through the routes with the program that makes them. The
// schedule is tested in internal/backup.
func TestBackups(t *testing.T) {
	t.Parallel()
	h := newHousehold(t)
	anna, editor := h.people["owner"], h.people["editor"]
	folder := t.TempDir()
	plan := func(folder string, days, keep int) string {
		body, err := json.Marshal(backupPlan{folder, days, keep})
		if err != nil {
			t.Fatal(err)
		}
		return string(body)
	}
	if status, body, _ := anna.do("GET", "/api/v1/backups", ""); status != 200 || body["plan"] != nil || body["changeable"] != true || len(body) != 5 {
		t.Error(status, body)
	}
	for _, method := range []string{"GET", "PUT", "POST"} {
		if status, body, _ := editor.do(method, "/api/v1/backups", plan(folder, 1, 2)); status != 403 || code(body) != "administrator_only" {
			t.Errorf("%s: %d %v", method, status, body)
		}
	}
	if status, body, _ := anna.do("POST", "/api/v1/backups", ""); status != 409 || code(body) != "backup_no_folder" {
		t.Error(status, body)
	}
	for body, want := range map[string]string{
		plan("backups", 1, 2): "backup_folder_path", plan(filepath.Join(folder, "x"), 1, 2): "backup_folder_missing",
		plan(folder, 3, 2): "backup_invalid", plan(folder, 1, 0): "backup_invalid", `{"folder":"/","hour":3}`: "invalid_request",
	} {
		if status, got, _ := anna.do("PUT", "/api/v1/backups", body); code(got) != want {
			t.Errorf("%s: %d %v", body, status, got)
		}
	}

	// The first one follows at once, more on request.
	if status, body, _ := anna.do("PUT", "/api/v1/backups", plan(folder, 1, 2)); status != 204 {
		t.Fatal(status, body)
	}
	body := waitForBackup(t, anna)
	if len(body["files"].([]any)) != 1 || body["next"] == nil || body["overdue"] != false || body["same_disk"] != true ||
		body["plan"].(map[string]any)["folder"] != folder {
		t.Error(body)
	}
	for range 2 {
		if status, body, _ := anna.do("POST", "/api/v1/backups", ""); status != 202 {
			t.Fatal(status, body)
		}
		body = waitForBackup(t, anna)
	}
	entries, err := os.ReadDir(folder)
	if err != nil || len(entries) != 2 || len(body["files"].([]any)) != 2 || body["files"].([]any)[1].(map[string]any)["name"] != entries[1].Name() {
		t.Fatal(entries, body, err)
	}

	// The folder disappears: nothing is written, and the reason is told.
	if err := os.RemoveAll(folder); err != nil {
		t.Fatal(err)
	}
	if status, body, _ := anna.do("POST", "/api/v1/backups", ""); status != 202 {
		t.Fatal(status, body)
	}
	if body = waitForBackup(t, anna); body["failure"] != "backup_folder_missing" || body["failed"] == nil || body["last"] == nil {
		t.Error(body)
	}

	// Other devices see how it is, but neither where, nor can they change it.
	_, remote := bothDoors(t, h.app)
	if status, body, _ := remote.do("POST", "/api/v1/session", `{"login_name":"anna","password":"`+password+`"}`); status != 200 {
		t.Fatal(status, body)
	}
	_, body, _ = remote.do("GET", "/api/v1/backups", "")
	raw, _ := json.Marshal(body)
	if body["failure"] != "backup_folder_missing" || body["changeable"] != false || strings.Contains(string(raw), filepath.Base(folder)) || strings.Contains(string(raw), ".backup") {
		t.Errorf("%s", raw)
	}
	for _, method := range []string{"PUT", "POST"} {
		if status, body, _ := remote.do(method, "/api/v1/backups", plan(t.TempDir(), 1, 2)); status != 403 || code(body) != "only_on_computer" {
			t.Errorf("%s: %d %v", method, status, body)
		}
	}
}
