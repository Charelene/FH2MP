package auth

import (
	"crypto/sha256"
	"encoding/binary"
	"math/big"
	"testing"
)

// PowOK agrees with the big-integer form it replaced for every difficulty, and out-of-range difficulties neither panic nor pass by accident.
func TestPowOKMatchesTheShiftForm(t *testing.T) {
	raw, pk := []byte("challenge"), []byte("pubkey")
	for c := uint64(0); c < 3000; c++ {
		buf := append(append(append([]byte(nil), raw...), pk...), 0, 0, 0, 0, 0, 0, 0, 0)
		binary.BigEndian.PutUint64(buf[len(buf)-8:], c)
		h := sha256.Sum256(buf)
		n := new(big.Int).SetBytes(h[:])
		for bits := 0; bits <= 256; bits += 1 + int(c%3) {
			want := new(big.Int).Rsh(n, uint(256-bits)).Sign() == 0
			if got := PowOK(raw, pk, c, bits); got != want {
				t.Fatalf("counter %d bits %d: %v, want %v", c, bits, got, want)
			}
		}
	}
	if PowOK(raw, pk, 1, 300) {
		t.Fatal("more than 256 bits passed")
	}
	if !PowOK(raw, pk, 1, -5) {
		t.Fatal("a negative difficulty failed")
	}
}
