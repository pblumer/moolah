package sqlite

import (
	"bufio"
	"context"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/vault"
)

// slowMigration rebuilds the audit table, which takes long enough to be interrupted.
const slowMigration = `
CREATE TABLE copy AS SELECT * FROM audit_event;
CREATE TABLE big AS SELECT a.id || b.id AS x FROM audit_event a, audit_event b;
CREATE INDEX big_x ON big(x);
DROP TABLE big;`

// TestCrashChild is the process that gets killed by the tests below.
func TestCrashChild(t *testing.T) {
	t.Parallel()
	mode := os.Getenv("CRASH_CHILD")
	if mode == "" {
		t.Skip("helper process")
	}
	var key vault.DatabaseKey
	if _, err := hex.Decode(key[:], []byte(os.Getenv("CRASH_KEY"))); err != nil {
		t.Fatal(err)
	}
	s, err := Open(t.Context(), os.Getenv("CRASH_DB"), key)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Println("ready")
	if mode == "migrate" {
		if err := s.migrate(t.Context(), withSlowStep(t), func() error { return nil }); err != nil {
			t.Fatal(err)
		}
		fmt.Println("done")
		return
	}
	if spaceID, ok := strings.CutPrefix(mode, "ledger:"); ok {
		postUntilKilled(t, openBook(t, s, "anna", spaceID))
	}
	if spaceID, ok := strings.CutPrefix(mode, "import:"); ok {
		importUntilKilled(t, openBook(t, s, "anna", spaceID))
	}
	for {
		if err := s.AuditSystem(context.Background(), "instance.created"); err != nil {
			t.Fatal(err)
		}
		fmt.Println("done") // only after the commit
	}
}

// postUntilKilled numbers its operations, so the next child repeats them.
func postUntilKilled(t *testing.T, b book) {
	accounts, err := b.Accounts(t.Context(), b.scope)
	if err != nil {
		t.Fatal(err)
	}
	accounts = slices.DeleteFunc(accounts, func(a ledger.Account) bool { return a.Name != "test" })
	for i := 0; ; i++ {
		d := ledger.Draft{Date: "2026-01-01", Postings: []ledger.Posting{
			posting(t, accounts[0].ID, -1, "CHF"), posting(t, accounts[1].ID, 1, "CHF")}}
		if _, err := b.Post(t.Context(), b.scope, fmt.Sprintf("00000000-0000-7000-8000-%012d", i), d); err != nil {
			t.Fatal(err)
		}
		fmt.Println("done")
	}
}

func crashDelay(round int) time.Duration { return time.Duration(round*60) * time.Millisecond }

func withSlowStep(t *testing.T) []migration {
	base, err := loadMigrations(migrationFiles)
	if err != nil {
		t.Fatal(err)
	}
	return append(base, migration{len(base) + 1, "slow", slowMigration, "slow"})
}

// crash kills a child after the delay and returns how often it reported "done".
func crash(t *testing.T, mode, path string, key vault.DatabaseKey, delay time.Duration) int {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestCrashChild$")
	cmd.Env = append(os.Environ(), "CRASH_CHILD="+mode, "CRASH_DB="+path, "CRASH_KEY="+hex.EncodeToString(key[:]))
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ready, done := false, 0
	for r := bufio.NewReader(out); ; {
		line, err := r.ReadString('\n')
		if err != nil {
			break
		}
		switch strings.TrimSpace(line) {
		case "ready":
			ready = true
			time.AfterFunc(delay, func() { _ = cmd.Process.Kill() })
		case "done":
			done++
		}
	}
	_ = cmd.Wait()
	if !ready {
		t.Fatal("child did not start")
	}
	return done
}

func TestKillDuringWrites(t *testing.T) {
	t.Parallel()
	s, path, key := newStore(t)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	confirmed := 0
	for round := 1; round <= 8; round++ {
		confirmed += crash(t, "write", path, key, time.Duration(round*25)*time.Millisecond)
		s, err := Open(t.Context(), path, key)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Check(t.Context()); err != nil {
			t.Fatal(err)
		}
		var n int
		if err := s.db.QueryRow("SELECT count(*) FROM audit_event").Scan(&n); err != nil {
			t.Fatal(err)
		}
		_ = s.Close()
		if n < confirmed || n > confirmed+round {
			t.Fatalf("round %d: %d events, %d confirmed", round, n, confirmed)
		}
	}
	t.Logf("%d confirmed events survived 8 kills", confirmed)
}

func TestKillDuringMigration(t *testing.T) {
	t.Parallel()
	seed, seedPath, key := newStore(t)
	for range 120 {
		if err := seed.AuditSystem(t.Context(), "instance.created"); err != nil {
			t.Fatal(err)
		}
	}
	interrupted := 0
	for i := range 8 {
		path := filepath.Join(filepath.Dir(seedPath), fmt.Sprintf("m%d.db", i))
		if err := seed.CopyTo(t.Context(), path, key); err != nil {
			t.Fatal(err)
		}
		done := crash(t, "migrate", path, key, time.Duration(i*20)*time.Millisecond)
		s, err := Open(t.Context(), path, key)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Check(t.Context()); err != nil {
			t.Fatal(err)
		}
		applied, err := s.applied(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		var copies, big int
		_ = s.db.QueryRow("SELECT count(*) FROM sqlite_schema WHERE name='copy'").Scan(&copies)
		_ = s.db.QueryRow("SELECT count(*) FROM sqlite_schema WHERE name LIKE 'big%'").Scan(&big)
		steps := len(applied) - (len(withSlowStep(t)) - 1)
		if big != 0 || copies != steps || done > steps {
			t.Fatalf("half a migration: applied=%d copy=%d big=%d done=%d", steps, copies, big, done)
		}
		if steps == 0 {
			interrupted++
		}
		// The next start finishes the job.
		if err := s.migrate(t.Context(), withSlowStep(t), func() error { return nil }); err != nil {
			t.Fatal(err)
		}
		_ = s.Close()
	}
	t.Logf("%d of 8 migrations were interrupted and completed later", interrupted)
}
