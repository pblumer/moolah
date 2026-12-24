package privatefile

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/windows"

	"github.com/pblumer/moolah/internal/privatefile/privatetest"
)

// shell runs a command like somebody who copies it from a message.
func shell(command string) error {
	cmd := exec.Command("cmd")
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `cmd /s /c "` + command + `"`}
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%s: %w: %s", command, err, out)
	}
	return nil
}

// follow runs the commands that a message recommends.
func follow(t *testing.T, message error) {
	t.Helper()
	commands := regexp.MustCompile(`(?:icacls|takeown) .*?(?: and |$)`).FindAllString(message.Error(), -1)
	if len(commands) == 0 {
		t.Fatalf("no command in %q", message)
	}
	for _, c := range commands {
		if err := shell(strings.TrimSuffix(c, " and ")); err != nil {
			t.Fatal(err)
		}
	}
}

func put(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func allPrivate(t *testing.T, root string) {
	t.Helper()
	err := filepath.WalkDir(root, func(path string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := Check(path); err != nil {
			t.Error(err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestDirectory follows a data directory of an earlier version, which had the
// access rights of the place where it is.
func TestDirectory(t *testing.T) {
	t.Parallel()
	place := t.TempDir()
	privatetest.Share(t, place)
	data := filepath.Join(place, "data")
	put(t, filepath.Join(data, "instance", "data.db"))
	put(t, filepath.Join(data, "backups", "a.backup"))
	put(t, filepath.Join(data, "backups", "b.backup"))
	privatetest.Share(t, filepath.Join(data, "backups", "b.backup")) // also by itself
	if err := Check(filepath.Join(data, "instance", "data.db")); !errors.Is(err, ErrNotPrivate) {
		t.Fatalf("the test shares nothing: %v", err)
	}

	if err := Directory(data); err != nil {
		t.Fatal(err)
	}
	allPrivate(t, data)
	put(t, filepath.Join(data, "instance", "later", "new"))
	allPrivate(t, data)

	// Files that come from somewhere else keep their rights until the next start.
	put(t, filepath.Join(place, "c.backup"))
	if err := os.Rename(filepath.Join(place, "c.backup"), filepath.Join(data, "backups", "c.backup")); err != nil {
		t.Fatal(err)
	}
	if err := Directory(data); err != nil {
		t.Fatal(err)
	}
	allPrivate(t, data)

	// Afterwards somebody shares it on purpose, or by mistake.
	privatetest.Share(t, data)
	err := Directory(data)
	if !errors.Is(err, ErrNotPrivate) {
		t.Fatalf("shared again: %v", err)
	}
	follow(t, err)
	if err := Directory(data); err != nil {
		t.Fatal(err)
	}
	allPrivate(t, data)
	put(t, filepath.Join(data, "instance", "data.db")) // still ours
	if err := os.RemoveAll(data); err != nil {
		t.Error(err)
	}
}

func TestCommandForFile(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "with space", "key.pem")
	put(t, path)
	privatetest.Share(t, filepath.Dir(path))
	privatetest.Share(t, path)
	err := Check(path)
	if !errors.Is(err, ErrNotPrivate) {
		t.Fatal(err)
	}
	follow(t, err)
	if err := Check(path); err != nil {
		t.Error(err)
	}
	put(t, path)
}

// administrator skips a test for users without these rights, but not in CI.
func administrator(t *testing.T) {
	t.Helper()
	if !windows.GetCurrentProcessToken().IsElevated() {
		if os.Getenv("CI") != "" {
			t.Fatal("CI does not run as administrator any more")
		}
		t.Skip("needs an administrator")
	}
}

func TestOtherOwner(t *testing.T) {
	t.Parallel()
	administrator(t)
	data := filepath.Join(t.TempDir(), "data")
	file := filepath.Join(data, "instance", "data.db")
	put(t, file)
	for _, path := range []string{file, data} {
		const guests = "*S-1-5-32-546"
		if err := shell(`icacls "` + path + `" /setowner "` + guests + `"`); err != nil {
			t.Fatal(err)
		}
		for _, err := range []error{Check(path), Directory(data)} {
			if !errors.Is(err, ErrNotPrivate) || !strings.Contains(err.Error(), "another user") {
				t.Errorf("%s: %v", path, err)
			}
		}
		follow(t, Check(path))
		if err := Check(path); err != nil {
			t.Error(err)
		}
	}
	if err := Directory(data); err != nil {
		t.Error(err)
	}
}

func TestWithoutList(t *testing.T) {
	t.Parallel()
	data := filepath.Join(t.TempDir(), "data")
	file := filepath.Join(data, "a")
	put(t, file)
	for _, path := range []string{file, data} {
		if err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, nil, nil); err != nil {
			t.Fatal(err)
		}
		if err := Check(path); !errors.Is(err, ErrNotPrivate) {
			t.Errorf("%s without a list: %v", path, err)
		}
	}
}

// TestDiskWithoutRights uses a small disk with FAT, like a USB stick. The disk
// stays connected, so this runs only where nobody works.
func TestDiskWithoutRights(t *testing.T) {
	if os.Getenv("CI") == "" {
		t.Skip("only in CI")
	}
	t.Parallel()
	place, err := os.MkdirTemp("", "disk-*")
	if err != nil {
		t.Fatal(err)
	}
	mount := filepath.Join(place, "mount")
	script := filepath.Join(place, "script")
	put(t, script)
	if err := os.Mkdir(mount, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(script, []byte(strings.Join([]string{`create vdisk file="` + filepath.Join(place, "disk.vhd") + `" maximum=64`,
		"attach vdisk", "create partition primary", "format fs=fat32 quick", `assign mount="` + mount + `"`}, "\r\n")+"\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := shell(`diskpart /s "` + script + `"`); err != nil {
		t.Fatal(err)
	}

	data := filepath.Join(mount, "data")
	put(t, filepath.Join(data, "instance", "data.db"))
	if err := Directory(data); !errors.Is(err, ErrNotPrivate) || !strings.Contains(err.Error(), "NTFS") {
		t.Errorf("data directory: %v", err)
	}
	if _, err := Read(filepath.Join(data, "instance", "data.db"), 100); !errors.Is(err, ErrNotPrivate) || !strings.Contains(err.Error(), "NTFS") {
		t.Errorf("secret file: %v", err)
	}
	// Backups are encrypted, and such disks are common for them.
	f, err := Create(filepath.Join(mount, "a.backup"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteString("content")
	if err := errors.Join(err, f.Sync(), f.Close()); err != nil {
		t.Error(err)
	}
}
