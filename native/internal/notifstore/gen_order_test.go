package notifstore

import (
	"testing"

	"fh2mp/internal/db"
	"fh2mp/internal/dbtest"
)

func TestGenerationAdvancesOnlyAfterMutation(t *testing.T) {
	d, err := db.Open(dbtest.New(t, ""))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	s := New(d)
	g0 := s.Generation()
	// Deleting a missing notification must not spuriously advance generation.
	if deleted, err := s.Delete(999999); err != nil || deleted {
		t.Fatalf("Delete missing: %v %v", deleted, err)
	}
	if s.Generation() != g0 {
		t.Fatalf("generation changed on no-op Delete: %d -> %d", g0, s.Generation())
	}
	n, err := s.Add("hi", "", 0x602, nil, 5, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	g1 := s.Generation()
	if g1 <= g0 {
		t.Fatalf("generation did not advance on Add: %d -> %d", g0, g1)
	}
	if err := s.MarkRead(5, n.ID); err != nil {
		t.Fatal(err)
	}
	g2 := s.Generation()
	if g2 <= g1 {
		t.Fatalf("generation did not advance on MarkRead: %d -> %d", g1, g2)
	}
	// Repeating MarkRead is a no-op.
	if err := s.MarkRead(5, n.ID); err != nil {
		t.Fatal(err)
	}
	if s.Generation() != g2 {
		t.Fatalf("generation advanced on repeat MarkRead: %d -> %d", g2, s.Generation())
	}
}
