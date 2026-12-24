package instance

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pblumer/moolah/internal/backup"
	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/money"
	"github.com/pblumer/moolah/internal/space"
	"github.com/pblumer/moolah/internal/storage/sqlite"
)

// newestSchema is of a recorded household with something in almost every table.
const newestSchema = 33

func openHousehold(t *testing.T) (*Dir, *Instance) {
	t.Helper()
	d := historyDir(t, openPlain(t, historyDatabase(t, newestSchema)))
	i, err := d.Open(t.Context(), pass)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = i.Close() })
	return d, i
}

// restoreFile also returns what Examine found in it, which has no problems.
func restoreFile(t *testing.T, path string) (*sqlite.Store, sqlite.Examination) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	d := acquire(t, filepath.Join(t.TempDir(), "restored"))
	if err := d.Restore(t.Context(), f, Secret{Passphrase: pass}); err != nil {
		t.Fatalf("%s: %v", filepath.Base(path), err)
	}
	s, err := d.OpenToRead(t.Context(), pass)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	found, err := s.Examine(t.Context())
	if err != nil || len(found.Problems) > 0 {
		t.Fatalf("%s: %+v %v", filepath.Base(path), found, err)
	}
	return s, found
}

// anna is the administrator of the recorded household.
func anna(t *testing.T, s *sqlite.Store) (person, private string) {
	t.Helper()
	p, err := s.PersonByLogin(t.Context(), "anna")
	if err != nil {
		t.Fatal(err)
	}
	spaces, err := s.Spaces(t.Context(), p.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, one := range spaces {
		if one.Kind == space.Private {
			return p.ID, one.ID
		}
	}
	t.Fatal("no private space")
	return "", ""
}

// TestBackupWhileBooking makes backups while entries are posted without a
// pause: each contains all entries up to some moment, and nothing half.
func TestBackupWhileBooking(t *testing.T) {
	t.Parallel()
	_, i := openHousehold(t)
	s := i.Store()
	person, private := anna(t, s)
	spaces := space.NewService(s)
	scope, err := spaces.Authorize(t.Context(), person, private, space.Post)
	if err != nil {
		t.Fatal(err)
	}
	books := ledger.NewService(s, spaces)
	accounts, err := books.Accounts(t.Context(), scope)
	if err != nil {
		t.Fatal(err)
	}
	accounts = slices.DeleteFunc(accounts, func(a ledger.Account) bool { return a.Currency != "CHF" || a.Closed })
	one, err := money.Parse("1.00", "CHF")
	if err != nil {
		t.Fatal(err)
	}
	minus, err := money.Parse("-1.00", "CHF")
	if err != nil {
		t.Fatal(err)
	}
	before, err := s.Examine(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	entries := func(found sqlite.Examination) int { return found.Counts[3].Number }

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var posted atomic.Int64
	ended := make(chan error, 1)
	go func() {
		for n := 0; ctx.Err() == nil; n++ {
			_, err := books.Post(t.Context(), scope, fmt.Sprintf("00000000-0000-7000-8000-%012d", n), ledger.Draft{Date: "2026-01-01",
				Postings: []ledger.Posting{{AccountID: accounts[0].ID, Amount: one}, {AccountID: accounts[1].ID, Amount: minus}}})
			if err != nil {
				ended <- err
				return
			}
			posted.Add(1)
		}
		ended <- nil
	}()
	rounds := 3
	if raceDetector {
		rounds = 1
	}
	for n := range rounds {
		for posted.Load() < int64(5*(n+1)) {
			time.Sleep(time.Millisecond)
		}
		path := filepath.Join(t.TempDir(), "x.backup")
		least := posted.Load()
		if err := i.Backup(t.Context(), path); err != nil {
			t.Fatal(err)
		}
		most := posted.Load() + 1
		_, found := restoreFile(t, path)
		if got := int64(entries(found) - entries(before)); got < least || got > most {
			t.Errorf("the backup has %d of the entries, want %d to %d", got, least, most)
		}
	}
	cancel()
	if err := <-ended; err != nil {
		t.Fatal(err)
	}

	// Now nothing changes any more, and the two are the same.
	path := filepath.Join(t.TempDir(), "x.backup")
	if err := i.Backup(t.Context(), path); err != nil {
		t.Fatal(err)
	}
	restored, _ := restoreFile(t, path)
	same(t, s, restored)
}

// TestBackupChild is the process that TestKillDuringBackup kills.
func TestBackupChild(t *testing.T) {
	t.Parallel()
	path := os.Getenv("BACKUP_CHILD")
	if path == "" {
		t.Skip("helper process")
	}
	d := acquire(t, path)
	i, err := d.Open(t.Context(), pass)
	if err != nil {
		t.Fatal(err)
	}
	person, _ := anna(t, i.Store())
	s := backup.NewService(i.Store(), d.Path(), i.Backup)
	go s.Run(t.Context())
	fmt.Println("ready")
	for {
		if err := s.Start(t.Context(), person); err != nil && !errors.Is(err, backup.ErrRunning) {
			t.Fatal(err)
		}
		for {
			now, err := s.Status(t.Context(), person)
			if err != nil || now.Failure != "" {
				t.Fatal(now, err)
			}
			if !now.Running {
				break
			}
			time.Sleep(time.Millisecond)
		}
		fmt.Println("done")
	}
}

// TestKillDuringBackup ends the program at any moment of a backup. The files
// that are there are good, and enough of them.
func TestKillDuringBackup(t *testing.T) {
	t.Parallel()
	d, i := openHousehold(t)
	person, _ := anna(t, i.Store())
	folder := t.TempDir()
	const keep = 3
	service := backup.NewService(i.Store(), d.Path(), i.Backup)
	if err := service.Save(t.Context(), person, backup.Plan{Folder: folder, Days: 0, Keep: keep}); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(i.Close(), d.Release()); err != nil {
		t.Fatal(err)
	}
	made, partial, rounds := 0, 0, 8
	if raceDetector {
		rounds = keep
	}
	for round := 1; round <= rounds; round++ {
		made += killBackup(t, d.path, float64(round)/float64(rounds))
		entries, err := os.ReadDir(folder)
		if err != nil {
			t.Fatal(err)
		}
		var good []string
		for _, e := range entries {
			switch filepath.Ext(e.Name()) {
			case ".backup":
				good = append(good, e.Name())
			case ".partial":
				partial++
			default:
				t.Errorf("unexpected file %s", e.Name())
			}
		}
		// One more while the oldest is not removed yet.
		if len(good) < min(made, keep) || len(good) > keep+1 {
			t.Fatalf("round %d: %d backups after %d were made", round, len(good), made)
		}
		if len(good) > 0 {
			restoreFile(t, filepath.Join(folder, good[0]))
			restoreFile(t, filepath.Join(folder, good[len(good)-1]))
		}
	}

	// The next backup clears up.
	d = acquire(t, d.path)
	i, err := d.Open(t.Context(), pass)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = i.Close() }()
	service = backup.NewService(i.Store(), d.Path(), i.Backup)
	ctx, cancel := context.WithCancel(t.Context())
	ended := make(chan struct{})
	go func() { service.Run(ctx); close(ended) }()
	defer func() { cancel(); <-ended }()
	if err := service.Start(t.Context(), person); err != nil {
		t.Fatal(err)
	}
	var now backup.Status
	for now, err = service.Status(t.Context(), person); err == nil && now.Running; now, err = service.Status(t.Context(), person) {
		time.Sleep(time.Millisecond)
	}
	entries, _ := os.ReadDir(folder)
	if err != nil || now.Failure != "" || len(entries) != keep || len(now.Files) != keep {
		t.Fatalf("%+v %v %v", now.Record, entries, err)
	}
	if work, _ := filepath.Glob(filepath.Join(d.path, instanceName, workPrefix+"*")); len(work) > 0 {
		t.Error("left behind:", work)
	}
	// Restored elsewhere, nobody looks after the folder.
	restored, _ := restoreFile(t, filepath.Join(folder, now.Files[keep-1].Name))
	if r, err := restored.Backups(t.Context()); err != nil || r != nil {
		t.Errorf("%+v %v", r, err)
	}
	t.Logf("%d backups were made, %d kills left a part", made, partial)
}

// killBackup lets a program make a backup and kills it during the next: after
// that part of the time which the first one took. It returns how many it made.
func killBackup(t *testing.T, path string, part float64) (done int) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestBackupChild$")
	cmd.Env = append(os.Environ(), "BACKUP_CHILD="+path)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var ready time.Time
	var said []string
	for r := bufio.NewReader(out); ; {
		line, err := r.ReadString('\n')
		if err != nil {
			break
		}
		switch line = strings.TrimSpace(line); line {
		case "ready":
			ready = time.Now()
		case "done":
			if done++; done == 1 {
				time.AfterFunc(time.Duration(part*float64(time.Since(ready))), func() { _ = cmd.Process.Kill() })
			}
		default:
			said = append(said, line)
		}
	}
	_ = cmd.Wait()
	if done == 0 || len(said) > 0 {
		t.Fatal("the child made no backup: ", said)
	}
	return done
}

func TestMigrationBackups(t *testing.T) {
	t.Parallel()
	plain := openPlain(t, historyDatabase(t, newestSchema))
	d := historyDir(t, plain)
	if err := os.Mkdir(d.file(backupsName), 0o700); err != nil {
		t.Fatal(err)
	}
	foreign := []string{"before-migration-20250101T000000.000Z.backup.old", "before-migration-old.backup", "mine.backup"}
	for _, name := range append([]string{"before-migration-20260101T000000.000Z.backup", "before-migration-20260102T000000.000Z.backup",
		"before-migration-20260103T000000.000Z.backup", "before-migration-20260104T000000.000Z.backup"}, foreign...) {
		if err := os.WriteFile(d.file(backupsName, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(d.file(instanceName, workPrefix+"x", "y"), 0o700); err != nil { // of a killed program
		t.Fatal(err)
	}
	openID(t, d, pass)
	openID(t, d, pass)
	names := func(d *Dir) (out []string) {
		entries, err := os.ReadDir(d.file(backupsName))
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			out = append(out, e.Name())
		}
		return out
	}
	got := names(d)
	if len(got) != keptMigrations+len(foreign) || slices.Contains(got, "before-migration-20260102T000000.000Z.backup") ||
		!slices.Contains(got, "before-migration-20260104T000000.000Z.backup") {
		t.Error(got)
	}
	for _, name := range foreign {
		if !slices.Contains(got, name) {
			t.Error(name, "is gone")
		}
	}
	if _, err := os.Stat(d.file(instanceName, workPrefix+"x")); !errors.Is(err, os.ErrNotExist) {
		t.Error("the rest of an interrupted backup is still there")
	}

	// A migration that fails again and again does not fill the disk.
	if _, err := plain.Exec("CREATE TABLE backup_plan (x) STRICT"); err == nil {
		t.Fatal("STRICT needs a type") // only to be sure that errors arrive
	}
	if _, err := plain.Exec("CREATE TABLE backup_plan (x TEXT)"); err != nil {
		t.Fatal(err)
	}
	d = historyDir(t, plain)
	for range 3 {
		if _, err := d.Open(t.Context(), pass); err == nil {
			t.Fatal("the update did not fail")
		}
	}
	if got := names(d); len(got) != 0 {
		t.Error(got)
	}
}
