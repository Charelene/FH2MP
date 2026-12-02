// Command shimcheck makes the reference values the shim's C checks compare against. test_sha256.sh, test_inflate.sh, test_gamedb_keep.sh and
// test_gamedb_files.sh used to compute them with Python; here every expected value comes from something other than the C code under test:
// crypto/hmac and crypto/sha256, compress/flate and archive/zip, and the SQLite driver of this module.
//
//	shimcheck hmac HELPER                    HMAC-SHA-256 of the C helper against crypto/hmac
//	shimcheck inflate HELPER [STATEFLOW.ZIP] the C inflater against streams made by compress/flate and by a fixed-Huffman writer (deflate_fixed.go),
//	                                         and against streams it must refuse; with a zip, also global.xml from it
//	shimcheck gamedb-keep DIR                the SQLite files test_gamedb_keep.sh reads
//	shimcheck gamedb-files DIR FH2MP_MOD.C   the SQLite files and production.inc test_gamedb_files.sh reads
//
// HELPER is the program the shell test compiled from the shim's source (see the scripts). Exit status: 0 when every case holds, 1 when one does
// not (the first that failed is named on stderr), 2 for a wrong command line.
package main

import (
	"fmt"
	"os"
)

const usage = `usage: shimcheck hmac HELPER
       shimcheck inflate HELPER [STATEFLOW.ZIP]
       shimcheck gamedb-keep DIR
       shimcheck gamedb-files DIR FH2MP_MOD.C`

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, usage)
		return 2
	}
	var err error
	switch cmd, rest := args[0], args[1:]; {
	case cmd == "hmac" && len(rest) == 1:
		var n int
		if n, err = checkHMAC(runHMACHelper(rest[0])); err == nil {
			fmt.Printf("hmac: ok (%d keys)\n", n)
		}
	case cmd == "inflate" && (len(rest) == 1 || len(rest) == 2):
		zipPath := ""
		if len(rest) == 2 {
			zipPath = rest[1]
		}
		err = inflateMain(rest[0], zipPath)
	case cmd == "gamedb-keep" && len(rest) == 1:
		err = writeKeepFixtures(rest[0])
	case cmd == "gamedb-files" && len(rest) == 2:
		err = writeFilesFixtures(rest[0], rest[1])
	default:
		fmt.Fprintln(os.Stderr, usage)
		return 2
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "shimcheck:", err)
		return 1
	}
	return 0
}
