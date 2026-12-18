//go:build unix

package instance

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

// lockFile takes a lock that the system releases when the process ends.
func lockFile(f *os.File) error {
	err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
	if errors.Is(err, unix.EWOULDBLOCK) {
		return ErrInUse
	}
	return err
}

// checkPrivate refuses a directory that other users can enter.
func checkPrivate(info os.FileInfo) error {
	if info.Mode().Perm()&0o077 != 0 {
		return ErrNotPrivate
	}
	return nil
}

// syncDir makes a rename durable.
func syncDir(path string) error {
	d, err := os.Open(path)
	if err != nil {
		return err
	}
	return errors.Join(d.Sync(), d.Close())
}

// RestrictFileModes makes every file this process creates private. The SQLite
// driver would otherwise create its log with the default mode.
func RestrictFileModes() { unix.Umask(0o077) }
