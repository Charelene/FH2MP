package game

import (
	"fmt"
	"math"
	"sort"

	"fh2mp/internal/bits"
	"fh2mp/internal/gameopts"
)

// Last Man Standing, run by the server on a normal laps race (the game's own cut Elimination end condition ranks the cars per client and
// inconsistently online, 2026-11-24, so it is not used). The leader picks it on the Game Type row the shim puts on a circuit race's Event Options
// (shim/src/event_options.inc); the choice rides the event options channel (eventopts.go, byte 53 of the request).
//
// The race: the first lap is a warmup, nobody goes out. When the first racer completes a lap a 30 s cycle starts; at its end the racer in last place is
// eliminated and the cycle restarts, until two are left. Then the next lap completed by either of them wins. An eliminated racer is not removed: it stays
// in the event, drives on, and is on team 0 (red) while everybody else is on team 1 (blue), so the game's team colours show who is out. The options
// carry a high lap count (lastManLaps) so the stock lap end never ends the race before this does.
const (
	// LastManMinPlayers: a request or a start with fewer racers than this is refused (no event).
	LastManMinPlayers = 2
	// lastManCycleSeconds is one elimination cycle.
	lastManCycleSeconds = 30.0
	// lastManKeep is how many racers are left when the eliminations stop.
	lastManKeep = 2
	// lastManIdleCounter is that count before the final: longer than any race.
	lastManIdleCounter = 3600.0
	// lastManEndCounter is the game's own "race ends in" count after the first racer finished the final lap, in seconds.
	lastManEndCounter = 3.0
	// lastManFinishWait is how long after the winner's lap the race waits for the game to finish a racer by itself before it ends the race here.
	lastManFinishWait = 20.0
	// lastManMaxSeconds ends a race that never ends by itself (a racer that stopped driving).
	lastManMaxSeconds = 1800.0
	// lastManLaps is the lap count the options carry (the game's maximum, gameopts.MaxLaps).
	lastManLaps = gameopts.MaxLaps

	// the teams the game colours: team 0 red, team 1 blue (events.go AssignTeams).
	lastManTeamOut   = 0
	lastManTeamAlive = 1

	eventoptsModeNone = 255 // the request's mode byte: nothing to say
)

// Last Man Standing phases.
const (
	lmWarmup = iota // the first lap
	lmCycle         // 30 s cycles
	lmFinal         // two left: the next lap completed wins
)

// LastManState is the running Last Man Standing event.
type LastManState struct {
	Phase     int
	CycleAt   float64 // when the running cycle ends (mono)
	Started   bool    // the warmup lap pop-up was sent
	Out       map[*Peer]bool
	OutOrder  []*Peer       // eliminated, first out first
	FinalLaps map[*Peer]int // laps each racer had when the final began
	EndAt     *float64      // the winner is known: the race ends then
	Winner    *Peer
}

// lmSavedOptions is what the leader's options said before Last Man Standing wrote its own (restored when the event is over).
type lmSavedOptions struct {
	Laps     uint64
	HasLaps  bool
	Teams    uint64
	HasTeams bool
}

// lmAlive are the racers still in: connected, not eliminated, not quit.
func (w *World) lmAlive() []*Peer {
	ev := w.Event
	var out []*Peer
	for _, q := range ev.People {
		if q.Connected && !ev.LastMan.Out[q] && !ev.Quit[q] {
			out = append(out, q)
		}
	}
	return out
}

func (w *World) lmLaps(q *Peer) int {
	l := 0
	if w.Event.Laps != nil {
		l, _ = w.Event.Laps.Get(q)
	}
	return l
}

// lmName is the racer's gamertag for the notices.
func (w *World) lmName(q *Peer) string {
	if w.Hub != nil {
		if n := w.Hub.Gamertags[q.Xuid]; n != "" {
			return n
		}
	}
	return fmt.Sprintf("Player %d", q.Owner)
}

// lmLast is the racer in last place among the given ones: the least progress, then the fewest laps, then the latest owner.
func (w *World) lmLast(alive []*Peer) *Peer {
	ev := w.Event
	ranked := append([]*Peer(nil), alive...)
	sort.SliceStable(ranked, func(i, j int) bool {
		a, b := ranked[i], ranked[j]
		if pa, pb := ev.Progress[a], ev.Progress[b]; pa != pb {
			return pa > pb
		}
		if la, lb := w.lmLaps(a), w.lmLaps(b); la != lb {
			return la > lb
		}
		return a.Owner < b.Owner
	})
	return ranked[len(ranked)-1]
}

// lmPlace is a racer's place among the racers still in (1 = leading) and how many are in.
func (w *World) lmPlace(q *Peer) (int, int) {
	ev := w.Event
	alive := w.lmAlive()
	ranked := append([]*Peer(nil), alive...)
	sort.SliceStable(ranked, func(i, j int) bool {
		a, b := ranked[i], ranked[j]
		if pa, pb := ev.Progress[a], ev.Progress[b]; pa != pb {
			return pa > pb
		}
		return w.lmLaps(a) > w.lmLaps(b)
	})
	for i, p := range ranked {
		if p == q {
			return i + 1, len(ranked)
		}
	}
	return 0, len(ranked)
}

// wantsLastMan says whether the player's newest Game Type choice is Last Man Standing and fresh enough to belong to a race it requests now.
func (p *Peer) wantsLastMan(now float64) bool {
	st := p.Eventopts
	return st != nil && st.Mode == 1 && now-st.ModeAt <= eventoptsFresh
}

// SetLastMan is the leader's Game Type choice for the world's pending or running event; one line when it changes. A change before the start
// is written into the lobby's options at once.
func (w *World) SetLastMan(on bool, leader *Peer, why string, resend bool) {
	if w.LastMan == on {
		return
	}
	w.LastMan = on
	word := "plays as a normal race"
	if on {
		word = "is Last Man Standing"
	}
	w.ev("last_man", kv("on", on), kv("leader", leader.Owner))
	w.Logf("event options: the event of leader owner %d %s (%s)", leader.Owner, word, why)
	if resend && w.Event == nil && w.GameOptions != nil && !w.Roadtrip {
		w.applyMode()
		for _, q := range w.Peers.Values() {
			if q.Connected {
				w.SendGameOptions(q, nil)
			}
		}
	}
}

// modeOptions is the options with the event's game type written into them. Last Man Standing: laps end condition with the maximum lap count and
// two teams (so the game colours the racers by team). A normal race: what Last Man Standing wrote is taken back out, to what the leader had set.
func (w *World) modeOptions(size int, payload bits.Int) (int, bits.Int, error) {
	laps, hasLaps, err := gameopts.Var(size, payload, gameopts.NumLapsID)
	if err != nil {
		return 0, nil, err
	}
	teams, hasTeams, err := gameopts.Var(size, payload, gameopts.NumTeamsID)
	if err != nil {
		return 0, nil, err
	}
	et, err := gameopts.EndConditionType(size, payload)
	if err != nil {
		return 0, nil, err
	}
	if w.LastMan {
		if w.lastManPrev == nil && !(hasLaps && (laps == lastManLaps || (w.lmFinalLaps > 0 && laps == w.lmFinalLaps))) {
			w.lastManPrev = &lmSavedOptions{Laps: laps, HasLaps: hasLaps, Teams: teams, HasTeams: hasTeams}
		}
		if et == nil || *et != 1 {
			if size, payload, err = gameopts.ForceEndCondition(size, payload, 1); err != nil {
				return 0, nil, err
			}
		}
		want := uint64(lastManLaps)
		if w.lmFinalLaps > 0 {
			want = w.lmFinalLaps
		}
		if !hasLaps || laps != want {
			if size, payload, err = gameopts.SetVar(size, payload, gameopts.NumLapsID, want); err != nil {
				return 0, nil, err
			}
		}
		if !hasTeams || teams != 2 {
			if size, payload, err = gameopts.SetVar(size, payload, gameopts.NumTeamsID, 2); err != nil {
				return 0, nil, err
			}
		}
		// the game's own countdown after the first racer finishes: long while racers are eliminated (an eliminated racer is finished by the shim and must not
		// start the end for everybody), a few seconds in the final lap [guess: the game reads it when the first racer finishes]
		counter := lastManIdleCounter
		if w.lmFinalLaps > 0 {
			counter = lastManEndCounter
		}
		if s2, p2, err := gameopts.SetVar(size, payload, gameopts.EndRaceCounterID, uint64(math.Float32bits(float32(counter)))); err == nil {
			size, payload = s2, p2
		}
		return size, payload, nil
	}
	if p := w.lastManPrev; p != nil {
		w.lastManPrev = nil
		if hasLaps && (laps == lastManLaps || (w.lmFinalLaps > 0 && laps == w.lmFinalLaps)) && p.HasLaps {
			if size, payload, err = gameopts.SetVar(size, payload, gameopts.NumLapsID, p.Laps); err != nil {
				return 0, nil, err
			}
			w.FreeRoamLaps = int64(p.Laps)
		}
		if hasTeams && teams == 2 {
			t := uint64(0)
			if p.HasTeams {
				t = p.Teams
			}
			if size, payload, err = gameopts.SetVar(size, payload, gameopts.NumTeamsID, t); err != nil {
				return 0, nil, err
			}
		}
	}
	w.lmFinalLaps = 0
	return size, payload, nil
}

// applyMode writes the game type into the stored lobby options.
func (w *World) applyMode() {
	if w.GameOptions == nil || w.Roadtrip {
		return
	}
	size, payload, err := w.modeOptions(w.GameOptions.Size, w.GameOptions.Payload)
	if err != nil {
		w.Warnf("event options: the game type could not be written into the options (%v); the options stay", err)
		return
	}
	w.GameOptions = &gameopts.Options{Size: size, Payload: payload}
	if et, err := gameopts.EndConditionType(size, payload); err == nil && et != nil {
		w.FreeRoamEndCondition = int64(*et)
	}
	if l, ok, err := gameopts.Var(size, payload, gameopts.NumLapsID); err == nil && ok && l >= 1 {
		w.FreeRoamLaps = int64(l)
	}
}

// lastManRacers is the number of racers a start would take now: the leader and every client that reported Ready.
func (w *World) lastManRacers(leader *Peer) int {
	n := 1
	for _, q := range w.Peers.Values() {
		if q != leader && q.Connected && q.ConsoleVars[4] {
			n++
		}
	}
	return n
}

// lastManLobby is the number of players that could race now: connected clients that are in the world.
func (w *World) lastManLobby() int {
	n := 0
	for _, q := range w.Peers.Values() {
		if q.Connected && q.Entered {
			n++
		}
	}
	return n
}

// refuseLastMan turns the pick down: fewer than LastManMinPlayers can race, so there is no event (a Last Man Standing race is never run as a
// normal race behind the leader's back). The options go back to a normal race for whoever sets up next, and the leader is told why.
func (w *World) refuseLastMan(leader *Peer, n int, when string) {
	w.SetLastMan(false, leader, fmt.Sprintf("refused at the %s: %d player(s), Last Man Standing needs %d", when, n, LastManMinPlayers), false)
	w.applyMode()
	for _, q := range w.Peers.Values() {
		if q.Connected {
			w.SendGameOptions(q, nil)
		}
	}
	w.lmToast(leader, lmKindInfo, 0, "Last man standing", fmt.Sprintf("Needs %d racers", LastManMinPlayers))
}

// lastManShort runs at the event start: with fewer than LastManMinPlayers racers there is no event. -> true when it ended the start.
func (w *World) lastManShort(leader *Peer) bool {
	if !w.LastMan || w.Roadtrip {
		return false
	}
	n := w.lastManRacers(leader)
	if n >= LastManMinPlayers {
		return false
	}
	w.refuseLastMan(leader, n, "event start")
	w.EndEvent(fmt.Sprintf("Last Man Standing needs %d racers, %d ready", LastManMinPlayers, n), false)
	return true
}

// lastManAssignTeams puts every racer on the alive team at the start (the event's stock team reset runs before this).
func (w *World) lastManAssignTeams(people []*Peer) {
	for _, q := range people {
		w.SetPlayerTeam(q, lastManTeamAlive)
	}
}

// lastManEliminate takes q out of the race: it stays in the event on the red team, the others are told.
func (w *World) lastManEliminate(q *Peer, now float64) {
	st := w.Event.LastMan
	st.Out[q] = true
	st.OutOrder = append(st.OutOrder, q)
	w.SetPlayerTeam(q, lastManTeamOut)
	left := len(w.lmAlive())
	w.ev("last_man_out", kv("owner", q.Owner), kv("left", left))
	w.Logf("last man standing: owner %d eliminated (laps %d, progress %.3f); %d racer(s) left", q.Owner, w.lmLaps(q), w.Event.Progress[q], left)
	for _, p := range w.Event.People { // the game's own pop-up, to the others: the eliminated racer's own HUD says it
		if p != q && p.Connected {
			w.lmToast(p, lmKindOut, 0, lmClip(w.lmName(q), 15)+" eliminated!", "")
		}
	}
}

// lastManSetLaps writes the lap count into the options and sends them to every client: the final lap is the game's own last lap, so the game finishes the
// racers itself (its own finish, results and end counter) when they complete it. [guess: the game takes a changed lap count during a race; the log says
// what the clients do, and lastManTick ends the race here when none finishes]
func (w *World) lastManSetLaps(n int) {
	if n > gameopts.MaxLaps {
		n = gameopts.MaxLaps
	}
	w.lmFinalLaps = uint64(n)
	w.applyMode()
	for _, q := range w.Peers.Values() {
		if q.Connected {
			w.SendGameOptions(q, nil)
		}
	}
	w.Logf("last man standing: the lap count is now %d, the final lap", n)
}

// lastManFinal starts the final: the next lap completed by a racer still in wins.
func (w *World) lastManFinal(now float64) {
	st := w.Event.LastMan
	st.Phase = lmFinal
	st.FinalLaps = map[*Peer]int{}
	for _, q := range w.lmAlive() {
		st.FinalLaps[q] = w.lmLaps(q)
	}
	final := 1
	for _, n := range st.FinalLaps {
		if n+1 > final {
			final = n + 1
		}
	}
	w.lastManSetLaps(final)
	w.Logf("last man standing: %d racer(s) left, the next lap completed wins", len(st.FinalLaps))
}

// lastManTick runs the race: the warmup lap, the 30 s cycles, the final, and the end.
func (w *World) lastManTick(now float64) bool {
	ev := w.Event
	st := ev.LastMan
	alive := w.lmAlive()
	switch {
	case len(alive) == 0:
		w.EndRace("last man standing: nobody left in the race")
		return false
	case ev.RacingSince != 0 && now-ev.RacingSince > lastManMaxSeconds:
		w.EndRace("last man standing: time cap")
		return false
	case st.EndAt != nil:
		// the winner is known and the game finishes the racers itself (its lap count is the final lap). The racers that were eliminated finished long ago, so the
		// stock end rules (first finisher plus a limit) would end the race at once: only the racers still in count. When none of them finishes, the game did
		// not take the lap count and the race is ended here.
		fin, first := 0, math.Inf(1)
		for _, q := range alive {
			if t, ok := ev.Finished.Get(q); ok {
				fin++
				first = math.Min(first, t)
			}
		}
		switch {
		case fin == len(alive):
			w.EndRace("last man standing: everybody still in finished")
		case fin == 0 && now >= *st.EndAt+lastManFinishWait:
			w.EndRace("last man standing: the game did not finish the race after the final lap")
		case fin > 0 && now >= first+RaceLastFinisherSecs:
			w.EndRace("last man standing: time limit after the first finisher among the racers still in")
		}
		return false
	}
	if !st.Started {
		st.Started = true
	}
	switch st.Phase {
	case lmWarmup:
		for _, q := range alive {
			if w.lmLaps(q) >= 1 {
				st.Phase, st.CycleAt = lmCycle, now+lastManCycleSeconds
				w.Logf("last man standing: owner %d completed the warmup lap; the first %.0f s cycle starts, %d racer(s) in", q.Owner, lastManCycleSeconds, len(alive))
				break
			}
		}
	case lmCycle:
		if len(alive) <= lastManKeep {
			w.lastManFinal(now)
			return false
		}
		last := w.lmLast(alive)
		if now >= st.CycleAt {
			w.lastManEliminate(last, now)
			st.CycleAt = now + lastManCycleSeconds
			if len(w.lmAlive()) <= lastManKeep {
				w.lastManFinal(now)
			}
		}
	case lmFinal:
		for _, q := range alive {
			if w.lmLaps(q) > st.FinalLaps[q] {
				t := now
				st.EndAt, st.Winner = &t, q
				w.Logf("last man standing: owner %d completed the final lap and wins", q.Owner)
				break
			}
		}
	}
	return false
}
