//go:build unix

package privatefile

import (
	"fmt"
	"os"
)

func check(f *os.File) error {
	info, err := f.Stat()
	if err != nil || info.Mode().Perm()&0o077 == 0 {
		return err
	}
	mode := "600"
	if info.IsDir() {
		mode = "700"
	}
	return fmt.Errorf("%s: %w; restrict it with: chmod %s", f.Name(), ErrNotPrivate, mode)
}

func create(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
}

func directory(path string) error { return Check(path) }
