package instance

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/pblumer/moolah/internal/privatefile"
	"github.com/pblumer/moolah/internal/privatefile/privatetest"
	"github.com/pblumer/moolah/internal/storage/sqlite"
	"github.com/pblumer/moolah/internal/vault"
)

const pass = "synthetic passphrase"

func TestMain(m *testing.M) {
	vault.WorkFactor = 8
	RestrictFileModes()
	os.Exit(m.Run())
}

func acquire(t *testing.T, path string) *Dir {
	t.Helper()
	d, err := Acquire(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Release() })
	return d
}

// setUp returns a ready directory, its recovery key and instance ID.
func setUp(t *testing.T) (d *Dir, recovery, id string) {
	t.Helper()
	d = acquire(t, filepath.Join(t.TempDir(), "data"))
	v, recovery, err := vault.New(pass)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Setup(t.Context(), v, nil); err != nil {
		t.Fatal(err)
	}
	return d, recovery, openID(t, d, pass)
}

func newVault(t *testing.T) *vault.Vault {
	t.Helper()
	v, _, err := vault.New(pass)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func openID(t *testing.T, d *Dir, passphrase string) string {
	t.Helper()
	i, err := d.Open(t.Context(), passphrase)
	if err != nil {
		t.Fatal(err)
	}
	id, err := i.ID(t.Context())
	if err := errors.Join(err, i.Close()); err != nil || id == "" {
		t.Fatalf("%q %v", id, err)
	}
	return id
}

func TestSetupAndReopen(t *testing.T) {
	d, _, id := setUp(t)
	if ok, err := IsSetUp(d.path); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if err := d.Release(); err != nil {
		t.Fatal(err)
	}
	d = acquire(t, d.path)
	if got := openID(t, d, pass); got != id {
		t.Fatalf("id changed from %s to %s", id, got)
	}
	if _, err := d.Open(t.Context(), "wrong passphrase"); !errors.Is(err, vault.ErrWrongSecret) {
		t.Errorf("wrong passphrase: %v", err)
	}
	if err := d.Setup(t.Context(), newVault(t), nil); !errors.Is(err, ErrExists) {
		t.Errorf("setup over an instance: %v", err)
	}
	if got := openID(t, d, pass); got != id {
		t.Error("refused setup changed the instance")
	}
}

func TestCancelledSetupLeavesNothing(t *testing.T) {
	d := acquire(t, filepath.Join(t.TempDir(), "data"))
	// Remains of an attempt that was killed.
	if err := os.MkdirAll(d.file(setupName, "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	cancelled := errors.New("cancelled")
	if err := d.Setup(t.Context(), newVault(t), func(*sqlite.Store) error { return cancelled }); !errors.Is(err, cancelled) {
		t.Fatal(err)
	}
	if ok, _ := IsSetUp(d.path); ok {
		t.Fatal("instance exists")
	}
	if entries, _ := os.ReadDir(d.path); len(entries) != 1 {
		t.Fatalf("left behind: %v", entries)
	}
	if _, err := d.Open(t.Context(), pass); !errors.Is(err, ErrNotSetUp) {
		t.Fatal(err)
	}
}

func TestAcquireRefuses(t *testing.T) {
	d := acquire(t, filepath.Join(t.TempDir(), "data"))
	if _, err := Acquire(d.path); !errors.Is(err, ErrInUse) {
		t.Errorf("second lock: %v", err)
	}

	foreign := t.TempDir()
	if err := os.WriteFile(filepath.Join(foreign, "photo.jpg"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Acquire(foreign); !errors.Is(err, ErrNotEmpty) {
		t.Errorf("foreign files: %v", err)
	}
	if entries, _ := os.ReadDir(foreign); len(entries) != 1 {
		t.Error("foreign directory was changed")
	}

	blocked := filepath.Join(foreign, "photo.jpg", "data")
	if _, err := Acquire(blocked); err == nil {
		t.Error("directory below a file accepted")
	}

	open := t.TempDir()
	if runtime.GOOS == "windows" { // the first start would set the rights
		if err := acquire(t, open).Release(); err != nil {
			t.Fatal(err)
		}
	}
	privatetest.Share(t, open)
	if _, err := Acquire(open); !errors.Is(err, privatefile.ErrNotPrivate) {
		t.Errorf("readable by others: %v", err)
	}
	if runtime.GOOS != "windows" && os.Getuid() != 0 {
		if err := os.Chmod(open, 0o500); err != nil {
			t.Fatal(err)
		}
		if _, err := Acquire(open); err == nil {
			t.Error("unwritable directory accepted")
		}
	}
}

func TestFilesArePrivate(t *testing.T) {
	d, _, _ := setUp(t)
	i, err := d.Open(t.Context(), pass)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = i.Close() }()
	shared := t.TempDir()
	privatetest.Share(t, shared)
	outside := filepath.Join(shared, "b")
	for _, path := range []string{d.file(instanceName, "b"), outside} {
		if err := i.Backup(t.Context(), path); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.WriteSetupLink("link"); err != nil {
		t.Fatal(err)
	}
	if err := privatefile.Check(outside); err != nil {
		t.Error(err)
	}
	err = filepath.WalkDir(d.path, func(path string, _ os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := privatefile.Check(path); err != nil {
			t.Error(err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestPassphraseChangeAndReset(t *testing.T) {
	d, recovery, id := setUp(t)
	if err := d.ChangePassphrase("wrong passphrase", "second passphrase"); !errors.Is(err, vault.ErrWrongSecret) {
		t.Fatal(err)
	}
	if err := d.ChangePassphrase(pass, "short"); !errors.Is(err, vault.ErrWeakPassphrase) {
		t.Fatal(err)
	}
	if err := d.ChangePassphrase(pass, "second passphrase"); err != nil {
		t.Fatal(err)
	}
	if openID(t, d, "second passphrase") != id {
		t.Fatal("different instance")
	}
	if err := d.ResetPassphrase(recovery, "third passphrase"); err != nil {
		t.Fatal(err)
	}
	if openID(t, d, "third passphrase") != id {
		t.Fatal("different instance")
	}
	if _, err := d.Open(t.Context(), "second passphrase"); !errors.Is(err, vault.ErrWrongSecret) {
		t.Errorf("old passphrase: %v", err)
	}
}

func backupOf(t *testing.T, d *Dir) []byte {
	t.Helper()
	i, err := d.Open(t.Context(), pass)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = i.Close() }()
	path := filepath.Join(t.TempDir(), "a.backup")
	if err := i.Backup(t.Context(), path); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := i.Backup(t.Context(), path); err == nil {
		t.Error("existing backup overwritten")
	}
	if rest, _ := filepath.Glob(d.file(instanceName, ".backup-*")); len(rest) > 0 {
		t.Errorf("working files left: %v", rest)
	}
	if entries, _ := os.ReadDir(filepath.Dir(path)); len(entries) != 1 {
		t.Errorf("unexpected files next to the backup: %v", entries)
	}
	return data
}

func TestRestoreOnEmptyMachine(t *testing.T) {
	d, recovery, id := setUp(t)
	data := backupOf(t, d)
	for name, tc := range map[string]struct {
		secret Secret
		opens  string
	}{
		"passphrase":   {Secret{Passphrase: pass}, pass},
		"recovery key": {Secret{RecoveryKey: recovery, NewPassphrase: "a new passphrase"}, "a new passphrase"},
	} {
		t.Run(name, func(t *testing.T) {
			n := acquire(t, filepath.Join(t.TempDir(), "new"))
			if err := n.Restore(t.Context(), bytes.NewReader(data), tc.secret); err != nil {
				t.Fatal(err)
			}
			if got := openID(t, n, tc.opens); got != id {
				t.Fatalf("id %s, want %s", got, id)
			}
			// The recovery key must keep working for the restored instance.
			if err := n.ResetPassphrase(recovery, "yet another passphrase"); err != nil {
				t.Fatal(err)
			}
			entries, _ := os.ReadDir(n.file(instanceName))
			for _, e := range entries {
				if !strings.HasPrefix(e.Name(), databaseName) && e.Name() != keysName {
					t.Errorf("unexpected file %s", e.Name())
				}
			}
		})
	}
}

func TestRestoreRefuses(t *testing.T) {
	d, _, id := setUp(t)
	data := backupOf(t, d)
	if err := d.Restore(t.Context(), bytes.NewReader(data), Secret{Passphrase: pass}); !errors.Is(err, ErrExists) {
		t.Errorf("restore over an instance: %v", err)
	}
	if openID(t, d, pass) != id {
		t.Error("refused restore changed the instance")
	}

	other, foreignKey, _ := setUp(t)
	_ = other
	flip := func(at int) []byte {
		c := bytes.Clone(data)
		c[at] ^= 1
		return c
	}
	n := acquire(t, filepath.Join(t.TempDir(), "new"))
	for name, tc := range map[string]struct {
		data   []byte
		secret Secret
	}{
		"wrong passphrase":       {data, Secret{Passphrase: "wrong passphrase"}},
		"no secret":              {data, Secret{}},
		"foreign recovery key":   {data, Secret{RecoveryKey: foreignKey, NewPassphrase: pass}},
		"empty":                  {nil, Secret{Passphrase: pass}},
		"other file":             {[]byte("PK\x03\x04 something\n"), Secret{Passphrase: pass}},
		"endless line":           {bytes.Repeat([]byte("a"), 1<<20), Secret{Passphrase: pass}},
		"cut":                    {data[:len(data)-1], Secret{Passphrase: pass}},
		"cut at half":            {data[:len(data)/2], Secret{Passphrase: pass}},
		"changed at the end":     {flip(len(data) - 1), Secret{Passphrase: pass}},
		"changed in the middle":  {flip(len(data) / 2), Secret{Passphrase: pass}},
		"changed passphrase box": {flip(400), Secret{Passphrase: pass}},
		"appended":               {append(bytes.Clone(data), 'x'), Secret{Passphrase: pass}},
	} {
		if err := n.Restore(t.Context(), bytes.NewReader(tc.data), tc.secret); err == nil {
			t.Fatalf("%s: accepted", name)
		}
		if entries, _ := os.ReadDir(n.path); len(entries) != 1 {
			t.Errorf("%s: left behind %v", name, entries)
		}
	}
	if err := n.Restore(t.Context(), bytes.NewReader(data), Secret{Passphrase: pass}); err != nil {
		t.Fatalf("directory unusable after failed attempts: %v", err)
	}
}

func TestDefaultPathIsAbsolute(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", "relative")
	if p, err := DefaultPath(); err != nil || !filepath.IsAbs(p) {
		t.Fatal(p, err)
	}
}
