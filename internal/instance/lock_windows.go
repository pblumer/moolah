package instance

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

// lockFile takes a lock that the system releases when the process ends.
func lockFile(f *os.File) error {
	err := windows.LockFileEx(windows.Handle(f.Fd()),
		windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, new(windows.Overlapped))
	if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
		return ErrInUse
	}
	return err
}

// checkPrivate does nothing: access is inherited from the user's profile, and
// file modes say nothing about it here.
func checkPrivate(os.FileInfo) error { return nil }

// syncDir does nothing: directories cannot be flushed this way on Windows.
func syncDir(string) error { return nil }

// RestrictFileModes does nothing on Windows; see checkPrivate.
func RestrictFileModes() {}
