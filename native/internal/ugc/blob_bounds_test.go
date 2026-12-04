package ugc

import (
	"math"
	"testing"

	"fh2mp/internal/db"
	"fh2mp/internal/dbtest"
)

func TestBlobWriteAndReadBounds(t *testing.T) {
	d, err := db.Open(dbtest.New(t, ""))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	s := New(d)
	blobID, err := s.BlobCreate(1, "bounds.bin", 16)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.BlobWrite(blobID, -4, []byte("abcd"), 1, nil); err == nil {
		t.Fatal("negative offset accepted")
	}
	if _, _, err := s.BlobWrite(blobID, math.MaxInt64-1, []byte("abcd"), 1, nil); err == nil {
		t.Fatal("overflowing offset accepted")
	}
	if _, _, err := s.BlobWrite(blobID, 0, []byte("0123456789abcdef"), 1, nil); err != nil {
		t.Fatal(err)
	}
	c, err := s.BlobRead(blobID, 4, -10)
	if err != nil || string(c.Data) != "456789abcdef" || !c.Last {
		t.Fatalf("negative size BlobRead: %+v %v", c, err)
	}
	c, err = s.BlobRead(blobID, 4, math.MaxInt64)
	if err != nil || string(c.Data) != "456789abcdef" || !c.Last {
		t.Fatalf("MaxInt64 size BlobRead: %+v %v", c, err)
	}
}
