package game

import (
	"strings"
	"testing"

	"fh2mp/internal/gameopts"
	"fh2mp/internal/omap"
	"github.com/Charelene/encore-paddock/bits"
)

func lastManOptions(t *testing.T, w *World) {
	t.Helper()
	size, payload, err := gameopts.EncodeFields(map[int]gameopts.Field{30: {Width: 8, Value: bits.FromUint64(255)}})
	if err != nil {
		t.Fatal(err)
	}
	size, payload, laps, err := gameopts.BoundedLaps(size, payload, 3, nil, 1)
	if err != nil {
		t.Fatal(err)
	}
	w.GameOptions = &gameopts.Options{Size: size, Payload: payload}
	w.FreeRoamLaps = laps
}

func endType(t *testing.T, o *gameopts.Options) uint64 {
	t.Helper()
	et, err := gameopts.EndConditionType(o.Size, o.Payload)
	if err != nil || et == nil {
		t.Fatalf("no end condition in the options (%v)", err)
	}
	return *et
}

// Fewer than two racers: there is no event. The pick is turned down, the options go back to a normal race, and the leader is told; it is
// never run as a normal race behind the leader's back.
func TestLastManNeedsTwoRacers(t *testing.T) {
	r := newModsRig(t, 3, false)
	w, leader := r.w, r.peers[0]
	lastManOptions(t, w)
	w.SetLastMan(true, leader, "test", true)
	for _, p := range r.peers {
		p.Entered = true
	}
	// nobody else is ready: one racer
	if !w.lastManShort(leader) {
		t.Fatal("a one-racer start was not stopped")
	}
	if w.LastMan || w.Event != nil || endType(t, w.GameOptions) != 1 {
		t.Fatalf("a refused start left Last Man Standing behind: %v, event %v, type %d", w.LastMan, w.Event != nil, endType(t, w.GameOptions))
	}
	if !strings.Contains(strings.Join(r.log, "\n"), "refused at the event start: 1 player(s), Last Man Standing needs 2") {
		t.Fatalf("no line for the refusal: %q", r.log)
	}
	w.SetLastMan(true, leader, "test", true)
	r.peers[1].ConsoleVars[4] = true // one other racer is ready: two racers, a duel
	if w.lastManShort(leader) || !w.LastMan {
		t.Fatal("a two-racer start was stopped")
	}
	// the lobby count a race request sees
	if w.lastManLobby() != 3 {
		t.Fatalf("lobby count %d", w.lastManLobby())
	}
	r.peers[2].Entered, r.peers[1].Entered = false, false
	if w.lastManLobby() != 1 {
		t.Fatalf("a player that is not in the world counted: %d", w.lastManLobby())
	}
	w.refuseLastMan(leader, 1, "race request")
	if w.LastMan || endType(t, w.GameOptions) != 1 {
		t.Fatalf("a refused request left Last Man Standing behind: %v", w.LastMan)
	}
}

// The Game Type byte of the event options request (byte 53) is the leader's pick: counted at its race request, or when it arrives while that
// request is pending; anyone else's is ignored, and an old shim (byte 0) means a normal race.
func TestEventoptsGameType(t *testing.T) {
	r := newModsRig(t, 2, false)
	w, lead, guest := r.w, r.peers[0], r.peers[1]
	lastManOptions(t, w)
	send := func(i int, seq uint64, mode byte) {
		p := r.peers[i]
		req := eventoptsTestRequest(r.keys[i], modsVecEpoch, p.Xuid, seq, eventoptsNone)
		req[53] = mode
		r.hub.Handle(signed(req[:eventoptsBase], r.keys[i]), p.Addr)
	}
	// the pick first, then the request
	r.clk.t++
	send(0, 1, 1)
	if w.LastMan || !lead.wantsLastMan(r.clk.t) {
		t.Fatalf("a pick with no race requested changed the world (%v) or was not kept", w.LastMan)
	}
	w.SetLastMan(lead.wantsLastMan(r.clk.t), lead, "its Game Type at the race request", false)
	if !w.LastMan {
		t.Fatal("the pick did not count at the race request")
	}
	r.clk.t += eventoptsFresh + 1
	if lead.wantsLastMan(r.clk.t) {
		t.Fatal("a pick counts for a race requested long after it")
	}
	// the request first, then the pick, and Normal Race back again
	w.EndEvent("test", false)
	w.PendingRace = &PendingRace{r.clk.t + 10, lead}
	r.clk.t++
	send(0, 2, 1)
	if laps, _ := lmVar(t, w.GameOptions, gameopts.NumLapsID); !w.LastMan || laps != lastManLaps {
		t.Fatalf("the pick after the request: world %v, laps %d", w.LastMan, laps)
	}
	r.clk.t++
	send(0, 3, 0)
	if laps, _ := lmVar(t, w.GameOptions, gameopts.NumLapsID); w.LastMan || laps == lastManLaps {
		t.Fatalf("Normal Race after the request: world %v, laps %d", w.LastMan, laps)
	}
	// somebody who is not the pending leader cannot change it
	r.clk.t++
	send(1, 1, 1)
	if w.LastMan || guest.Eventopts.Mode != 1 {
		t.Fatalf("a non-leader's pick changed the world: %v", w.LastMan)
	}
	// no game type said: nothing changes, and old shims (byte 0) are Normal Race
	r.clk.t++
	send(0, 4, eventoptsModeNone)
	if lead.Eventopts.Mode != 0 {
		t.Fatalf("a request without a game type forgot the pick: mode %d", lead.Eventopts.Mode)
	}
}

// The leader's game writes its own laps end condition back at every correction; in a running Last Man Standing event those writes are not
// answered (answering each was a loop: 6,700 writes in two minutes on dev), and the stored options keep end condition 3.
func TestLastManIgnoresTheLeadersOptionWrites(t *testing.T) {
	r := newLoadRig(t, 2)
	w, leader := r.w, r.peers[0]
	lastManOptions(t, w)
	w.LastMan = true
	w.applyMode()
	w.GameOptionsOwner = leader
	before := w.GameOptions
	size, payload, err := gameopts.EncodeFields(map[int]gameopts.Field{gameopts.EndConditionID: {Width: 3, Value: bits.FromUint64(1)}})
	if err != nil {
		t.Fatal(err)
	}
	sent := len(leader.Outbox)
	if !w.handleGameOptions(leader, leader.Addr, 8, 6, 0, 1, size, payload) {
		t.Fatal("the write was not consumed")
	}
	if w.GameOptions != before || len(leader.Outbox) != sent {
		t.Fatalf("the write changed the options or was answered (%d messages)", len(leader.Outbox)-sent)
	}
}

// A participant still in the event car select is not judged when every participant has loaded: its car is not final (dev 2026-11-24 19:59:13: DebugFox was
// dropped for the numbers of the garage car 14 s before its car select ended, where its shim would have reported the fixed class and PI).
func TestValidateEventCarsLeavesAParticipantInTheCarSelect(t *testing.T) {
	r := newLoadRig(t, 2)
	w := r.w
	cat := w.cat()
	stock := int64(-1)
	for id := range cat.KnownCars {
		if _, blocked := cat.Blocked[id]; !blocked {
			stock = int64(id)
			break
		}
	}
	if stock < 0 {
		t.Fatal("the catalog has no obtainable car")
	}
	ev := w.Event
	ev.CarRule = &gameopts.Rule{Class: 3}
	for _, p := range r.peers {
		p.ModelID = i64p(stock)
		p.Choices = &Choices{true, 3, 0.7}
	}
	picking := r.peers[1]
	picking.Choices = &Choices{true, 4, 0.755} // the garage car's numbers: S1
	picking.HasPlayerStatus, picking.PlayerStatus = true, PlayerStatusCarSelect
	if !w.ValidateEventCars() || len(ev.People) != 2 {
		t.Fatalf("a participant still in the car select was dropped: %d participant(s)", len(ev.People))
	}
	picking.PlayerStatus = 0 // it left the select with the same car
	if w.ValidateEventCars() && len(ev.People) != 1 {
		t.Fatalf("a participant out of the select with a car that does not fit stayed: %d participant(s)", len(ev.People))
	}
}

func lmVar(t *testing.T, o *gameopts.Options, id int) (uint64, bool) {
	t.Helper()
	v, ok, err := gameopts.Var(o.Size, o.Payload, id)
	if err != nil {
		t.Fatal(err)
	}
	return v, ok
}

// The options of a Last Man Standing event: the laps end condition with the maximum lap count and two teams; what the leader had set comes back with the event.
func TestLastManWritesItsOptionsAndTakesThemBack(t *testing.T) {
	r := newModsRig(t, 3, false)
	w, leader := r.w, r.peers[0]
	lastManOptions(t, w) // 3 laps, no teams
	w.SetLastMan(true, leader, "test", true)
	if endType(t, w.GameOptions) != 1 {
		t.Fatalf("the end condition is %d, want laps", endType(t, w.GameOptions))
	}
	if laps, ok := lmVar(t, w.GameOptions, gameopts.NumLapsID); !ok || laps != lastManLaps || w.FreeRoamLaps != lastManLaps {
		t.Fatalf("the lap count is %d (stored %d), want %d", laps, w.FreeRoamLaps, lastManLaps)
	}
	if teams, ok := lmVar(t, w.GameOptions, gameopts.NumTeamsID); !ok || teams != 2 {
		t.Fatalf("NumTeams is %d, want 2", teams)
	}
	if !strings.Contains(strings.Join(r.log, "\n"), "event options: the event of leader owner 1 is Last Man Standing (test)") {
		t.Fatalf("no line for the pick: %q", r.log)
	}
	// the leader's game writes its own laps back: the options keep the event's
	size, payload, err := gameopts.EncodeFields(map[int]gameopts.Field{gameopts.NumLapsID: {Width: 32, Value: bits.FromUint64(3)}})
	if err != nil {
		t.Fatal(err)
	}
	if size, payload, err = gameopts.Merge(w.GameOptions, size, payload); err != nil {
		t.Fatal(err)
	}
	if size, payload, err = w.modeOptions(size, payload); err != nil {
		t.Fatal(err)
	}
	if laps, _ := lmVar(t, &gameopts.Options{Size: size, Payload: payload}, gameopts.NumLapsID); laps != lastManLaps {
		t.Fatalf("a later write of 3 laps stayed: %d", laps)
	}
	w.EndEvent("test", false)
	if laps, _ := lmVar(t, w.GameOptions, gameopts.NumLapsID); laps != 3 || w.FreeRoamLaps != 3 {
		t.Fatalf("the leader's 3 laps did not come back: %d (stored %d)", laps, w.FreeRoamLaps)
	}
	if teams, _ := lmVar(t, w.GameOptions, gameopts.NumTeamsID); teams != 0 {
		t.Fatalf("the teams stayed on after the event: %d", teams)
	}
	if w.LastMan {
		t.Fatal("the game type outlived its event")
	}
}

// lmRace makes a running Last Man Standing race of n racers (loadRig: every one connected).
func lmRace(t *testing.T, n int) (*loadRig, *World, *Event) {
	r := newLoadRig(t, n)
	w := r.w
	ev := w.Event
	w.LastMan = true
	ev.LastMan = &LastManState{Out: map[*Peer]bool{}}
	ev.Laps = omap.New[*Peer, int]()
	ev.Progress = map[*Peer]float64{}
	w.advanceEvent(ev, StageGrid, "test")
	w.advanceEvent(ev, StageRacing, "test")
	ev.RacingSince = r.clk.t
	for _, p := range r.peers {
		p.LastRx = r.clk.t
	}
	return r, w, ev
}

func lmReport(ev *Event, p *Peer, laps int, progress float64) {
	ev.Laps.Set(p, laps)
	ev.Progress[p] = progress
}

// The race: nobody goes out on the warmup lap; the first lap completed starts the 30 s cycle; at its end the last racer is out, on the red team, and the
// cycle starts again; two left is the final, and the next lap completed ends the race.
func TestLastManRace(t *testing.T) {
	r, w, ev := lmRace(t, 4)
	a, b, c, d := r.peers[0], r.peers[1], r.peers[2], r.peers[3]
	for i, p := range []*Peer{a, b, c, d} {
		lmReport(ev, p, 0, 0.9-0.1*float64(i))
	}
	t0 := r.clk.t
	w.CheckRaceEnd(t0 + 100) // a long warmup lap: nobody goes out
	if ev.LastMan.Phase != lmWarmup || len(ev.LastMan.Out) != 0 {
		t.Fatalf("the warmup lap ended or somebody went out: phase %d, out %d", ev.LastMan.Phase, len(ev.LastMan.Out))
	}
	lmReport(ev, a, 1, 1.05) // the first racer completes a lap
	lmReport(ev, b, 0, 0.95)
	lmReport(ev, c, 0, 0.5)
	lmReport(ev, d, 0, 0.2)
	w.CheckRaceEnd(t0 + 110)
	if ev.LastMan.Phase != lmCycle || ev.LastMan.CycleAt != t0+110+lastManCycleSeconds {
		t.Fatalf("the cycle did not start with the first lap: phase %d, ends %v", ev.LastMan.Phase, ev.LastMan.CycleAt)
	}
	w.CheckRaceEnd(t0 + 110 + lastManCycleSeconds - 1)
	if len(ev.LastMan.Out) != 0 {
		t.Fatal("somebody went out before the cycle ended")
	}
	w.CheckRaceEnd(t0 + 110 + lastManCycleSeconds)
	if !ev.LastMan.Out[d] || len(ev.LastMan.Out) != 1 || d.TeamID != lastManTeamOut {
		t.Fatalf("the last racer is not out on the red team: out %v, team %d", ev.LastMan.Out[d], d.TeamID)
	}
	if ev.LastMan.Phase != lmCycle || ev.LastMan.CycleAt != t0+110+2*lastManCycleSeconds {
		t.Fatalf("the next cycle did not start: phase %d, ends %v", ev.LastMan.Phase, ev.LastMan.CycleAt)
	}
	lmReport(ev, d, 0, 0.6) // an eliminated racer driving on does not come back
	lmReport(ev, c, 0, 0.3)
	w.CheckRaceEnd(t0 + 110 + 2*lastManCycleSeconds)
	if !ev.LastMan.Out[c] || ev.LastMan.Phase != lmCycle {
		t.Fatalf("the second racer is not out or the cycles stopped with two left: out %v, phase %d", ev.LastMan.Out[c], ev.LastMan.Phase)
	}
	ev.Finished.Set(d, t0+120) // an eliminated racer was finished by its game long ago: that must not end the race
	lmReport(ev, a, 2, 2.2)
	lmReport(ev, b, 1, 1.5)
	w.CheckRaceEnd(t0 + 110 + 3*lastManCycleSeconds - 1)
	if ev.LastMan.Winner != nil {
		t.Fatal("a winner before the last cycle ended")
	}
	w.CheckRaceEnd(t0 + 110 + 3*lastManCycleSeconds) // two left run a cycle too: the one in last place goes out and the other wins
	if !ev.LastMan.Out[b] || ev.LastMan.Winner != a || ev.Over {
		t.Fatalf("b is not out, a is not the winner or the race ended at once: out %v winner a %v over %v", ev.LastMan.Out[b], ev.LastMan.Winner == a, ev.Over)
	}
	if w.lmFinalLaps != 2 {
		t.Fatalf("the options carry %d laps for the winner, want its 2 completed laps", w.lmFinalLaps)
	}
	// the game finishes the winner itself: the race is over when every racer still in finished
	ev.Finished.Set(a, t0+200)
	w.CheckRaceEnd(t0 + 201)
	if !ev.Over {
		t.Fatal("the race did not end after the last racer in finished")
	}
}

// When the game takes no lap count change and finishes nobody, the race is ended by the server after the wait.
func TestLastManEndsWhenTheGameFinishesNobody(t *testing.T) {
	r, w, ev := lmRace(t, 2)
	a, b := r.peers[0], r.peers[1]
	lmReport(ev, a, 1, 1.1)
	lmReport(ev, b, 1, 1.0)
	t0 := r.clk.t
	w.CheckRaceEnd(t0 + 60) // two racers: the warmup lap ends
	w.CheckRaceEnd(t0 + 61) // and the final begins
	lmReport(ev, a, 2, 2.1)
	w.CheckRaceEnd(t0 + 100)
	if ev.LastMan.Winner != a {
		t.Fatal("a did not win")
	}
	w.CheckRaceEnd(t0 + 100 + lastManFinishWait - 1)
	if ev.Over {
		t.Fatal("the race ended before the wait was over")
	}
	w.CheckRaceEnd(t0 + 100 + lastManFinishWait + 1)
	if !ev.Over {
		t.Fatal("the race never ended although the game finished nobody")
	}
}

// Eliminated racers are not removed from the event: they stay participants, and the stock end rules (first finisher plus 30 s) do not end the race.
func TestLastManKeepsTheEliminatedInTheEvent(t *testing.T) {
	r, w, ev := lmRace(t, 4)
	for _, p := range r.peers {
		lmReport(ev, p, 1, 1.1)
	}
	ev.Finished.Set(r.peers[0], r.clk.t)
	w.CheckRaceEnd(r.clk.t + RaceLastFinisherSecs + 5)
	if ev.Over {
		t.Fatal("the first-finisher limit ended a Last Man Standing race")
	}
	if len(ev.People) != 4 {
		t.Fatalf("participants %d, want 4", len(ev.People))
	}
}

// A place among the racers still in, 1 = leading.
func TestLastManPlace(t *testing.T) {
	r, w, ev := lmRace(t, 3)
	lmReport(ev, r.peers[0], 0, 0.4)
	lmReport(ev, r.peers[1], 1, 1.3)
	lmReport(ev, r.peers[2], 0, 0.9)
	if p, n := w.lmPlace(r.peers[0]); p != 3 || n != 3 {
		t.Fatalf("place %d/%d, want 3/3", p, n)
	}
	ev.LastMan.Out[r.peers[2]] = true
	if p, n := w.lmPlace(r.peers[0]); p != 2 || n != 2 {
		t.Fatalf("place %d/%d after one is out, want 2/2", p, n)
	}
}

func lmToasts(p *Peer) []string {
	var out []string
	for _, t := range p.LmToasts {
		out = append(out, t.Title+" / "+t.Sub)
	}
	return out
}

// The game's own pop-up: who is out ("<name> eliminated!", to the others). The winner needs none: the race finishes.
func TestLastManPopUps(t *testing.T) {
	r, w, ev := lmRace(t, 3)
	a, b, c := r.peers[0], r.peers[1], r.peers[2]
	lmReport(ev, a, 0, 0.9)
	lmReport(ev, b, 0, 0.8)
	lmReport(ev, c, 0, 0.7)
	t0 := r.clk.t
	w.CheckRaceEnd(t0 + 1)
	lmReport(ev, a, 1, 1.1)
	w.CheckRaceEnd(t0 + 60)
	w.CheckRaceEnd(t0 + 60 + lastManCycleSeconds - 1)
	for _, p := range []*Peer{a, b, c} {
		if got := lmToasts(p); len(got) != 0 {
			t.Fatalf("pop-ups before anyone is out: %v", got)
		}
	}
	w.CheckRaceEnd(t0 + 60 + lastManCycleSeconds)
	if got := lmToasts(c); len(got) != 0 {
		t.Fatalf("the eliminated racer got a pop-up: %v", got)
	}
	if got := lmToasts(a); len(got) != 1 || got[0] != "Player 3 eliminated! / " {
		t.Fatalf("the others' pop-up: %v", got)
	}
	long := lmClip("Ünïcode name that is longer than forty-five bytes for sure!!", lmToastSubMax)
	if len(long) > lmToastSubMax || !utf8ValidString(long) {
		t.Fatalf("a clipped line %q is %d bytes or cut inside a character", long, len(long))
	}
}

func utf8ValidString(s string) bool {
	for _, r := range s {
		if r == '�' {
			return false
		}
	}
	return true
}

// The pop-ups go out after the reply to the shim's request, signed, until they are old, and only to a world that runs Last Man Standing.
func TestLastManPopUpDatagram(t *testing.T) {
	r := newModsRig(t, 2, false)
	w, p := r.w, r.peers[0]
	lastManOptions(t, w)
	w.LastMan = true
	w.lmToast(p, lmKindOut, 0, "Eliminated", "Fox is out")
	r.clk.t++
	before := len(r.sock.sent)
	r.hub.Handle(eventoptsTestRequest(r.keys[0], modsVecEpoch, p.Xuid, 1, eventoptsNone), p.Addr)
	if len(r.sock.sent)-before != 2 {
		t.Fatalf("%d datagrams, want the reply and one pop-up", len(r.sock.sent)-before)
	}
	d := r.sock.sent[len(r.sock.sent)-1].data
	if len(d) != eventoptsToast+32 || d[19] != 3 || string(d[60:70]) != "Eliminated" || d[58] != 10 || d[59] != 10 || string(d[88:98]) != "Fox is out" {
		t.Fatalf("the pop-up datagram is wrong: type %d, %d bytes, % x", d[19], len(d), d[:100])
	}
	if want := signed(d[:eventoptsToast], r.keys[0]); string(want) != string(d) {
		t.Fatal("the pop-up is not signed with the player's key")
	}
	r.clk.t += lmToastKeep + 1
	before = len(r.sock.sent)
	r.hub.Handle(eventoptsTestRequest(r.keys[0], modsVecEpoch, p.Xuid, 2, eventoptsNone), p.Addr)
	if len(r.sock.sent)-before != 1 {
		t.Fatalf("an old pop-up was sent again: %d datagrams", len(r.sock.sent)-before)
	}
	w.LastMan = false
	w.lmToast(p, lmKindOut, 0, "Eliminated", "late")
	r.clk.t++
	before = len(r.sock.sent)
	r.hub.Handle(eventoptsTestRequest(r.keys[0], modsVecEpoch, p.Xuid, 3, eventoptsNone), p.Addr)
	if len(r.sock.sent)-before != 1 {
		t.Fatalf("a world that is not Last Man Standing sent a pop-up: %d datagrams", len(r.sock.sent)-before)
	}
}

// The state each racer's HUD is drawn from: phase, out/last flags, place and racers still in, tenths of a second left of the cycle.
func TestLastManState(t *testing.T) {
	r, w, ev := lmRace(t, 3)
	a, b, c := r.peers[0], r.peers[1], r.peers[2]
	lmReport(ev, a, 0, 0.9)
	lmReport(ev, b, 0, 0.8)
	lmReport(ev, c, 0, 0.7)
	t0 := r.clk.t
	if phase, _, place, in, tenths := w.lmState(b, t0); phase != 1 || place != 2 || in != 3 || tenths != 0 {
		t.Fatalf("warmup: phase %d place %d of %d, %d tenths", phase, place, in, tenths)
	}
	lmReport(ev, a, 1, 1.1)
	w.CheckRaceEnd(t0 + 50)
	phase, flags, place, in, tenths := w.lmState(c, t0+60)
	if phase != 2 || flags != lmFlagLast || place != 3 || in != 3 || tenths != 200 {
		t.Fatalf("cycle, last racer: phase %d flags %d place %d of %d, %d tenths", phase, flags, place, in, tenths)
	}
	if _, flags, _, _, _ := w.lmState(a, t0+60); flags != 0 {
		t.Fatalf("the leader has flags %d", flags)
	}
	w.CheckRaceEnd(t0 + 50 + lastManCycleSeconds)
	if phase, _, _, _, tenths := w.lmState(b, t0+81); phase != 2 || tenths != 290 {
		t.Fatalf("the next cycle after the elimination: phase %d, %d tenths", phase, tenths)
	}
	if phase, flags, place, in, _ := w.lmState(c, t0+81); phase != 2 || flags != lmFlagOut || place != 0 || in != 2 {
		t.Fatalf("after the elimination: phase %d flags %d place %d of %d", phase, flags, place, in)
	}
	pkt := eventoptsStatePacket(make([]byte, 52), 2, 1, 3, 5, 123)
	if len(pkt) != 58 || pkt[19] != 4 || pkt[52] != 2 || pkt[53] != 1 || pkt[54] != 3 || pkt[55] != 5 || pkt[56] != 123 || pkt[9] != 90 {
		t.Fatalf("the state datagram is wrong: % x", pkt)
	}
}

// The final lap: the options carry the final lap count and a short end counter, so the game's own countdown after the first finisher is a few seconds.
func TestLastManFinalOptionsCarryTheEndCounter(t *testing.T) {
	_, w, _ := lmRace(t, 2)
	size, payload, err := gameopts.SetVar(0, nil, gameopts.NumLapsID, 5)
	if err != nil {
		t.Fatal(err)
	}
	w.LastMan, w.lmFinalLaps = true, 3
	size, payload, err = w.modeOptions(size, payload)
	if err != nil {
		t.Fatal(err)
	}
	if laps, ok, _ := gameopts.Var(size, payload, gameopts.NumLapsID); !ok || laps != 3 {
		t.Fatalf("the options carry %d laps, want the final lap's 3", laps)
	}
	if c, ok, err := gameopts.EndRaceCounter(&gameopts.Options{Size: size, Payload: payload}); err != nil || !ok || c != lastManEndCounter {
		t.Fatalf("end counter %v (set %v, err %v), want %v", c, ok, err, lastManEndCounter)
	}
}
