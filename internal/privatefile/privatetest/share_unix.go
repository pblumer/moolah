//go:build unix

package privatetest

import "os"

func share(path string, info os.FileInfo) error {
	mode := os.FileMode(0o644)
	if info.IsDir() {
		mode = 0o755
	}
	return os.Chmod(path, mode)
}
