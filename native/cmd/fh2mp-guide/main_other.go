//go:build !windows

package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Fprintln(os.Stderr, "fh2mp-guide: Windows only (it also runs under Wine/Proton as a Windows program)")
	os.Exit(2)
}
