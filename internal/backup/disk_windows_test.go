package backup

import "golang.org/x/sys/windows"

// What this system answers.
const (
	errDiskFull       = windows.ERROR_DISK_FULL
	errWriteProtected = windows.ERROR_WRITE_PROTECT
)
