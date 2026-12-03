package game

import "testing"

// A full per-player table loses the entries of players who are not live, not everybody's.
func TestCapXuidMapKeepsLivePlayers(t *testing.T) {
	m := map[uint64]string{1: "a", 2: "b", 3: "c"}
	capXuidMap(&m, map[uint64]bool{2: true})
	if len(m) != 1 || m[2] != "b" {
		t.Fatalf("after the cap: %v, want only the live player 2", m)
	}
	all := map[uint64]string{1: "a", 2: "b"}
	capXuidMap(&all, map[uint64]bool{1: true, 2: true})
	if len(all) != 0 {
		t.Fatalf("every entry live: %v, want the table emptied", all)
	}
}
