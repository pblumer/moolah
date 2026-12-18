// Command size-none is the baseline for the binary size comparison.
package main

import (
	"database/sql"
	"fmt"
)

func main() { fmt.Println(len(sql.Drivers())) }
