package game

import (
	"math"
	"sort"
	"testing"

	"fh2mp/internal/parts"
	"fh2mp/internal/playersetup"
	"github.com/Charelene/encore-paddock/bits"
)

// Part policy "event": outside an event a setup with a part the catalog does not know goes on as the game made it (wheels, class, PI, tune all stay);
// inside an event only the offending slot goes back to the car's stock part and nothing else of the setup changes.
func TestPartPolicyEventResetsOnlyTheOffendingPartInAnEvent(t *testing.T) {
	old := PartPolicy
	PartPolicy = "event"
	defer func() { PartPolicy = old }()
	r, w, ev := lmRace(t, 2)
	p := r.peers[0]
	c := w.cat()
	ids := make([]int, 0, len(c.Choices))
	for id := range c.Choices {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	var stock []uint32
	for _, id := range ids {
		if _, rental := c.Rentals[id]; rental {
			continue
		}
		s, ok := parts.StockList(c.Parts, int64(id))
		if ok && len(parts.IntegrityErrors(c.Parts, s)) == 0 && c.Choices[id].PI > 0.2 && c.Choices[id].PI < 0.6 {
			stock = s
			break
		}
	}
	if stock == nil {
		t.Fatal("no stock car in the catalog")
	}
	bad := append([]uint32(nil), stock...)
	bad[12] = 987654321 // a part id no database has
	if len(parts.IntegrityErrors(c.Parts, bad)) == 0 {
		t.Fatal("the test part list is not flagged by the integrity check")
	}
	pv, err := playersetup.PartsValue(bad)
	if err != nil {
		t.Fatal(err)
	}
	vals := map[int]bits.Int{
		playersetup.Parts:      pv,
		81:                     bits.FromUint64(7),
		82:                     bits.FromUint64(uint64(math.Float32bits(1.05))),
		playersetup.WheelStyle: bits.FromUint64(5),
	}
	send := func() (bool, bool, map[int]playersetup.Field) {
		size, payload, err := playersetup.Encode(vals)
		if err != nil {
			t.Fatal(err)
		}
		viol, hide, size, payload := w.CheckParts(p, size, payload, 7)
		if hide {
			return viol, hide, nil
		}
		f, err := playersetup.Fields(size, payload)
		if err != nil {
			t.Fatal(err)
		}
		return viol, hide, f
	}
	check := func(what string, f map[int]playersetup.Field, wantSlot12 uint32) {
		t.Helper()
		if got := playersetup.PartWords(f[playersetup.Parts].Value); got[12] != wantSlot12 {
			t.Fatalf("%s: slot 12 is %d, want %d", what, got[12], wantSlot12)
		}
		if got := f[81].Value.Uint64(); got != 7 {
			t.Fatalf("%s: class %d, want the game's own 7", what, got)
		}
		if got := math.Float32frombits(uint32(f[82].Value.Uint64())); math.Abs(float64(got)-1.05) > 1e-6 {
			t.Fatalf("%s: PI %v, want the game's own 1.05", what, got)
		}
		if got := f[playersetup.WheelStyle].Value.Uint64(); got != 5 {
			t.Fatalf("%s: wheel style %d, want 5", what, got)
		}
	}

	w.Event = nil
	viol, hide, f := send()
	if viol || hide {
		t.Fatalf("outside an event: violation=%v withheld=%v, want the setup left alone", viol, hide)
	}
	check("outside an event", f, 987654321)
	if p.PartsRepairCar != nil {
		t.Fatal("outside an event the car was marked repaired")
	}

	w.Event = ev
	viol, hide, f = send()
	if !viol || hide {
		t.Fatalf("in an event: violation=%v withheld=%v, want repaired and relayed", viol, hide)
	}
	check("in an event", f, stock[12])
	if p.PartsRepairCar != nil {
		t.Fatal("the event repair marked the car repaired for good")
	}

	w.ModdedCars = true // the leader picked Allowed on the Modded cars row in Free Roam
	viol, hide, f = send()
	if viol || hide {
		t.Fatalf("modded cars allowed: violation=%v withheld=%v, want the setup left alone", viol, hide)
	}
	check("modded cars allowed", f, 987654321)
	w.ModdedCars = false

	w.Event = nil
	_, _, f = send()
	check("after the event", f, 987654321)

	w.Roadtrip = true // a Road Trip is one long event: always
	viol, hide, f = send()
	if !viol || hide {
		t.Fatalf("in a Road Trip: violation=%v withheld=%v, want repaired and relayed", viol, hide)
	}
	check("in a Road Trip", f, stock[12])
	w.Roadtrip = false
}
