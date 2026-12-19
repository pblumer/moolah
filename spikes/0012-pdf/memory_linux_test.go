package spike

import (
	"os"
	"syscall"
)

func memory(s *os.ProcessState) int64 {
	if s == nil {
		return 0
	}
	return s.SysUsage().(*syscall.Rusage).Maxrss >> 10
}
