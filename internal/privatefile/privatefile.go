// Package privatefile keeps files and directories away from other users of the
// computer: it creates them with access for the user only, and refuses those
// that others can access.
//
// Whoever administers the computer can read everything anyway: root, or the
// administrators and the system on Windows.
package privatefile

import (
	"errors"
	"fmt"
	"io"
	"os"
)

// ErrNotPrivate means that other users can access a file or directory.
var ErrNotPrivate = errors.New("other users can access it")

// Read returns the content of a file of at most limit bytes that holds a secret.
func Read(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if info.Mode().IsRegular() {
		if err := check(f); err != nil {
			return nil, err
		}
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%s is too large for a secret", path)
	}
	return data, nil
}

// Check returns an error with ErrNotPrivate if other users can access a file
// or directory.
func Check(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	return errors.Join(check(f), f.Close())
}

// Create makes a new file for writing that is private, whatever the directory
// allows. It never opens an existing one.
func Create(path string) (*os.File, error) { return create(path) }

// Directory makes sure that a directory of this program is private.
//
// Elsewhere the program refuses a directory that others can access. On Windows
// a directory gets its access rights from where it is, so this sets rights of
// its own once, and refuses only those that somebody changed afterwards.
func Directory(path string) error { return directory(path) }
