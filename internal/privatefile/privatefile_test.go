package privatefile_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/pblumer/moolah/internal/privatefile"
	"github.com/pblumer/moolah/internal/privatefile/privatetest"
)

func TestRead(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(path, []byte("12345"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := privatefile.Read(path, 5); err != nil || string(got) != "12345" {
		t.Errorf("%q %v", got, err)
	}
	if _, err := privatefile.Read(path, 4); err == nil {
		t.Error("large file accepted")
	}
	privatetest.Share(t, path)
	if _, err := privatefile.Read(path, 5); !errors.Is(err, privatefile.ErrNotPrivate) {
		t.Errorf("shared file: %v", err)
	}
}

func TestCreate(t *testing.T) {
	t.Parallel()
	shared := t.TempDir()
	privatetest.Share(t, shared)
	if err := privatefile.Check(shared); !errors.Is(err, privatefile.ErrNotPrivate) {
		t.Fatalf("shared directory: %v", err)
	}
	path := filepath.Join(shared, "a")
	f, err := privatefile.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteString("content")
	if err := errors.Join(err, f.Sync(), f.Close()); err != nil {
		t.Fatal(err)
	}
	if err := privatefile.Check(path); err != nil {
		t.Error(err)
	}
	if _, err := privatefile.Create(path); !errors.Is(err, fs.ErrExist) {
		t.Errorf("existing file: %v", err)
	}
	// It stays private under another name, and its user can replace and remove it.
	moved := filepath.Join(shared, "b")
	if err := os.Rename(path, moved); err != nil {
		t.Fatal(err)
	}
	if got, err := privatefile.Read(moved, 100); err != nil || string(got) != "content" {
		t.Errorf("%q %v", got, err)
	}
	if err := os.Remove(moved); err != nil {
		t.Error(err)
	}
	if _, err := privatefile.Create(filepath.Join(shared, "missing", "a")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing directory: %v", err)
	}
}
