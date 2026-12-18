package spike

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func each(t *testing.T, f func(t *testing.T, e engine)) {
	for _, e := range engines {
		t.Run(e.name, func(t *testing.T) { t.Parallel(); f(t, e) })
	}
}

func TestTransactions(t *testing.T) {
	each(t, func(t *testing.T, e engine) {
		db, done := create(t, e, filepath.Join(t.TempDir(), "a.db"))
		defer done()
		var mode, version string
		if err := db.QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil || mode != e.journal {
			t.Fatalf("journal mode %q %v", mode, err)
		}
		_ = db.QueryRow("SELECT sqlite_version()").Scan(&version)
		t.Logf("SQLite %s, journal_mode=%s", version, mode)

		tx, err := db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec("INSERT INTO entry(memo) VALUES ('x')"); err != nil {
			t.Fatal(err)
		}
		if err := tx.Rollback(); err != nil {
			t.Fatal(err)
		}
		if n := verify(t, db); n != 0 {
			t.Fatalf("rollback left %d entries", n)
		}
		if _, err := db.Exec("INSERT INTO posting VALUES (999, 1)"); err == nil {
			t.Fatal("foreign key not enforced")
		}
		if e.name == "modernc-xts" {
			if err := db.QueryRow("PRAGMA journal_mode=WAL").Scan(&mode); err == nil && mode == "wal" {
				t.Fatal("WAL accepted, contrary to the documentation")
			}
		}
	})
}

func TestConcurrentReadersOneWriter(t *testing.T) {
	each(t, func(t *testing.T, e engine) {
		db, done := create(t, e, filepath.Join(t.TempDir(), "a.db"))
		defer done()
		db.SetMaxOpenConns(8)
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		var reads, readErrs, writes, writeErrs atomic.Int64
		var wg sync.WaitGroup
		for range 4 {
			wg.Go(func() {
				for ctx.Err() == nil {
					var sum int
					err := db.QueryRow("SELECT coalesce(sum(amount),0) FROM posting").Scan(&sum)
					if err != nil {
						readErrs.Add(1)
					} else if sum != 0 {
						t.Errorf("reader saw a partial entry: %d", sum)
					} else {
						reads.Add(1)
					}
				}
			})
		}
		wg.Go(func() {
			for i := 1; ctx.Err() == nil; i++ {
				if post(context.Background(), db, i) != nil {
					writeErrs.Add(1)
				} else {
					writes.Add(1)
				}
			}
		})
		wg.Wait()
		if n := verify(t, db); int64(n) != writes.Load() {
			t.Fatalf("%d entries, %d successful writes", n, writes.Load())
		}
		t.Logf("2 s: reads=%d (errors %d), writes=%d (errors %d)", reads.Load(), readErrs.Load(), writes.Load(), writeErrs.Load())
	})
}

const migration = `
CREATE TABLE posting2(entry_id INTEGER NOT NULL REFERENCES entry(id), amount INTEGER NOT NULL, currency TEXT NOT NULL);
INSERT INTO posting2 SELECT entry_id, amount, 'CHF' FROM posting;
DROP TABLE posting;
ALTER TABLE posting2 RENAME TO posting;
CREATE INDEX posting_entry ON posting(entry_id);
PRAGMA user_version=2;`

// TestChild is the process that gets killed.
func TestChild(t *testing.T) {
	mode := os.Getenv("SPIKE_CHILD")
	if mode == "" {
		t.Skip("helper process")
	}
	db, _, err := engineByName(os.Getenv("SPIKE_ENGINE")).open(os.Getenv("SPIKE_DB"), testKey)
	if err != nil {
		t.Fatal(err)
	}
	var v int
	if err := db.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		t.Fatal(err)
	}
	fmt.Println("ready")
	if mode == "migrate" {
		tx, err := db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(migration); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		fmt.Println("migrated")
		return
	}
	for i := 1; ; i++ {
		if err := post(context.Background(), db, i); err != nil {
			t.Fatal(err)
		}
		fmt.Println("ack") // only after a successful commit
	}
}

// runChild kills the child after the delay and returns its complete output lines.
func runChild(t *testing.T, e engine, path, mode string, delay time.Duration) []string {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestChild$")
	cmd.Env = append(os.Environ(), "SPIKE_CHILD="+mode, "SPIKE_ENGINE="+e.name, "SPIKE_DB="+path)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var lines []string
	r := bufio.NewReader(out)
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			break
		}
		if line = strings.TrimSpace(line); line == "ready" {
			time.AfterFunc(delay, func() { _ = cmd.Process.Kill() })
		}
		lines = append(lines, line)
	}
	_ = cmd.Wait()
	if len(lines) == 0 || lines[0] != "ready" {
		t.Fatalf("child failed: %q", lines)
	}
	return lines
}

func TestKillDuringWrites(t *testing.T) {
	each(t, func(t *testing.T, e engine) {
		path := filepath.Join(t.TempDir(), "a.db")
		_, done := create(t, e, path)
		done()
		acked, leftovers, entries := 0, 0, 0
		const rounds = 25
		for i := range rounds {
			for _, l := range runChild(t, e, path, "write", time.Duration(20+i*7)*time.Millisecond) {
				if l == "ack" {
					acked++
				}
			}
			for _, suffix := range []string{"-wal", "-journal"} {
				if info, err := os.Stat(path + suffix); err == nil && info.Size() > 0 {
					leftovers++
				}
			}
			db, done := reopen(t, e, path)
			entries = verify(t, db)
			done()
			// At most one commit per round may have succeeded without its ack.
			if entries < acked || entries > acked+i+1 {
				t.Fatalf("round %d: %d entries, %d acknowledged", i, entries, acked)
			}
		}
		t.Logf("%d kills, %d with a log left to recover; %d acknowledged, %d present", rounds, leftovers, acked, entries)
	})
}

func TestKillDuringMigration(t *testing.T) {
	each(t, func(t *testing.T, e engine) {
		dir := t.TempDir()
		seed := filepath.Join(dir, "seed.db")
		db, done := create(t, e, seed)
		const n = 40000
		if _, err := db.Exec(fmt.Sprintf(`WITH RECURSIVE c(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM c WHERE i<%d)
			INSERT INTO entry SELECT i, '%s' FROM c;
			INSERT INTO posting SELECT id, id FROM entry; INSERT INTO posting SELECT id, -id FROM entry;`, n, marker)); err != nil {
			t.Fatal(err)
		}
		done()
		data, err := os.ReadFile(seed)
		if err != nil {
			t.Fatal(err)
		}
		versions := map[int]int{}
		for i := range 20 {
			path := filepath.Join(dir, fmt.Sprintf("m%d.db", i))
			if err := os.WriteFile(path, data, 0o600); err != nil {
				t.Fatal(err)
			}
			out := runChild(t, e, path, "migrate", time.Duration(i*15)*time.Millisecond)
			db, done := reopen(t, e, path)
			var v, columns int
			_ = db.QueryRow("PRAGMA user_version").Scan(&v)
			_ = db.QueryRow("SELECT count(*) FROM pragma_table_info('posting')").Scan(&columns)
			if got := verify(t, db); got != n || columns != v+1 {
				t.Fatalf("version %d, %d columns, %d entries", v, columns, got)
			}
			if out[len(out)-1] == "migrated" && v != 2 {
				t.Fatal("finished migration was lost")
			}
			versions[v]++
			done()
		}
		t.Logf("20 kills: %d still old schema, %d new schema, none in between", versions[1], versions[2])
	})
}

func TestSnapshotDuringWrites(t *testing.T) {
	each(t, func(t *testing.T, e engine) {
		dir := t.TempDir()
		db, done := create(t, e, filepath.Join(dir, "a.db"))
		defer done()
		ctx, cancel := context.WithCancel(t.Context())
		var wg sync.WaitGroup
		wg.Go(func() {
			for i := 1; ctx.Err() == nil; i++ {
				_ = post(context.Background(), db, i)
			}
		})
		time.Sleep(200 * time.Millisecond)
		var counts []int
		for i := range 5 {
			path := filepath.Join(dir, fmt.Sprintf("s%d.db", i))
			target, err := e.snapshotTarget(db, path, testKey)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec("VACUUM INTO ?", target); err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(raw, []byte(marker)) || bytes.HasPrefix(raw, []byte("SQLite format 3")) {
				t.Fatal("snapshot is plaintext")
			}
			copied, done := reopen(t, e, path)
			counts = append(counts, verify(t, copied))
			done()
		}
		cancel()
		wg.Wait()
		t.Logf("entries in successive snapshots: %v; live: %d", counts, verify(t, db))
	})
}

// scan returns the files that contain the marker, following open descriptors
// on Linux so that already deleted temporary files are included.
func scan(dir string) (seen, hits []string) {
	files, _ := filepath.Glob(filepath.Join(dir, "*"))
	if runtime.GOOS == "linux" {
		fds, _ := filepath.Glob("/proc/self/fd/*")
		for _, fd := range fds {
			if dst, err := os.Readlink(fd); err == nil && (strings.HasPrefix(dst, dir) || strings.HasSuffix(dst, "(deleted)")) {
				files = append(files, fd)
			}
		}
	}
	for _, f := range files {
		name := f
		if dst, err := os.Readlink(f); err == nil {
			name = dst
		}
		data, err := os.ReadFile(f)
		if err != nil || len(data) == 0 {
			continue
		}
		name = fmt.Sprintf("%s(%d)", filepath.Base(name), len(data))
		seen = append(seen, name)
		if bytes.Contains(data, []byte(marker)) || bytes.Contains(data, []byte("CREATE TABLE")) {
			hits = append(hits, name)
		}
	}
	return seen, hits
}

// Not parallel: it sets the temporary directory and looks at all descriptors.
func TestNoPlaintextOnDisk(t *testing.T) {
	for _, e := range append(engines, plain) {
		t.Run(e.name, func(t *testing.T) {
			dir := t.TempDir()
			for _, v := range []string{"TMPDIR", "SQLITE_TMPDIR", "TMP", "TEMP"} {
				t.Setenv(v, dir)
			}
			db, done := create(t, e, filepath.Join(dir, "a.db"))
			defer done()
			db.SetMaxOpenConns(1)
			if _, err := db.Exec("PRAGMA cache_size=20"); err != nil {
				t.Fatal(err)
			}
			tx, err := db.Begin()
			if err != nil {
				t.Fatal(err)
			}
			fill := fmt.Sprintf(`WITH RECURSIVE c(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM c WHERE i<40000)
				INSERT INTO entry(memo) SELECT '%s-'||i FROM c`, marker)
			for _, q := range []string{fill, "UPDATE entry SET memo=memo||'-changed'"} {
				if _, err := tx.Exec(q); err != nil {
					t.Fatal(err)
				}
			}
			seen, hits := scan(dir) // database and WAL or journal, mid-transaction
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec("UPDATE entry SET memo=memo||'x' WHERE id%2=0"); err != nil {
				t.Fatal(err)
			}
			rows, err := db.Query("SELECT memo FROM entry ORDER BY memo||random()") // sort spills to disk
			if err != nil {
				t.Fatal(err)
			}
			rows.Next()
			s, h := scan(dir)
			_ = rows.Close()
			seen, hits = append(seen, s...), append(hits, h...)
			t.Logf("searched %v; plaintext in %v", seen, hits)
			if e.encrypted && len(hits) > 0 {
				t.Error("plaintext found")
			}
			if !e.encrypted && len(hits) == 0 {
				t.Error("control found nothing: the search does not work")
			}
		})
	}
}

func TestWrongKeyAndDamage(t *testing.T) {
	each(t, func(t *testing.T, e engine) {
		path := filepath.Join(t.TempDir(), "a.db")
		db, done := create(t, e, path)
		for i := range 300 {
			if err := post(t.Context(), db, i+1); err != nil {
				t.Fatal(err)
			}
		}
		done()
		before, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		wrong := bytes.Repeat([]byte("x"), 32)
		db, done, err = e.open(path, wrong)
		if err == nil {
			_, err = db.Exec("CREATE TABLE t(x)")
			done()
		}
		if err == nil {
			t.Fatal("wrong key accepted")
		}
		after, _ := os.ReadFile(path)
		if sha256.Sum256(before) != sha256.Sum256(after) {
			t.Fatal("wrong key changed the file")
		}
		t.Logf("wrong key: %v; file unchanged", err)

		// Changing one byte in each page in turn shows what goes unnoticed.
		undetected, pages := 0, len(before)/4096
		for p := range pages {
			damaged := bytes.Clone(before)
			damaged[p*4096+3000] ^= 1
			if err := os.WriteFile(path, damaged, 0o600); err != nil {
				t.Fatal(err)
			}
			db, done := reopen(t, e, path)
			var result string
			if err := db.QueryRow("PRAGMA integrity_check").Scan(&result); err == nil && result == "ok" {
				undetected++
			}
			done()
		}
		t.Logf("one byte changed per page: integrity_check missed %d of %d", undetected, pages)
	})
}

func BenchmarkPost(b *testing.B) {
	for _, e := range append(engines, plain) {
		b.Run(e.name, func(b *testing.B) {
			db, done, err := e.open(filepath.Join(b.TempDir(), "a.db"), testKey)
			if err != nil {
				b.Fatal(err)
			}
			defer done()
			if _, err := db.Exec(schema); err != nil {
				b.Fatal(err)
			}
			for i := 0; b.Loop(); i++ {
				if err := post(context.Background(), db, i+1); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
