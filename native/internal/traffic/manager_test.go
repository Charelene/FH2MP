package traffic

import "testing"

type noopOut struct{}

func (noopOut) Add(Key, *Car)     {}
func (noopOut) Remove(Key, int)   {}
func (noopOut) Granted(Key, int)  {}
func (noopOut) Canceled(Key, int) {}
func (noopOut) Withdrawn(Key)     {}
func (noopOut) Take(Key, int)     {}
func (noopOut) Drop(Key, int)     {}
func (noopOut) Denied(Key, int)   {}

func TestManagerNoEvictNoPanicAndRequestBounded(t *testing.T) {
	m := NewManager(noopOut{})
	p1 := m.Join(1)
	p2 := m.Join(2)
	p1.Universe = 1
	p2.Universe = 1
	pos1 := [3]float64{0, 0, 0}
	pos2 := [3]float64{1, 0, 0}
	p1.Pos = &pos1
	p2.Pos = &pos2
	p1.Models = map[int]int{101: 0, 102: 0}
	p2.Models = map[int]int{101: 0, 102: 0}

	// Repeated requests from one player must deduplicate and clamp to HardCap.
	for i := 0; i < 50; i++ {
		m.Request(1, 254)
	}
	if got := len(m.requests[1]); got != 1 {
		t.Fatalf("queued %d requests for one player, want 1", got)
	}
	if got := m.requests[1][0].count; got != HardCap {
		t.Fatalf("request count %d, want clamped to HardCap %d", got, HardCap)
	}

	// Fill p1 to HardCap with cars that have nil Pos so farthest(p1) returns ok=false,
	// then place another player's car within radius so updateHolders hits the eviction branch.
	for i := 0; i < HardCap; i++ {
		c := &Car{VID: i + 1, Model: 101, Universe: 1, Owner: 1, Pos: nil}
		m.Cars.Set(c.VID, c)
		m.hold(p1, c)
	}
	nearPos := [3]float64{5, 0, 0}
	near := &Car{VID: 99, Model: 101, Universe: 1, Owner: 2, Pos: &nearPos}
	m.Cars.Set(near.VID, near)
	m.hold(p2, near)

	// Must not panic with "traffic: no car to evict".
	m.Tick(1000.0)
}
