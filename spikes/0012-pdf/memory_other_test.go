//go:build !linux

package spike

import "os"

func memory(*os.ProcessState) int64 { return 0 }
