// Package privatetest helps to test that files which others can read are refused.
package privatetest

import (
	"os"
	"testing"
)

// Share lets all users of the computer read a file or directory.
func Share(t testing.TB, path string) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := share(path, info); err != nil {
		t.Fatal(err)
	}
}
