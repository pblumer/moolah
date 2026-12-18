// Package buildinfo holds values injected by the linker at build time.
package buildinfo

import (
	"fmt"
	"runtime"
)

// Set with -ldflags "-X ..."; see the Makefile.
var (
	Version = "dev"
	Commit  = "unknown"
	Date    = "unknown"
)

// String describes the build on one line.
func String() string {
	return fmt.Sprintf("%s (commit %s, %s, %s, %s/%s)",
		Version, Commit, Date, runtime.Version(), runtime.GOOS, runtime.GOARCH)
}
