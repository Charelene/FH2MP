package main

import (
	"crypto/sha256"
	"errors"
	"strings"
	"testing"
)

// crypto/hmac is the reference of the HMAC check, so it must give the published values: RFC 4231 test cases 1, 2, 6 and 7 (the last two use a
// key longer than the 64-byte block).
func TestReferenceHMACGivesRFC4231(t *testing.T) {
	for _, c := range []struct{ key, msg, want string }{
		{strings.Repeat("\x0b", 20), "Hi There", "b0344c61d8db38535ca8afceaf0bf12b881dc200c9833da726e9376c2e32cff7"},
		{"Jefe", "what do ya want for nothing?", "5bdcc146bf60754e6a042426089575c75a003f089d2739839dec58b964ec3843"},
		{strings.Repeat("\xaa", 131), "Test Using Larger Than Block-Size Key - Hash Key First", "60e431591ee0b67f0d8a26aacbf5b77f8e0bc6213728c5140546040f0ee37f54"},
		{strings.Repeat("\xaa", 131), "This is a test using a larger than block-size key and a larger than block-size data. The key needs to be hashed before being used by the HMAC algorithm.",
			"9b09ffa71b942fcb27635fbcd5b0e944bfdc63644f0713938a7f51535c3a35e2"},
	} {
		if got := referenceHMAC(c.key, c.msg); got != c.want {
			t.Errorf("HMAC of a %d-byte key and %q is %s, RFC 4231 says %s", len(c.key), c.msg, got, c.want)
		}
	}
}

func TestHMACCasesIncludeTheBlockSizeEdges(t *testing.T) {
	have := map[int]bool{}
	for _, c := range hmacCases() {
		have[len(c.key)] = true
	}
	for _, n := range []int{0, 1, 63, 64, 65, 86} {
		if !have[n] {
			t.Errorf("no case with a %d-byte key", n)
		}
	}
}

// A C helper that is right passes; one that hashes a 64-byte key (which HMAC uses as it is) is caught on that key and no other; one that gives
// a wrong digest or cannot be run is caught too. The check can fail.
func TestCheckHMACCatchesWhatIsWrong(t *testing.T) {
	right := func(key, msg string) (string, error) { return referenceHMAC(key, msg), nil }
	if n, err := checkHMAC(right); err != nil || n != len(hmacCases()) {
		t.Fatalf("a right helper: %d cases, %v", n, err)
	}
	hashesAt64 := func(key, msg string) (string, error) {
		if len(key) >= 64 {
			sum := sha256.Sum256([]byte(key))
			key = string(sum[:])
		}
		return referenceHMAC(key, msg), nil
	}
	// the same helper, hashing from 65 bytes on as the C code does, is right: the 64-byte key is what tells the two apart
	hashesAt65 := func(key, msg string) (string, error) {
		if len(key) > 64 {
			sum := sha256.Sum256([]byte(key))
			key = string(sum[:])
		}
		return referenceHMAC(key, msg), nil
	}
	if _, err := checkHMAC(hashesAt65); err != nil {
		t.Errorf("a helper that hashes keys over 64 bytes: %v", err)
	}
	if _, err := checkHMAC(hashesAt64); err == nil || !strings.Contains(err.Error(), "64-byte key") {
		t.Errorf("a helper that hashes a 64-byte key: %v", err)
	}
	wrong := func(key, msg string) (string, error) { return strings.Repeat("0", 64), nil }
	if _, err := checkHMAC(wrong); err == nil || !strings.Contains(err.Error(), "hmac mismatch") {
		t.Errorf("a helper that gives a wrong digest: %v", err)
	}
	broken := func(key, msg string) (string, error) { return "", errors.New("exit status 3") }
	if _, err := checkHMAC(broken); err == nil || !strings.Contains(err.Error(), "exit status 3") {
		t.Errorf("a helper that cannot run: %v", err)
	}
}
