//go:build unix

package backup

import (
	"errors"

	"golang.org/x/sys/unix"
)

func diskFull(err error) bool { return errors.Is(err, unix.ENOSPC) || errors.Is(err, unix.EDQUOT) }

func writeProtected(err error) bool { return errors.Is(err, unix.EROFS) }

// sameDisk recognizes the same file system. Two partitions of one disk look
// like two disks, so false means only that it is not known.
func sameDisk(a, b string) bool {
	var x, y unix.Stat_t
	return unix.Stat(a, &x) == nil && unix.Stat(b, &y) == nil && x.Dev == y.Dev
}
