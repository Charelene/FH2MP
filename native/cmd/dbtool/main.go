// Command dbtool opens (and so migrates) a database with the Go db package: dbtool <dsn>.
package main

import (
	"fmt"
	"os"

	"fh2mp/internal/db"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: dbtool <dsn>")
		os.Exit(2)
	}
	d, err := db.Open(os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer d.Close()
	r, err := d.One("select version from schema_version")
	if err != nil || r == nil {
		fmt.Fprintln(os.Stderr, "schema version not read:", err)
		os.Exit(1)
	}
	fmt.Println("go ok", r.IntAt(0))
}
