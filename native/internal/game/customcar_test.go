package game

import (
	"fmt"
	"math"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"fh2mp/internal/catalog"
	"fh2mp/internal/gameopts"
	"fh2mp/internal/netv2"
	"fh2mp/internal/parts"
	"fh2mp/internal/playersetup"
	"fh2mp/internal/pyrand"
	"github.com/Charelene/encore-paddock/bits"
)

// A car pack's own car (not in the game data, not a DLC car) drives in Free Roam but is refused by every event and by Road Trip, with a notice;
// a car from the game is not affected.
func TestCustomCarsDoNotRace(t *testing.T) {
	r := newLoadRig(t, 3)
	var mu sync.Mutex
	var sent []string
	r.w.Sinks.Notice = func(xuid uint64, text string, log func(string)) {
		mu.Lock()
		sent = append(sent, text)
		mu.Unlock()
	}
	cat := r.w.cat()
	stock := int64(-1)
	for id := range cat.KnownCars {
		if _, blocked := cat.Blocked[id]; !blocked {
			stock = int64(id)
			break
		}
	}
	if stock < 0 {
		t.Skip("the catalog has no obtainable car")
	}
	custom, own, other := r.peers[0], r.peers[1], r.peers[2]
	custom.ModelID, own.ModelID, other.ModelID = i64p(987654), i64p(stock), i64p(stock)
	for _, p := range r.peers {
		p.Choices = &Choices{true, 3, 0.7}
	}
	if r.w.CustomCar(own) || !r.w.CustomCar(custom) {
		t.Fatalf("CustomCar: stock car %d = %v, car 987654 = %v", stock, r.w.CustomCar(own), r.w.CustomCar(custom))
	}

	anyCar := gameopts.Rule{Class: 255}
	if r.w.EligibleForEvent(custom, &anyCar) {
		t.Fatal("a custom car was let into an open event")
	}
	if !r.w.EligibleForEvent(own, &anyCar) {
		t.Fatal("a car from the game was refused by an open event")
	}
	if r.count("owner 1 car 987654 is not in the game data (a car pack's own car); custom cars do not race in Road Trip, nor in an event whose leader did not allow modded cars") != 1 {
		t.Fatalf("no refusal line: %q", r.log)
	}
	deadline := time.Now().Add(time.Second)
	for {
		mu.Lock()
		n := len(sent)
		mu.Unlock()
		if n > 0 || time.Now().After(deadline) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	mu.Lock()
	if len(sent) != 1 || !strings.Contains(sent[0], "Modded cars can't race here") {
		t.Fatalf("notices %q", sent)
	}
	mu.Unlock()

	// Road Trip has no car rule: before, every car was let in.
	r.w.Roadtrip = true
	if r.w.EligibleForEvent(custom, nil) {
		t.Fatal("a custom car was let into Road Trip")
	}
	if !r.w.EligibleForEvent(own, nil) {
		t.Fatal("a car from the game was refused by Road Trip")
	}
	if !r.w.ValidateEventCars() {
		t.Fatal("the Road Trip race ended although two players drive cars from the game")
	}
	if r.in(custom) || !r.in(own) || !r.in(other) {
		t.Fatalf("Road Trip race participants after the car check: %s", owners(r.w.Event.People))
	}
}

// A refused Ready stays refused while the player still drives a custom car, even when its class/PI fit the event's rule after a car change.
func TestCustomCarRefusedReadyStaysRefused(t *testing.T) {
	r := newLoadRig(t, 2)
	r.w.Event = nil
	leader, custom := r.peers[0], r.peers[1]
	r.w.RaceRequestedAt = 990
	r.w.PendingRace = &PendingRace{Deadline: r.clk.t + RaceInviteSeconds, Leader: leader}
	custom.ModelID, custom.Choices = i64p(987654), &Choices{true, 3, 0.7}
	at := r.w.RaceRequestedAt
	custom.ReadyRetry = &at
	r.w.RetryRefusedReady(custom)
	if custom.ReadyRetry == nil || r.count("the refused Ready counts now") != 0 {
		t.Fatalf("a custom car's refused Ready was counted after a car change: %q", r.log)
	}
}

// The launcher names stand-ins for a car-pack player's custom cars (control "standins", closest stock car first): the first candidate the game
// data has, players can own and has a stock part list is used; the others see it instead of StandinCar.
func TestStandinsFromTheLauncher(t *testing.T) {
	r := newLoadRig(t, 1)
	cat := r.w.cat()
	good := int64(-1)
	for id := range cat.KnownCars {
		if _, blocked := cat.Blocked[id]; !blocked && int64(id) != StandinCar {
			if _, ok := parts.StockList(cat.Parts, int64(id)); ok {
				good = int64(id)
				break
			}
		}
	}
	if good < 0 {
		t.Skip("no obtainable car with a stock part list")
	}
	h := &Hub{Standins: map[uint64]map[int64]int64{}}
	h.catalogPtr.Store(cat)
	got, owned, notes := h.parseStandins(fmt.Sprintf("9024:987654/%d,9025:987655,x:1", good))
	if !owned[9024] || !owned[9025] || len(owned) != 2 {
		t.Fatalf("listed custom cars %v, want 9024 and 9025 (with or without a stand-in)", owned)
	}
	if len(got) != 1 || got[9024] != good || len(notes) != 3 || !strings.Contains(notes[1], "no usable candidate") || !strings.Contains(notes[2], "unreadable") {
		t.Fatalf("stand-ins %v, notes %q", got, notes)
	}
	p := r.peers[0]
	h.Standins[p.Xuid] = got
	r.w.Hub = h
	if s := r.w.standinFor(p, 9024); s != good {
		t.Fatalf("custom car 9024 shows as %d, want %d", s, good)
	}
	if s := r.w.standinFor(p, 9025); s != StandinCar {
		t.Fatalf("a custom car without a stand-in shows as %d, want the default %d", s, StandinCar)
	}
}

// The others' games draw the car named by the setup's Model value: a custom car's Model becomes its stand-in, as its part list does.
func TestStandinModel(t *testing.T) {
	r := newLoadRig(t, 1)
	p := r.peers[0]
	size, payload, err := playersetup.Encode(map[int]bits.Int{playersetup.Model: bits.FromUint64(9024)})
	if err != nil {
		t.Fatal(err)
	}
	f, err := playersetup.Fields(size, payload)
	if err != nil {
		t.Fatal(err)
	}
	read := func(pl bits.Int) uint64 {
		g, err := playersetup.Fields(size, pl)
		if err != nil {
			t.Fatal(err)
		}
		return g[playersetup.Model].Value.Uint64()
	}
	if got := read(r.w.standinModel(p, 9024, f, payload)); got != uint64(StandinCar) {
		t.Fatalf("Model %d without a stand-in, want %d", got, StandinCar)
	}
	r.w.Hub = &Hub{Standins: map[uint64]map[int64]int64{p.Xuid: {9024: 2045}}}
	if got := read(r.w.standinModel(p, 9024, f, payload)); got != 2045 {
		t.Fatalf("Model %d with the launcher's stand-in, want 2045", got)
	}
	r.w.Hub = nil // CheckParts refreshes the hub's catalog; without a hub the stand-in is StandinCar
	_, _, n, out := r.w.CheckParts(p, size, payload, 1)
	if n != size || read(out) != uint64(StandinCar) {
		t.Fatalf("a setup naming only custom model 9024 is relayed with Model %d", read(out))
	}
}

// A stand-in the launcher named gets the stand-in car's complete stock setup (parts, Model, UseStock, the custom car's paint and wheel style gone).
func TestStandinSetup(t *testing.T) {
	r := newLoadRig(t, 1)
	p := r.peers[0]
	cat := r.w.cat()
	good := int64(-1)
	for id := range cat.KnownCars {
		if _, blocked := cat.Blocked[id]; !blocked && int64(id) != StandinCar {
			if _, ok := parts.StockList(cat.Parts, int64(id)); ok {
				good = int64(id)
				break
			}
		}
	}
	if good < 0 {
		t.Skip("no obtainable car with a stock part list")
	}
	r.w.Hub = &Hub{Standins: map[uint64]map[int64]int64{p.Xuid: {9024: good}}}
	in := map[int]bits.Int{playersetup.Model: bits.FromUint64(9024), playersetup.WheelStyle: bits.FromUint64(7)}
	n, out, ok := r.w.standinSetup(p, 9024, in)
	if !ok {
		t.Fatal("no stand-in setup")
	}
	f, err := playersetup.Fields(n, out)
	if err != nil {
		t.Fatal(err)
	}
	stock, _ := parts.StockList(cat.Parts, good)
	words := playersetup.PartWords(f[playersetup.Parts].Value)
	if f[playersetup.Model].Value.Uint64() != uint64(good) || words[2] != stock[2] || f[playersetup.UseStock].Value.Uint64() != 1 {
		t.Fatalf("stand-in setup: Model %d body %d UseStock %d, want %d %d 1", f[playersetup.Model].Value.Uint64(), words[2], f[playersetup.UseStock].Value.Uint64(), good, stock[2])
	}
	if w, has := f[playersetup.WheelStyle]; has && !w.Value.IsZero() {
		t.Fatalf("the custom car's wheel style %d is still in the stand-in setup (the repair sends it as 0)", w.Value.Uint64())
	}
}

// The default stand-in (the placeholder car, no stand-in from the launcher) gets its stock setup too: the custom car's tune on the placeholder
// made its physics NaN on every other client (#454-#456). With StandinStock off the old path is kept: placeholder parts, the custom tune.
func TestPlaceholderStandinDropsTheCustomTune(t *testing.T) {
	r := newLoadRig(t, 1)
	p := r.peers[0]
	cat := r.w.cat()
	stand, ok := parts.StockList(cat.Parts, StandinCar)
	if !ok {
		t.Skip("the placeholder car has no stock part list in this catalog")
	}
	var custom []uint32
	for id := range cat.KnownCars {
		if s, ok := parts.StockList(cat.Parts, int64(id)); ok {
			custom = append([]uint32(nil), s...)
			break
		}
	}
	if custom == nil {
		t.Skip("no car with a stock part list")
	}
	custom[2] = 9024000 // a car pack's own body
	pv, err := playersetup.PartsValue(custom)
	if err != nil {
		t.Fatal(err)
	}
	const tune = 0x3f000000 // 0.5, a tune slider the custom car's owner set
	send := func() map[int]playersetup.Field {
		t.Helper()
		size, payload, err := playersetup.Encode(map[int]bits.Int{playersetup.Model: bits.FromUint64(9024), playersetup.Parts: pv, 108: bits.FromUint64(tune)})
		if err != nil {
			t.Fatal(err)
		}
		r.w.Hub = nil // without a hub the stand-in is StandinCar
		_, hide, n, out := r.w.CheckParts(p, size, payload, 1)
		if hide {
			t.Fatal("the custom car's setup was withheld")
		}
		f, err := playersetup.Fields(n, out)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	prev := StandinStock
	t.Cleanup(func() { StandinStock = prev })

	StandinStock = true
	f := send()
	words := playersetup.PartWords(f[playersetup.Parts].Value)
	if f[playersetup.Model].Value.Uint64() != uint64(StandinCar) || words[2] != stand[2] || f[playersetup.UseStock].Value.Uint64() != 1 ||
		f[108].Value.Uint64() != 0xBF800000 {
		t.Fatalf("placeholder setup: Model %d body %d UseStock %d tune %#x, want %d %d 1 0xbf800000", f[playersetup.Model].Value.Uint64(), words[2],
			f[playersetup.UseStock].Value.Uint64(), f[108].Value.Uint64(), StandinCar, stand[2])
	}

	StandinStock = false
	f = send()
	words = playersetup.PartWords(f[playersetup.Parts].Value)
	if f[playersetup.Model].Value.Uint64() != uint64(StandinCar) || words[2] != stand[2] || f[108].Value.Uint64() != tune {
		t.Fatalf("old placeholder path: Model %d body %d tune %#x, want %d %d %#x", f[playersetup.Model].Value.Uint64(), words[2], f[108].Value.Uint64(),
			StandinCar, stand[2], tune)
	}
}

// A custom car's setup goes to the others as its stand-in's, with the stand-in's catalog class and PI, but the owner's game is never told: it keeps
// its own car's values and later sends only the fields that change. After a change to a game car of the same class in the owner's game (the setup
// carries the PI, not the class), the server must still know the owner's class. Prod 2026-11-17: a class A car (PI 748) driven after a car pack's
// car was refused by every class A event as class C, the placeholder car's class.
func TestStandinClassDoesNotStick(t *testing.T) {
	if !StandinStock {
		t.Skip("FH2MP_STANDIN_STOCK=0: the placeholder keeps the custom car's setup")
	}
	r := newLoadRig(t, 1)
	r.w.Hub = nil // without a hub the stand-in is StandinCar
	p := r.peers[0]
	cat := r.w.cat()
	stand, ok := cat.Choices[int(StandinCar)]
	if !ok {
		t.Skip("the placeholder car has no class and PI in this catalog")
	}
	if _, ok := parts.StockList(cat.Parts, StandinCar); !ok {
		t.Skip("the placeholder car has no stock part list in this catalog")
	}
	own := int64(3) // the class the owner's game gives both cars: one the placeholder does not have
	if int64(stand.Class) == own {
		own = 4
	}
	ids := make([]int, 0, len(cat.Choices))
	for id := range cat.Choices {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	car, stock := int64(-1), []uint32(nil)
	for _, id := range ids {
		_, rental := cat.Rentals[id]
		_, blocked := cat.Blocked[id]
		if rental || blocked || int64(id) == StandinCar {
			continue
		}
		if s, ok := parts.StockList(cat.Parts, int64(id)); ok && len(parts.IntegrityErrors(cat.Parts, s)) == 0 {
			car, stock = int64(id), s
			break
		}
	}
	if car < 0 {
		t.Skip("no obtainable car with a clean stock part list")
	}
	custom := append([]uint32(nil), stock...)
	custom[2] = 9024000 // a car pack's own body
	partsValue := func(words []uint32) bits.Int {
		t.Helper()
		v, err := playersetup.PartsValue(words)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	pi := func(v float32) bits.Int { return bits.FromUint64(uint64(math.Float32bits(v))) }
	send := func(vals map[int]bits.Int) map[int]playersetup.Field {
		t.Helper()
		size, payload, err := playersetup.Encode(vals)
		if err != nil {
			t.Fatal(err)
		}
		_, hide, n, out := r.w.CheckParts(p, size, payload, 1)
		if hide {
			t.Fatalf("the setup was withheld; log: %q", r.log)
		}
		out = r.w.NotePlayerChoices(p, size, payload, n, out)
		f, err := playersetup.Fields(n, out)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	check := func(what string, wantPI float32) {
		t.Helper()
		if p.Choices == nil || !p.Choices.HasClass || p.Choices.Class != own || p.Choices.PI != float64(wantPI) {
			t.Fatalf("%s: server-side choices %+v, want class %d PI %v (the owner's game's)", what, p.Choices, own, wantPI)
		}
	}

	f := send(map[int]bits.Int{playersetup.Model: bits.FromUint64(9024), playersetup.Parts: partsValue(custom), 81: bits.FromUint64(uint64(own)), 82: pi(0.71)})
	if got := f[81].Value.Uint64(); got != uint64(stand.Class) {
		t.Fatalf("the others see the stand-in as class %d, want the placeholder's %d", got, stand.Class)
	}
	check("custom car", 0.71)

	send(map[int]bits.Int{playersetup.Model: bits.FromUint64(uint64(car)), playersetup.Parts: partsValue(stock), 82: pi(0.748)})
	check("game car of the same class, only its PI sent", 0.748)
	if ok, _ := r.w.carFitsEvent(p, &gameopts.Rule{Class: uint64(own)}); !ok {
		t.Fatalf("a class %s event refused the owner's class %s car %d; log: %q", classLetter(uint64(own)), classLetter(uint64(own)), car, r.log)
	}
}

// Part (a): a player whose game has every custom car the sender's launcher listed (the same car pack) gets the sender's object as it was sent;
// everyone else gets the stand-in version; both histories are kept, numbered alike, for players who join later.
func TestSamePackPlayersSeeTheRealCar(t *testing.T) {
	r := newLoadRig(t, 3)
	r.w.Event = nil
	sender, pack, plain := r.peers[0], r.peers[1], r.peers[2]
	for _, p := range r.peers {
		p.Entered = true
	}
	r.w.Hub = &Hub{CustomCars: map[uint64]map[int64]bool{sender.Xuid: {9024: true}, pack.Xuid: {9024: true, 9030: true}}}
	if !r.w.RealCarsFor(sender, pack) || r.w.RealCarsFor(sender, plain) || r.w.RealCarsFor(pack, sender) {
		t.Fatalf("RealCarsFor: same pack %v, no pack %v, a sender missing one of the receiver's cars %v (want true false false)",
			r.w.RealCarsFor(sender, pack), r.w.RealCarsFor(sender, plain), r.w.RealCarsFor(pack, sender))
	}
	standin, realP := bits.FromUint64(0x5a5a), bits.FromUint64(0x3c3c)
	r.w.rememberAndRelay(sender, netv2.MsgObjectUpdate, 1, 0, nil, 0, 16, standin, &relayVariant{16, realP})
	rb := netv2.RouterBits[1]
	msg := func(p bits.Int) netv2.Baked {
		return netv2.Bake(netv2.RelayObjectMessage(uint64(netv2.MsgObjectUpdate), 1, 0, uint64(sender.Owner), 0, 0, rb[0], rb[1], 16, p))
	}
	last := func(q *Peer) netv2.Baked {
		if len(q.Outbox) == 0 {
			t.Fatalf("owner %d got nothing", q.Owner)
		}
		return q.Outbox[len(q.Outbox)-1]
	}
	if got := last(pack); !reflect.DeepEqual(got, msg(realP)) {
		t.Fatal("the player with the same car pack did not get the real object")
	}
	if got := last(plain); !reflect.DeepEqual(got, msg(standin)) {
		t.Fatal("the player without the car pack did not get the stand-in")
	}
	// a later message without a stand-in goes to both histories alike
	r.w.rememberAndRelay(sender, netv2.MsgObjectUpdate, 1, 0, nil, 0, 16, bits.FromUint64(0x0f0f), nil)
	hist, _ := sender.Objs.Get(ObjKey{1, 0})
	real := sender.RealObjs[ObjKey{1, 0}]
	if len(hist) != 2 || len(real) != 2 || !real[0].Payload.Equal(realP) || !hist[0].Payload.Equal(standin) || !real[1].Payload.Equal(hist[1].Payload) {
		t.Fatalf("histories: %d stand-in entries, %d real entries", len(hist), len(real))
	}
}

// "standins <xuid> -" (the LSP, when the player's game runs the server's database again) forgets the player's list and stand-ins.
func TestStandinsForgotten(t *testing.T) {
	clk := &fakeClock{t: 1000.0}
	cat, err := catalog.Load()
	if err != nil {
		t.Fatal("the embedded catalog does not load:", err)
	}
	var lines []string
	hub, err := NewHub(HubConfig{Clock: clk, Rng: pyrand.New(1), Sock: &fakeSock{clk: clk}, Out: NewLogOut(func(s string) error { lines = append(lines, s); return nil }),
		Catalog: cat, CtlSend: func([]byte, Addr) {}, Sinks: &Sinks{}})
	if err != nil {
		t.Fatal(err)
	}
	hub.ControlText("standins 90000e961ddae 9024:0", nil)
	if !hub.CustomCars[0x90000e961ddae][9024] {
		t.Fatalf("the list was not stored: %v", hub.CustomCars)
	}
	hub.ControlText("standins 90000e961ddae -", nil)
	if _, ok := hub.CustomCars[0x90000e961ddae]; ok || len(hub.Standins[0x90000e961ddae]) != 0 {
		t.Fatalf("the list was not forgotten: %v %v", hub.CustomCars, hub.Standins)
	}
	if !strings.Contains(strings.Join(lines, ""), "stand-ins for 90000e961ddae forgotten") {
		t.Fatalf("no line says the list was forgotten: %q", lines)
	}
}

// A car players cannot get (a traffic car) drives in Free Roam under the default CarPolicy "events": it is relayed and its owner stays; events
// and Road Trip refuse it with a notice.
func TestTrafficCarsDriveButDoNotRace(t *testing.T) {
	old := CarPolicy
	CarPolicy = "events"
	defer func() { CarPolicy = old }()
	r := newLoadRig(t, 2)
	cat := r.w.cat()
	traffic := int64(-1)
	for id := range cat.Blocked {
		traffic = int64(id)
		break
	}
	if traffic < 0 {
		t.Skip("the catalog blocks no car")
	}
	var mu sync.Mutex
	var sent []string
	r.w.Sinks.Notice = func(xuid uint64, text string, log func(string)) { mu.Lock(); sent = append(sent, text); mu.Unlock() }
	p := r.peers[0]
	if hide := r.w.CarModelSeen(p, traffic); hide || p.KickReason != nil {
		t.Fatalf("a traffic car was withheld (%v) or its owner kicked (%v)", hide, p.KickReason)
	}
	p.Choices = &Choices{true, 3, 0.7}
	if r.w.EligibleForEvent(p, &gameopts.Rule{Class: 255}) {
		t.Fatal("a traffic car was let into an event")
	}
	r.w.Roadtrip = true
	if r.w.EligibleForEvent(p, nil) {
		t.Fatal("a traffic car was let into Road Trip")
	}
	if r.count("such cars do not race in events or Road Trip") != 2 || r.count("it drives in Free Roam, events and Road Trip refuse it") != 1 {
		t.Fatalf("log: %q", r.log)
	}
	deadline := time.Now().Add(time.Second)
	for {
		mu.Lock()
		n := len(sent)
		mu.Unlock()
		if n > 0 || time.Now().After(deadline) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(sent) == 0 || !strings.Contains(sent[0], "Traffic cars") {
		t.Fatalf("notices %q", sent)
	}
}
