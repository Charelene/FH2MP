package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os/exec"
	"strings"
)

// hmacMessage is what the shim's UDP ticket MAC signs in test_sha256.sh ("fh2mp udp ticket v1").
const hmacMessage = "fh2mp udp ticket v1"

// hmacLongKey is the 86-byte key test_sha256.sh has always used: longer than the 64-byte block, so HMAC hashes it before use.
const hmacLongKey = "fh2.0123456789abcdefghijklmnopqrstuvwxyz0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJ"

type hmacCase struct{ key, msg string }

// hmacCases are the keys the check runs: the two the Python check used (1 byte, 86 bytes), and the lengths around the block size, where the C
// code decides whether to hash the key (0 is the empty key, 64 is the last key used as it is, 65 the first one hashed).
func hmacCases() []hmacCase {
	cases := []hmacCase{{"k", hmacMessage}, {hmacLongKey, hmacMessage}}
	for _, n := range []int{0, 63, 64, 65} {
		cases = append(cases, hmacCase{hmacLongKey[:n], hmacMessage})
	}
	return cases
}

// referenceHMAC is HMAC-SHA-256 of msg under key from crypto/hmac, as 64 lower-case hex digits: what the C helper prints.
func referenceHMAC(key, msg string) string {
	m := hmac.New(sha256.New, []byte(key))
	m.Write([]byte(msg))
	return hex.EncodeToString(m.Sum(nil))
}

// checkHMAC asks run (the C helper) for the digest of every case and compares it with referenceHMAC. It returns the number of cases that held,
// or the first that did not.
func checkHMAC(run func(key, msg string) (string, error)) (int, error) {
	for i, c := range hmacCases() {
		got, err := run(c.key, c.msg)
		if err != nil {
			return i, fmt.Errorf("hmac of a %d-byte key: %v", len(c.key), err)
		}
		if want := referenceHMAC(c.key, c.msg); got != want {
			return i, fmt.Errorf("hmac mismatch for a %d-byte key: C gave %s, crypto/hmac %s", len(c.key), got, want)
		}
	}
	return len(hmacCases()), nil
}

// runHMACHelper runs the compiled C helper as `helper KEY MESSAGE`, which prints the digest.
func runHMACHelper(helper string) func(key, msg string) (string, error) {
	return func(key, msg string) (string, error) {
		out, err := exec.Command(helper, key, msg).Output()
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(string(out)), nil // a Windows stdout ends the line with CR LF
	}
}
