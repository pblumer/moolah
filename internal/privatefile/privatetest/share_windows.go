package privatetest

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

func share(path string, info os.FileInfo) error {
	everybody := "*S-1-1-0:"
	if info.IsDir() {
		everybody += "(OI)(CI)"
	}
	if out, err := exec.Command(filepath.Join(os.Getenv("SYSTEMROOT"), "System32", "icacls.exe"), path, "/grant", everybody+"RX").CombinedOutput(); err != nil {
		return fmt.Errorf("%w: %s", err, out)
	}
	return nil
}
