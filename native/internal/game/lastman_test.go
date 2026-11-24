package game

import (
	"strings"
	"testing"

	"fh2mp/internal/bits"
	"fh2mp/internal/gameopts"
	"fh2mp/internal/omap"
)

// The count of CEliminationEndCondition's update (game+0x996b70) as read from the decompile: after r laps by the field, the r slowest are out.
func TestLastManSurvivors(t *testing.T) {
	cases := []struct {
		name string
		laps []int
		out  []bool
		want int
	}{
		{"start", []int{0, 0, 0, 0}, []bool{false, false, false, false}, 4},
		{"two of four past lap one", []int{1, 1, 0, 0}, []bool{false, false, false, false}, 4},
		{"three of four past lap one: the straggler is out", []int{1, 1, 1, 0}, []bool{false, false, false, false}, 3},
		{"all past lap one: the last across is out", []int{1, 1, 1, 1}, []bool{false, false, false, false}, 3},
		{"two laps done by three, one behind", []int{2, 2, 2, 1}, []bool{false, false, false, false}, 2},
		{"three of three: one straggler leaves two", []int{1, 1, 0}, []bool{false, false, false}, 2},
		{"three racers, lap two done by one: one left", []int{2, 1, 0}, []bool{false, false, false}, 1},
		{"a racer that left counts as out", []int{1, 1, 1}, []bool{false, false, true}, 2},
		{"alone", []int{0}, []bool{false}, 1},
	}
	for _, c := range cases {
		if got := lastManSurvivors(c.laps, c.out); got != c.want {
			t.Errorf("%s: %d survivors, want %d", c.name, got, c.want)
		}
	}
}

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

// The end condition goes into the lobby's options with the leader's pick, keeps the lap count, and goes out again with the event.
func TestLastManWritesEndConditionAndTakesItBack(t *testing.T) {
	r := newModsRig(t, 3, false)
	w, leader := r.w, r.peers[0]
	lastManOptions(t, w)
	_, lapBefore, _ := gameopts.LapField(w.GameOptions.Size, w.GameOptions.Payload)
	if endType(t, w.GameOptions) != 1 {
		t.Fatal("the test options do not start as a laps race")
	}
	w.SetLastMan(true, leader, "test", true)
	if endType(t, w.GameOptions) != gameopts.EndConditionElimination || w.FreeRoamEndCondition != gameopts.EndConditionElimination {
		t.Fatalf("Last Man Standing did not write end condition 3: type %d, stored %d", endType(t, w.GameOptions), w.FreeRoamEndCondition)
	}
	if _, lapAfter, _ := gameopts.LapField(w.GameOptions.Size, w.GameOptions.Payload); lapBefore == nil || lapAfter == nil || *lapBefore != *lapAfter {
		t.Fatal("the lap count changed with the game type")
	}
	if p, ok, err := gameopts.GameTypePreset(w.GameOptions.Size, w.GameOptions.Payload); err != nil || !ok || p != gameopts.GameTypePresetElimination {
		t.Fatalf("Last Man Standing did not write the Elimination preset: %d %v %v", p, ok, err)
	}
	if b, ok, err := gameopts.Var(w.GameOptions.Size, w.GameOptions.Payload, gameopts.ScoringBiggerIsBetterID); err != nil || !ok || b != 1 {
		t.Fatalf("Last Man Standing did not turn the scoring direction: %d %v %v", b, ok, err)
	}
	if !strings.Contains(strings.Join(r.log, "\n"), "event options: the event of leader owner 1 is Last Man Standing (test)") {
		t.Fatalf("no line for the pick: %q", r.log)
	}
	// the leader's own game writes its options again (it knows nothing of end condition 3): 3 stays
	size, payload, err := gameopts.EncodeFields(map[int]gameopts.Field{gameopts.EndConditionID: {Width: 3, Value: bits.FromUint64(1)}})
	if err != nil {
		t.Fatal(err)
	}
	size, payload, err = gameopts.Merge(w.GameOptions, size, payload)
	if err != nil {
		t.Fatal(err)
	}
	if size, payload, err = w.modeOptions(size, payload); err != nil {
		t.Fatal(err)
	}
	if endType(t, &gameopts.Options{Size: size, Payload: payload}) != gameopts.EndConditionElimination {
		t.Fatal("a later write of the leader's laps end condition undid the game type")
	}
	w.EndEvent("test", false)
	if p, _, _ := gameopts.GameTypePreset(w.GameOptions.Size, w.GameOptions.Payload); p == gameopts.GameTypePresetElimination {
		t.Fatal("the Elimination preset outlived its event")
	}
	if b, _, _ := gameopts.Var(w.GameOptions.Size, w.GameOptions.Payload, gameopts.ScoringBiggerIsBetterID); b == 1 {
		t.Fatal("the scoring direction outlived its event")
	}
	if w.LastMan || endType(t, w.GameOptions) != 1 || w.FreeRoamEndCondition != 1 {
		t.Fatalf("the event's game type outlived it: LastMan %v, type %d, stored %d", w.LastMan, endType(t, w.GameOptions), w.FreeRoamEndCondition)
	}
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

// The race ends when one racer is left (after the game's own delay), not at the first finisher.
func TestLastManRaceEnd(t *testing.T) {
	r := newLoadRig(t, 3)
	w := r.w
	ev := w.Event
	w.LastMan = true
	ev.LastMan = &LastManState{Survivors: -1}
	ev.Laps = omap.New[*Peer, int]()
	w.advanceEvent(ev, StageGrid, "test")
	w.advanceEvent(ev, StageRacing, "test")
	ev.RacingSince = r.clk.t
	for _, p := range r.peers {
		p.LastRx = r.clk.t
	}
	// the first racer finishes lap two while the others are on lap one and zero: two are behind it
	ev.Laps.Set(r.peers[0], 2)
	ev.Laps.Set(r.peers[1], 1)
	ev.Laps.Set(r.peers[2], 0)
	w.CheckRaceEnd(r.clk.t)
	if ev.Over || ev.LastMan.EndAt == nil {
		t.Fatalf("one survivor did not schedule the end: over %v, end %v", ev.Over, ev.LastMan.EndAt)
	}
	// a first finisher (final score keyframe) must not end the race the old way
	ev.Finished.Set(r.peers[1], r.clk.t)
	w.CheckRaceEnd(r.clk.t + 1)
	if ev.Over {
		t.Fatal("the race ended before the game's win delay")
	}
	w.CheckRaceEnd(r.clk.t + lastManEndDelay + 0.1)
	if !ev.Over {
		t.Fatal("the race did not end after the delay")
	}
}

// The event with the stock end rules: a Last Man Standing race with a long way to go is not ended by the first finisher plus 30 s.
func TestLastManIgnoresFirstFinisherLimit(t *testing.T) {
	r := newLoadRig(t, 4)
	w := r.w
	ev := w.Event
	w.LastMan = true
	ev.LastMan = &LastManState{Survivors: -1}
	ev.Laps = omap.New[*Peer, int]()
	w.advanceEvent(ev, StageGrid, "test")
	w.advanceEvent(ev, StageRacing, "test")
	ev.RacingSince = r.clk.t
	for _, p := range r.peers {
		p.LastRx = r.clk.t
		ev.Laps.Set(p, 1)
	}
	ev.Finished.Set(r.peers[0], r.clk.t)
	w.CheckRaceEnd(r.clk.t + RaceLastFinisherSecs + 5)
	if ev.Over {
		t.Fatal("the first-finisher limit ended a Last Man Standing race")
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
	if !w.LastMan || endType(t, w.GameOptions) != gameopts.EndConditionElimination {
		t.Fatalf("the pick after the request: world %v, end condition %d", w.LastMan, endType(t, w.GameOptions))
	}
	r.clk.t++
	send(0, 3, 0)
	if w.LastMan || endType(t, w.GameOptions) != 1 {
		t.Fatalf("Normal Race after the request: world %v, end condition %d", w.LastMan, endType(t, w.GameOptions))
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
	if w.GameOptions != before || endType(t, w.GameOptions) != gameopts.EndConditionElimination || len(leader.Outbox) != sent {
		t.Fatalf("the write changed the options (type %d) or was answered (%d messages)", endType(t, w.GameOptions), len(leader.Outbox)-sent)
	}
}

// A racer that has sent its final score is not out of the count: in a duel the winner finishes its lap first, the other is behind, one survivor is left
// and the race ends (it did not on dev, 2026-11-24: the winner was counted out and the count stayed at two).
func TestLastManWinnerFinishingDoesNotHideTheSurvivorCount(t *testing.T) {
	r := newLoadRig(t, 2)
	w := r.w
	ev := w.Event
	w.LastMan = true
	ev.LastMan = &LastManState{Survivors: -1}
	ev.Laps = omap.New[*Peer, int]()
	w.advanceEvent(ev, StageGrid, "test")
	w.advanceEvent(ev, StageRacing, "test")
	ev.RacingSince = r.clk.t
	for _, p := range r.peers {
		p.LastRx = r.clk.t
	}
	ev.Laps.Set(r.peers[0], 1)
	ev.Laps.Set(r.peers[1], 0)
	ev.Finished.Set(r.peers[0], r.clk.t) // the winner's game sent its final score
	w.CheckRaceEnd(r.clk.t)
	if ev.LastMan.Survivors != 1 || ev.LastMan.EndAt == nil {
		t.Fatalf("survivors %d, end scheduled %v", ev.LastMan.Survivors, ev.LastMan.EndAt != nil)
	}
	w.CheckRaceEnd(r.clk.t + lastManEndDelay + 0.1)
	if !ev.Over {
		t.Fatal("the duel did not end")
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
		t.Skip("the catalog has no obtainable car")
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
