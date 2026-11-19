package game

import (
	"encoding/binary"
	"encoding/hex"
	"math"
	"os"
	"strings"
	"testing"

	"fh2mp/internal/catalog"
	"fh2mp/internal/navgraph"
	"fh2mp/internal/pyrand"
)

// elimVectorRequest is the request shim/tests/test_eliminator.c builds with el_request: key 0..31, xuid
// 0x0102030405060708, seq 5, epoch a0..af, car 3, a claim of drop 7.
func elimVectorRequest() (payload, key []byte) {
	key = make([]byte, 32)
	for i := range key {
		key[i] = byte(i)
	}
	p := make([]byte, elimBase)
	copy(p, sideHeader)
	binary.LittleEndian.PutUint16(p[9:], elimRequest)
	copy(p[11:], elimMagic)
	p[19] = 1
	binary.LittleEndian.PutUint64(p[20:], 0x0102030405060708)
	binary.LittleEndian.PutUint64(p[28:], 5)
	for i := 0; i < 16; i++ {
		p[36+i] = byte(0xa0 + i)
	}
	p[52], p[53], p[54] = 3, ElimCmdDropClaim, 7
	return p, key
}

// The wire both ways against the frozen vectors the shim's own test reads (shim/tests/test_eliminator.sh): the request the shim builds, and
// the reply the shim must accept. The reply is a head-to-head in an active match: owner 1 (tier 3, health 40) races owner 2 to node 77 at
// (1500.5, -2200.25); owner 1 is 900 m from it, owner 2 is 950 m, 95 s are left; the next shrink is in 30 s.
func TestEliminatorWireVectors(t *testing.T) {
	payload, key := elimVectorRequest()
	e := NewEliminator(&elimRigRand{})
	e.Phase, e.Area, e.Centre = ElimPhaseActive, 2, [2]float64{0, 0}
	e.stageAt = 100 - e.tune.StageWaitS + 30 // the next shrink starts 30 s after now (100)
	d := &ElimDuel{Racers: []int{1, 2}, Node: navgraph.Node{ID: 77, X: 1500.5, Z: -2200.25}, Start: 70, Limit: 125}
	e.Duels = []*ElimDuel{d}
	e.Players[1] = &EliminatorPlayer{Owner: 1, Tier: 3, Health: 40, Duel: d}
	e.Players[2] = &EliminatorPlayer{Owner: 2, Duel: d, Health: ElimHealthMax}
	// both on the line from the centre to the node: owner 1 900 m short of it, owner 2 950 m
	ang := math.Atan2(-2200.25, 1500.5)
	e.pos = map[int][3]float64{
		1: {1500.5 - 900*math.Cos(ang), 0, -2200.25 - 900*math.Sin(ang)},
		2: {1500.5 - 950*math.Cos(ang), 0, -2200.25 - 950*math.Sin(ang)},
	}
	e.Drops = []EliminatorDrop{{ID: 1, Class: 4, X: 100.5, Z: -200.25}, {ID: 2, Class: 0, X: -1, Z: 2}}
	reply := signed(e.snapshot(payload, 1, 100), key)
	if got := int(binary.LittleEndian.Uint16(reply[9:])); got != len(reply) {
		t.Fatalf("reply length field %d of %d bytes", got, len(reply))
	}
	you := reply[elimBase:]
	if reply[56]&(elimFlagShrinking|elimFlagJoined) != elimFlagShrinking|elimFlagJoined || you[0] != 3 || you[2] != 2 || you[3] != 40 || you[5] != elimDuelHead {
		t.Fatalf("reply flags %d, tier %d, opponent %d, health %d, race kind %d", reply[56], you[0], you[2], you[3], you[5])
	}
	if mine, theirs, left, next := binary.LittleEndian.Uint16(you[6:]), binary.LittleEndian.Uint16(you[8:]), binary.LittleEndian.Uint16(you[10:]), binary.LittleEndian.Uint16(you[12:]); mine != 900 || theirs != 950 || left != 95 || next != 30 {
		t.Fatalf("distances %d / %d m, %d s left in the race, next shrink in %d s; want 900 / 950, 95, 30", mine, theirs, left, next)
	}
	if x, z := math.Float32frombits(binary.LittleEndian.Uint32(you[20:])), math.Float32frombits(binary.LittleEndian.Uint32(you[24:])); x != 1500.5 || z != -2200.25 {
		t.Fatalf("destination (%v, %v)", x, z)
	}
	for name, got := range map[string][]byte{"eliminator_request.hex": signed(payload, key), "eliminator_reply.hex": reply} {
		want, err := os.ReadFile("../../../shim/tests/vectors/" + name)
		if err != nil {
			t.Fatalf("%v (expected content: %s)", err, hex.EncodeToString(got))
		}
		if strings.TrimSpace(string(want)) != hex.EncodeToString(got) {
			t.Errorf("%s is not what the server builds: %s", name, hex.EncodeToString(got))
		}
	}
}

// Which worlds host a match: a Free Roam world whose name starts with elim-, and no other: not another Free Roam world, not a Car Meet or a
// Road Trip of that name. A player gets there by the control message "assign <xuid> elim-...", like a private Free Roam.
func TestEliminatorHostWorlds(t *testing.T) {
	clk := &fakeClock{t: 1000.0}
	cat, err := catalog.Load()
	if err != nil {
		t.Skip("catalog not available:", err)
	}
	hub, err := NewHub(HubConfig{Clock: clk, Rng: pyrand.New(1), Sock: &fakeSock{clk: clk}, Out: NewLogOut(func(string) error { return nil }),
		Catalog: cat, CtlSend: func([]byte, Addr) {}, Sinks: &Sinks{}})
	if err != nil {
		t.Fatal(err)
	}
	hub.ControlText("assign 90000abd7df93 elim-1", nil)
	name := hub.Assign[0x90000abd7df93]
	if name != "elim-1" || hub.WorldFor(LobbyTypeFreeRoam, name).El == nil {
		t.Fatalf("the Free Roam world a player is assigned to (%q) hosts no match", name)
	}
	for _, other := range []struct {
		lobbyType int
		name      string
	}{{LobbyTypeFreeRoam, ""}, {LobbyTypeFreeRoam, "33fe4922-5f61-4353-8106-6fd85869ac14"}, {LobbyTypeFreeRoam, "xelim-1"},
		{LobbyTypeCarMeet, "elim-1"}, {LobbyTypeRoadTrip, "elim-1"}} {
		if hub.WorldFor(other.lobbyType, other.name).El != nil {
			t.Errorf("a world of lobby type %d named %q hosts a match", other.lobbyType, other.name)
		}
	}
}

// elimRigRand is a deterministic Rand for the wire test: Float64 always 0.5, Intn cycles 0,1,2,…
type elimRigRand struct{ i int }

func (r *elimRigRand) Intn(n int) int   { v := r.i % n; r.i++; return v }
func (r *elimRigRand) Float64() float64 { r.i++; return 0.5 }

// The rules these tests hold the referee to, set here so each test states them: a 30 s lobby countdown, a 3 s drop, area stages of 75 s
// plus a 25 s shrink, 63 health drained over 30 s outside the area at stage 0, challenges within 150 m standing 20 s, head-to-head
// destinations 800..1800 m away and reached within 25 m, the final race from 3 players and 3 shrinks, pickups within 15 m.
func elimRules(t *testing.T) {
	t.Helper()
	for k, v := range map[string]string{"FH2MP_EL_LOBBY_S": "30", "FH2MP_EL_DROP_S": "3", "FH2MP_EL_STAGE_WAIT_S": "75", "FH2MP_EL_SHRINK_S": "25",
		"FH2MP_EL_DRAIN": "2.1", "FH2MP_EL_CHALLENGE_M": "150", "FH2MP_EL_ANSWER_S": "20", "FH2MP_EL_DUEL_MIN_M": "800", "FH2MP_EL_DUEL_MAX_M": "1800",
		"FH2MP_EL_ARRIVE_M": "25", "FH2MP_EL_FINAL_PLAYERS": "3", "FH2MP_EL_FINAL_STAGE": "3", "FH2MP_EL_PICKUP_M": "15"} {
		t.Setenv(k, v)
	}
}

// gridNodes is a paved road node every 100 m from -3000 to 3000 on both axes, at height 0: a map with a road everywhere.
func gridNodes() []navgraph.Node {
	var out []navgraph.Node
	id := int32(1)
	for x := -3000; x <= 3000; x += 100 {
		for z := -3000; z <= 3000; z += 100 {
			out = append(out, navgraph.Node{ID: id, X: float32(x), Z: float32(z), Class: navgraph.ClassB})
			id++
		}
	}
	return out
}

// elimMatch is a match of the given players (owner ids) at the given places, ticked through the lobby countdown and the drop: Active at
// t = 34.
type elimMatch struct {
	e   *Eliminator
	pos map[int][3]float64
	now float64
}

func newElimMatch(t *testing.T, at map[int][3]float64) *elimMatch {
	t.Helper()
	elimRules(t)
	m := &elimMatch{e: NewEliminator(pyrand.New(7)), pos: map[int][3]float64{}, now: 0}
	m.e.Nodes = gridNodes()
	for o, p := range at {
		m.pos[o] = p
	}
	for o := 1; o <= len(at); o++ {
		m.e.Handle(ElimCmdJoin, 0, 0, &Peer{Owner: o}, 0)
	}
	m.tick(1)    // countdown starts
	m.tick(31.5) // the drop
	m.tick(34.6) // active
	if m.e.Phase != ElimPhaseActive {
		t.Fatalf("after the lobby and the drop the match is in phase %d, want Active", m.e.Phase)
	}
	return m
}

func (m *elimMatch) tick(to float64) {
	for m.now < to {
		m.now = math.Min(to, m.now+0.5)
		m.e.Tick(m.now, m.pos)
	}
}

func (m *elimMatch) cmd(owner, cmd int, arg0 uint32) {
	m.e.Handle(cmd, arg0, 0, &Peer{Owner: owner}, m.now)
}

func (m *elimMatch) events() string {
	var b strings.Builder
	for _, ev := range m.e.Events {
		b.WriteString(ev.Text)
		b.WriteString("\n")
	}
	return b.String()
}

// routes lists the group route events: who and which node (0 = cleared).
func (m *elimMatch) routes() [][2]any {
	var out [][2]any
	for _, ev := range m.e.Events {
		if ev.Route != nil {
			out = append(out, [2]any{ev.Route, ev.Node})
		}
	}
	return out
}

// A head-to-head ends with an elimination: the challenged player accepts, both cars get a road node between 800 and 1800 m away inside the
// area as their group route, the first car there wins and takes the loser's car tier, the loser is out with "lost a head-to-head" in the
// place of how many were still in, and both routes are cleared. (Before the referee, accepting only cleared the challenge and nobody was
// ever out.)
func TestEliminatorHeadToHeadEliminatesTheLoser(t *testing.T) {
	m := newElimMatch(t, map[int][3]float64{1: {0, 0, 0}, 2: {60, 0, 0}, 3: {0, 0, 900}})
	m.e.Players[1].Tier, m.e.Players[2].Tier = 4, 1
	m.cmd(1, ElimCmdChallenge, 2)
	if m.e.Players[2].ChallengedBy != 1 {
		t.Fatalf("owner 2 was not challenged by owner 1; events:\n%s", m.events())
	}
	m.e.Events = nil
	m.cmd(2, ElimCmdAccept, 0)
	d := m.e.Players[1].Duel
	if d == nil || m.e.Players[2].Duel != d || d.Final {
		t.Fatalf("no head-to-head of owners 1 and 2 after the accept; events:\n%s", m.events())
	}
	mid := [3]float64{30, 0, 0}
	if far := flat(mid, float64(d.Node.X), float64(d.Node.Z)); far < 800 || far > 1800 {
		t.Errorf("destination node %d is %.0f m from the cars' middle, want 800..1800", d.Node.ID, far)
	}
	if flat([3]float64{m.e.Centre[0], 0, m.e.Centre[1]}, float64(d.Node.X), float64(d.Node.Z)) > m.e.Radius(m.now) {
		t.Errorf("destination node %d is outside the area", d.Node.ID)
	}
	if r := m.routes(); len(r) != 1 || len(r[0][0].([]int)) != 2 || r[0][1].(int32) != d.Node.ID {
		t.Fatalf("group routes %v, want both racers sent to node %d", r, d.Node.ID)
	}
	m.e.Events = nil
	m.tick(m.now + 20)
	if m.e.Players[1].Eliminated || m.e.Players[2].Eliminated {
		t.Fatalf("a racer is out before anybody arrived; events:\n%s", m.events())
	}
	m.pos[2] = [3]float64{float64(d.Node.X) + 10, 0, float64(d.Node.Z)}
	m.tick(m.now + 0.5)
	a, b := m.e.Players[1], m.e.Players[2]
	if !a.Eliminated || a.Out != ElimOutLostHeadToHead || a.Place != 3 {
		t.Fatalf("owner 1: out %v, reason %d, place %d; want out, lost a head-to-head (%d), place 3; events:\n%s", a.Eliminated, a.Out, ElimOutLostHeadToHead, a.Place, m.events())
	}
	if b.Eliminated || b.Tier != 4 || b.Duel != nil || a.Duel != nil {
		t.Fatalf("owner 2: out %v, tier %d (want 4, the loser's), still racing %v", b.Eliminated, b.Tier, b.Duel != nil)
	}
	if r := m.routes(); len(r) != 1 || r[0][1].(int32) != 0 || len(r[0][0].([]int)) != 2 {
		t.Fatalf("group routes after the race %v, want both racers' cleared", r)
	}
}

// A challenge reaches only a car within 150 m, and the reply says when one is in reach.
func TestEliminatorChallengeNeedsACarInReach(t *testing.T) {
	m := newElimMatch(t, map[int][3]float64{1: {0, 0, 0}, 2: {400, 0, 0}})
	m.cmd(1, ElimCmdChallenge, 2)
	if r := m.e.snapshot(make([]byte, elimBase), 1, m.now); r[56]&elimFlagReach != 0 {
		t.Errorf("the reply says a car is in reach with the other car 400 m away")
	}
	if m.e.Players[2].ChallengedBy != 0 {
		t.Fatalf("a car 400 m away was challenged")
	}
	m.pos[2] = [3]float64{60, 0, 0}
	if r := m.e.snapshot(make([]byte, elimBase), 1, m.now); r[56]&elimFlagReach == 0 {
		t.Errorf("the reply does not say a car is in reach with the other car 60 m away")
	}
	m.cmd(1, ElimCmdChallenge, 2)
	if m.e.Players[2].ChallengedBy != 1 {
		t.Fatalf("a car 60 m away was not challenged")
	}
	if !strings.Contains(m.events(), "not within 150 m") {
		t.Errorf("no line for the refused challenge:\n%s", m.events())
	}
}

// A head-to-head has 30 s plus 1 s for every 15 m to the destination from the farther car; when it runs out, the car farther from the
// destination is out with "farther from the destination when a head-to-head ran out of time" and the other stays in.
func TestEliminatorHeadToHeadTimeout(t *testing.T) {
	m := newElimMatch(t, map[int][3]float64{1: {0, 0, 0}, 2: {60, 0, 0}, 3: {0, 0, 900}})
	m.cmd(1, ElimCmdChallenge, 2)
	m.cmd(2, ElimCmdAccept, 1)
	d := m.e.Players[1].Duel
	if d == nil {
		t.Fatalf("no head-to-head; events:\n%s", m.events())
	}
	far := math.Max(flat(m.pos[1], float64(d.Node.X), float64(d.Node.Z)), flat(m.pos[2], float64(d.Node.X), float64(d.Node.Z)))
	if want := 30 + far/15; math.Abs(d.Limit-want) > 0.01 {
		t.Fatalf("time limit %.2f s, want %.2f", d.Limit, want)
	}
	// owner 1 drives halfway there, owner 2 stays
	m.pos[1] = [3]float64{float64(d.Node.X) / 2, 0, float64(d.Node.Z) / 2}
	m.tick(d.Start + d.Limit - 1)
	if m.e.Players[2].Eliminated {
		t.Fatalf("owner 2 is out before the time ran out")
	}
	m.tick(d.Start + d.Limit + 0.5)
	if p := m.e.Players[2]; !p.Eliminated || p.Out != ElimOutHeadToHeadTimeout {
		t.Fatalf("owner 2: out %v, reason %d; want out, head-to-head timeout (%d)", p.Eliminated, p.Out, ElimOutHeadToHeadTimeout)
	}
	if m.e.Players[1].Eliminated {
		t.Errorf("owner 1, the nearer car, is out too")
	}
}

// Outside the area a car loses its 63 health over 30 s at stage 0 and is out with "no health left outside the area"; a car inside loses
// nothing. Before the first shrink starts (the first stage's 75 s wait) nobody loses health: a car whose position comes late may start outside.
func TestEliminatorAreaDrainsHealth(t *testing.T) {
	m := newElimMatch(t, map[int][3]float64{1: {0, 0, 0}, 2: {100, 0, 0}, 3: {0, 0, 100}})
	c := m.e.Centre
	m.pos[3] = [3]float64{c[0] + 6000, 0, c[1]}
	m.tick(m.e.stageAt + 74)
	if h := m.e.Players[3].Health; h != ElimHealthMax {
		t.Fatalf("health %.1f outside the area before the first shrink, want 63", h)
	}
	m.tick(m.e.stageAt + 75)
	start := m.now
	m.tick(start + 10)
	if h := m.e.Players[3].Health; math.Abs(h-(63-21)) > 1.1 {
		t.Fatalf("health after 10 s outside %.1f, want 42", h)
	}
	if h := m.e.Players[1].Health; h != ElimHealthMax {
		t.Fatalf("a car inside the area lost health: %.1f", h)
	}
	// the first shrink takes 25 s at 2.1 a second (52.5), then stage 1 drains half again, 3.15 a second: the last 10.5 go in 3.3 s, out at about 28.3 s
	// (the server ticks every half second here, so within one tick of that)
	m.tick(start + 27.5)
	if m.e.Players[3].Eliminated {
		t.Fatalf("out after 27.5 s outside, before its health ran out")
	}
	m.tick(start + 29)
	if p := m.e.Players[3]; !p.Eliminated || p.Out != ElimOutNoHealth || p.Place != 3 {
		t.Fatalf("after 29 s outside: out %v, reason %d, place %d; want out, no health (%d), place 3", p.Eliminated, p.Out, p.Place, ElimOutNoHealth)
	}
}

// A racer who leaves during a head-to-head is out ("left a head-to-head") and gone; the other car stays in and stops racing.
func TestEliminatorLeavingRacerLosesTheHeadToHead(t *testing.T) {
	m := newElimMatch(t, map[int][3]float64{1: {0, 0, 0}, 2: {60, 0, 0}, 3: {0, 0, 900}})
	m.cmd(1, ElimCmdChallenge, 2)
	m.cmd(2, ElimCmdAccept, 0)
	if m.e.Players[1].Duel == nil {
		t.Fatalf("no head-to-head")
	}
	m.e.Events = nil
	m.e.Forget(1, m.now)
	if _, ok := m.e.Players[1]; ok {
		t.Fatalf("owner 1 is still a player after leaving")
	}
	if p := m.e.Players[2]; p.Eliminated || p.Duel != nil {
		t.Fatalf("owner 2: out %v, racing %v; want in and not racing", p.Eliminated, p.Duel != nil)
	}
	if !strings.Contains(m.events(), "left a head-to-head") || len(m.e.Duels) != 0 {
		t.Fatalf("events:\n%s\nraces left: %d", m.events(), len(m.e.Duels))
	}
}

// With 3 or fewer still in and 3 shrinks done, everybody still in races to one destination; the first car there wins the match and the
// others are out with "lost the final race", the farthest in the last place.
func TestEliminatorFinalRace(t *testing.T) {
	m := newElimMatch(t, map[int][3]float64{1: {0, 0, 0}, 2: {100, 0, 0}, 3: {0, 0, 100}})
	// three shrinks of 75 + 25 s; the cars stay near the centre, inside every stage
	c := m.e.Centre
	for o := 1; o <= 3; o++ {
		m.pos[o] = [3]float64{c[0] + float64(o)*20, 0, c[1]}
	}
	active := m.e.stageAt // when the match went Active
	m.tick(active + 299)
	if m.e.Phase != ElimPhaseActive {
		t.Fatalf("phase %d after 299 s, want still Active (2 shrinks done: %d); events:\n%s", m.e.Phase, m.e.Area, m.events())
	}
	m.tick(active + 301)
	if m.e.Phase != ElimPhaseFinal || m.e.Area != 3 {
		t.Fatalf("phase %d with %d shrinks done, want the final race after 3; events:\n%s", m.e.Phase, m.e.Area, m.events())
	}
	d := m.e.Players[1].Duel
	if d == nil || !d.Final || len(d.Racers) != 3 {
		t.Fatalf("final race %+v, want all three racing", d)
	}
	nx, nz := float64(d.Node.X), float64(d.Node.Z)
	m.pos[1] = [3]float64{nx + 300, 0, nz}
	m.pos[2] = [3]float64{nx + 100, 0, nz}
	m.pos[3] = [3]float64{nx, 0, nz + 5}
	m.tick(m.now + 0.5)
	if m.e.Phase != ElimPhaseFinished || m.e.Winner != 3 || m.e.Players[3].Place != 1 {
		t.Fatalf("phase %d, winner %d, owner 3's place %d; want Finished, owner 3 in place 1; events:\n%s", m.e.Phase, m.e.Winner, m.e.Players[3].Place, m.events())
	}
	if p1, p2 := m.e.Players[1], m.e.Players[2]; p1.Out != ElimOutLostFinalRace || p2.Out != ElimOutLostFinalRace || p1.Place != 3 || p2.Place != 2 {
		t.Fatalf("owner 1: reason %d place %d, owner 2: reason %d place %d; want lost the final race, places 3 (farther) and 2", p1.Out, p1.Place, p2.Out, p2.Place)
	}
}

// A car that drives over a car drop takes it: its tier rises to the drop's if that is higher, and the drop is gone.
func TestEliminatorPickupByDriving(t *testing.T) {
	m := newElimMatch(t, map[int][3]float64{1: {0, 0, 0}, 2: {100, 0, 0}})
	if len(m.e.Drops) != ElimDropCount {
		t.Fatalf("%d drops placed, want %d", len(m.e.Drops), ElimDropCount)
	}
	for _, d := range m.e.Drops {
		if !(d.X >= -3000 && d.X <= 3000 && d.Z >= -3000 && d.Z <= 3000) || math.Mod(float64(d.X), 100) != 0 || math.Mod(float64(d.Z), 100) != 0 {
			t.Fatalf("drop %d at (%v, %v) is not on a road node", d.ID, d.X, d.Z)
		}
	}
	d := m.e.Drops[0]
	d.Class = 5
	m.e.Drops[0] = d
	m.pos[1] = [3]float64{float64(d.X) + 5, 0, float64(d.Z)}
	m.tick(m.now + 0.5)
	if m.e.Players[1].Tier != 5 {
		t.Fatalf("tier %d after driving over a tier-5 drop", m.e.Players[1].Tier)
	}
	for _, x := range m.e.Drops {
		if x.ID == d.ID {
			t.Fatalf("drop %d is still there after it was taken", d.ID)
		}
	}
}

// Players join while the match waits; a join after the drop is refused.
func TestEliminatorJoinOnlyWhileWaiting(t *testing.T) {
	m := newElimMatch(t, map[int][3]float64{1: {0, 0, 0}, 2: {100, 0, 0}})
	m.cmd(9, ElimCmdJoin, 0)
	if _, ok := m.e.Players[9]; ok {
		t.Fatalf("a player joined a running match")
	}
	if !strings.Contains(m.events(), "join refused") {
		t.Errorf("no line for the refused join:\n%s", m.events())
	}
}

// In a match's world the racers, and only they, get the race's node as their group route (SessionHost GroupSatNavNode, var 12), and a
// player's own map waypoint does not replace it.
func TestEliminatorRouteGoesToTheRacersOnly(t *testing.T) {
	elimRules(t)
	r, a, b := freeRoamRig(t)
	c := r.halfOpen(40003)
	c.Owner, c.LobbyType, c.World, c.Connected, c.Entered, c.State = 3, LobbyTypeFreeRoam, a.World, true, true, PeerEntered
	r.w.El = NewEliminator(pyrand.New(7))
	r.w.El.Nodes = gridNodes()
	for i, p := range []*Peer{a, b, c} {
		pos := [3]float64{float64(i) * 60, 0, 0}
		p.Pos = &pos
		r.w.El.Handle(ElimCmdJoin, 0, 0, p, r.clk.t)
	}
	for _, at := range []float64{1, 32, 36} {
		r.clk.t += at
		r.w.elimTick(r.clk.t)
	}
	if r.w.El.Phase != ElimPhaseActive {
		t.Fatalf("phase %d, want Active", r.w.El.Phase)
	}
	r.w.El.Handle(ElimCmdChallenge, uint32(b.Owner), 0, a, r.clk.t)
	r.w.El.Handle(ElimCmdAccept, 0, 0, b, r.clk.t)
	r.w.elimFlush()
	d := r.w.El.Players[a.Owner].Duel
	if d == nil {
		t.Fatalf("no head-to-head; log:\n%s", strings.Join(r.log, "\n"))
	}
	for _, p := range []*Peer{a, b} {
		if got := groupNodesQueued(p); !sameNodes(got, d.Node.ID) {
			t.Fatalf("racer %d got group nodes %v, want [%d]", p.Owner, got, d.Node.ID)
		}
	}
	if got := groupNodesQueued(c); len(got) != 0 {
		t.Fatalf("owner 3, not racing, got group nodes %v", got)
	}
	r.w.Handle(groupNav52(48213), c.Addr)
	if got := groupNodesQueued(a); !sameNodes(got, d.Node.ID) {
		t.Fatalf("a map waypoint of owner 3 reached racer 1: %v", got)
	}
	if !r.logHas("ignored: in an Eliminator match the group route shows a race's destination") {
		t.Errorf("no line for the ignored waypoint")
	}
}

// The road node table: a match's world reads the paved nodes from FH2MP_ROADNODES; a table that is missing gives none, and one added later
// is read by the next match's world.
func TestEliminatorRoadNodeTable(t *testing.T) {
	path := t.TempDir() + "/roadnodes.txt"
	t.Setenv("FH2MP_ROADNODES", path)
	var h *Hub
	if got := h.roadNodes(); got != nil {
		t.Fatalf("%d nodes from a table that does not exist", len(got))
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	nodes := []navgraph.Node{{ID: 1, X: 10, Z: 20, Class: navgraph.ClassA}, {ID: 2, X: 30, Z: 40, Class: navgraph.ClassDirt}, {ID: 7, X: 50, Z: 60, Class: navgraph.ClassFreeway}}
	if err := navgraph.WriteNodes(f, "test_00", nodes); err != nil {
		t.Fatal(err)
	}
	f.Close()
	got := h.roadNodes()
	if len(got) != 2 || got[0].ID != 1 || got[1].ID != 7 {
		t.Fatalf("nodes %+v, want the two paved ones (ids 1 and 7)", got)
	}
}

// The area is centred where the final race has roads to go to: with the cars on a lone road and the roads 1.5 km away, the centre is on
// those roads, and a final race in the last, 500 m area finds a destination. (Near the map's east edge the node nearest the cars had too
// few roads around it and no final race could start.)
func TestEliminatorCentreHasRoadsForTheFinal(t *testing.T) {
	elimRules(t)
	e := NewEliminator(pyrand.New(5))
	e.Nodes = []navgraph.Node{{ID: 1, X: 0, Z: 0, Class: navgraph.ClassB}}
	id := int32(2)
	for x := 1500; x <= 2500; x += 50 {
		for z := -500; z <= 500; z += 50 {
			e.Nodes = append(e.Nodes, navgraph.Node{ID: id, X: float32(x), Z: float32(z), Class: navgraph.ClassB})
			id++
		}
	}
	pos := map[int][3]float64{1: {0, 0, 0}, 2: {30, 0, 0}, 3: {0, 0, 30}}
	for o := 1; o <= 3; o++ {
		e.Handle(ElimCmdJoin, 0, 0, &Peer{Owner: o}, 0)
	}
	now := 0.0
	for e.Phase != ElimPhaseActive && now < 60 {
		now += 0.5
		e.Tick(now, pos)
	}
	if e.Centre[0] < 1500 || e.Centre[0] > 2500 {
		t.Fatalf("the area is centred at %v, not on the roads around x 1500..2500", e.Centre)
	}
	for o := 1; o <= 3; o++ {
		pos[o] = [3]float64{e.Centre[0] + float64(o)*10, 0, e.Centre[1]}
	}
	e.Area = len(e.tune.Radii) - 1
	if !e.startDuel([]int{1, 2, 3}, true, now) {
		t.Fatalf("no final race destination in the last area; events:\n%v", e.Events)
	}
	d := e.Players[1].Duel
	if c := flat([3]float64{e.Centre[0], 0, e.Centre[1]}, float64(d.Node.X), float64(d.Node.Z)); c > 500 {
		t.Errorf("final race destination %.0f m from the centre, outside the 500 m area", c)
	}
}
