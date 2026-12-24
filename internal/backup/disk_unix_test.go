//go:build unix

package backup

import "golang.org/x/sys/unix"

// What this system answers.
const (
	errDiskFull       = unix.ENOSPC
	errWriteProtected = unix.EROFS
)
