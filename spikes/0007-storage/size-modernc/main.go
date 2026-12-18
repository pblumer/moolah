// Command size-modernc opens an in-memory database and reports time and memory.
package main

import (
	"database/sql"
	"fmt"
	"runtime"
	"time"

	_ "modernc.org/sqlite"
	_ "modernc.org/sqlite/vfs/xts"
)

func main() {
	start := time.Now()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		panic(err)
	}
	if _, err := db.Exec("CREATE TABLE t(x); INSERT INTO t VALUES (1)"); err != nil {
		panic(err)
	}
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	fmt.Printf("first statement after %s, %d KiB obtained from the OS\n", time.Since(start).Round(10*time.Microsecond), m.Sys/1024)
}
