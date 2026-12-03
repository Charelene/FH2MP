package pngtool

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"testing"
)

// A chunk whose CRC does not match, or a row with a filter type above 4, is refused (they used to be read as if valid).
func TestDecodeRefusesBadCRCAndFilter(t *testing.T) {
	good := Encode(2, 2, 3, [][]byte{{1, 2, 3, 4, 5, 6}, {7, 8, 9, 10, 11, 12}})
	if _, err := Decode(good, MaxDim); err != nil {
		t.Fatalf("our own PNG: %v", err)
	}
	if _, err := Decode(append(append([]byte(nil), good...), make([]byte, 4096)...), MaxDim); err != nil {
		t.Fatalf("padding after IEND: %v", err) // not part of the picture, and not read
	}
	bad := append([]byte(nil), good...)
	bad[8+8+13]++ // IHDR's CRC
	if _, err := Decode(bad, MaxDim); err == nil {
		t.Fatal("a broken CRC was accepted")
	}

	// the same picture with filter type 7 on its first row
	var raw bytes.Buffer
	raw.Write([]byte{7, 1, 2, 3, 4, 5, 6, 0, 7, 8, 9, 10, 11, 12})
	var z bytes.Buffer
	zw := zlib.NewWriter(&z)
	zw.Write(raw.Bytes())
	zw.Close()
	var out bytes.Buffer
	out.Write(sig)
	hd := make([]byte, 13)
	binary.BigEndian.PutUint32(hd, 2)
	binary.BigEndian.PutUint32(hd[4:], 2)
	hd[8], hd[9] = 8, 2
	chunk(&out, "IHDR", hd)
	chunk(&out, "IDAT", z.Bytes())
	chunk(&out, "IEND", nil)
	if _, err := Decode(out.Bytes(), MaxDim); err == nil {
		t.Fatal("filter type 7 was accepted")
	}
}
