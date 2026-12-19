package pdftext

import (
	"encoding/json"
	"io"
	"os"
	"runtime/debug"
	"runtime/metrics"
	"time"
)

const (
	exitFailed = 1
	exitLimit  = 3
)

// RunIfAsked reads a file from the standard input and ends the process, if
// Read started it for that. Call it before anything else.
func RunIfAsked() {
	if len(os.Args) != 2 || os.Args[1] != command {
		return
	}
	time.AfterFunc(maxTime, func() { os.Exit(exitLimit) })
	go watchMemory()
	debug.SetMaxStack(64 << 20)
	data, err := io.ReadAll(io.LimitReader(os.Stdin, MaxBytes+1))
	if err != nil || len(data) > MaxBytes {
		os.Exit(exitFailed)
	}
	if err := json.NewEncoder(os.Stdout).Encode(extract(data)); err != nil {
		os.Exit(exitFailed)
	}
	os.Exit(0)
}

func watchMemory() {
	sample := []metrics.Sample{{Name: "/memory/classes/total:bytes"}, {Name: "/memory/classes/heap/released:bytes"}}
	for {
		metrics.Read(sample)
		if sample[0].Value.Uint64()-sample[1].Value.Uint64() > maxMemory {
			os.Exit(exitLimit)
		}
		time.Sleep(2 * time.Millisecond)
	}
}
