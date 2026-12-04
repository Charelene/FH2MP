package ugc

import (
	"bytes"
	"testing"

	"fh2mp/internal/db"
	"fh2mp/internal/dbtest"
)

// The chunk that completes a blob is converted and compressed outside the write lock, then stored; Recompress packs only the rows still raw.
func TestBlobCompletionAndRecompressOutsideTheLock(t *testing.T) {
	d, err := db.Open(dbtest.New(t, ""))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if _, err := d.Exec("INSERT INTO players (xuid, gamertag, first_seen, last_seen) VALUES (?,?,?,?)", 100, "Alice", 1.0, 1.0); err != nil {
		t.Fatal(err)
	}
	s := New(d)
	payload := bytes.Repeat([]byte("livery data "), 4000)
	id, err := s.BlobCreate(100, "a.bin", int64(len(payload)))
	if err != nil {
		t.Fatal(err)
	}
	half := len(payload) / 2
	if n, ok, err := s.BlobWrite(id, 0, payload[:half], 100, nil); err != nil || !ok || n != int64(half) {
		t.Fatalf("first chunk: %d %v %v", n, ok, err)
	}
	finished := append([]byte("converted:"), payload...)
	if n, ok, err := s.BlobWrite(id, int64(half), payload[half:], 100, func(b []byte) []byte {
		if !bytes.Equal(b, payload) {
			t.Error("finish got a blob that is not the uploaded one")
		}
		return finished
	}); err != nil || !ok || n != int64(len(payload)) {
		t.Fatalf("last chunk: %d %v %v", n, ok, err)
	}
	r, err := d.One("SELECT data, total_size, received FROM ugc_blobs WHERE id=?", id)
	if err != nil {
		t.Fatal(err)
	}
	raw := r.Bytes("data")
	if len(raw) < 4 || !bytes.Equal(raw[:3], Magic) || raw[3] != 1 {
		t.Fatalf("the completed blob is not stored packed (codec byte %v)", raw[:4])
	}
	got, err := Unpack(raw)
	if err != nil || !bytes.Equal(got, finished) || r.Int("total_size") != int64(len(finished)) || r.Int("received") != int64(len(finished)) {
		t.Fatalf("stored %d bytes (%v), total %d, received %d; want the %d converted bytes", len(got), err, r.Int("total_size"), r.Int("received"), len(finished))
	}
	// a repeated last chunk is answered from the stored blob
	if n, ok, err := s.BlobWrite(id, int64(half), payload[half:], 100, func(b []byte) []byte { t.Error("converted twice"); return b }); err != nil || !ok || n != int64(len(finished)) {
		t.Fatalf("repeated last chunk: %d %v %v", n, ok, err)
	}

	// one raw row (as stored before packing) and the packed one: Recompress rewrites only the raw one
	rawID, err := s.BlobCreate(100, "b.bin", 3)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec("UPDATE ugc_blobs SET data=?, received=3 WHERE id=?", bytes.Repeat([]byte("z"), 5000), rawID); err != nil {
		t.Fatal(err)
	}
	before, after, err := s.Recompress()
	if err != nil || before != 5000 || after <= 0 || after >= before {
		t.Fatalf("Recompress: %d -> %d bytes, %v; want the one raw row of 5000 bytes, smaller after", before, after, err)
	}
	r, _ = d.One("SELECT data FROM ugc_blobs WHERE id=?", rawID)
	if got, err := Unpack(r.Bytes("data")); err != nil || !bytes.Equal(got, bytes.Repeat([]byte("z"), 5000)) {
		t.Fatalf("the recompressed row reads back as %d bytes (%v)", len(got), err)
	}
	if b2, _, err := s.Recompress(); err != nil || b2 != 0 {
		t.Fatalf("a second Recompress rewrote %d bytes (%v), want none", b2, err)
	}
}
