package backup

import (
	"errors"
	"strings"

	"golang.org/x/sys/windows"
)

func diskFull(err error) bool {
	return errors.Is(err, windows.ERROR_DISK_FULL) || errors.Is(err, windows.ERROR_HANDLE_DISK_FULL)
}

func writeProtected(err error) bool { return errors.Is(err, windows.ERROR_WRITE_PROTECT) }

// sameDisk recognizes the same volume. Two volumes of one disk look like two
// disks, so false means only that it is not known.
func sameDisk(a, b string) bool {
	x, y := volume(a), volume(b)
	return x != "" && strings.EqualFold(x, y)
}

func volume(path string) string {
	from, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return ""
	}
	buffer := make([]uint16, windows.MAX_PATH+1)
	if windows.GetVolumePathName(from, &buffer[0], uint32(len(buffer))) != nil {
		return ""
	}
	return windows.UTF16ToString(buffer)
}
