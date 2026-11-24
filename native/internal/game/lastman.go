package game

import (
	"fmt"

	"fh2mp/internal/bits"
	"fh2mp/internal/gameopts"
)

// Last Man Standing: the game's own cut Elimination mode (end condition 3, CEliminationEndCondition game+0x97d0e0, update game+0x996b70; the
// game ships a preset for it, GameTypePreset 9 with TrackFilterType Circuit in GameOptionPresets.xml). The leader picks it on the Game Type row
// the shim puts on a circuit race's Event Options (shim/src/event_options.inc), the choice rides the event options channel (eventopts.go, byte
// 53 of the request) and the server then writes end condition 3 into the lobby's GameOptions, so every game builds the Elimination end condition.
//
// What each game does with it [I from the decompile, not yet seen in a game]: it counts, from every racer's lap data, how many racers are behind
// the round, and drops the local player when the survivors fall below that player's place; one survivor wins. The server follows the same count
// from the LapScore messages it already reads (lastManSurvivors) only to end the race, because the stock end rules (everybody finished, the
// time after the first finisher) would end an Elimination event early.
const (
	// LastManMinPlayers: a request or a start with fewer racers than this is refused (no event); two is a duel, the least that can eliminate anybody.
	LastManMinPlayers = 2
	// lastManEndDelay is how long the race runs on after one survivor is left: the game's own win delay is 2 s (CEliminationEndCondition's +8).
	lastManEndDelay = 3.0
	// lastManMaxSeconds ends an Elimination race that never reaches one survivor (a racer that stopped driving).
	lastManMaxSeconds = 1800.0

	eventoptsModeNone = 255 // the request's mode byte: nothing to say
)

// LastManState is the running Last Man Standing event.
type LastManState struct {
	Survivors int      // the last count (-1 before the first)
	EndAt     *float64 // one survivor is left: the race ends then
}

// lastManSurvivors is the number of racers still in after the laps done so far, by the count of CEliminationEndCondition's update (game+0x996b70):
// for each round r below the field size, the round counts the racers that are out or have fewer than r laps; the largest r whose count is at most
// r is the number of racers dropped. laps and out are per racer.
func lastManSurvivors(laps []int, out []bool) int {
	n := len(laps)
	dropped := 0
	for r := 1; r < n; r++ {
		c := 0
		for i := range laps {
			if out[i] || laps[i] < r {
				c++
			}
		}
		if c <= r {
			dropped = r
		}
	}
	return n - dropped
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

// modeOptions is the options with the event's game type written into them: end condition 3 for Last Man Standing, and a stale 3 taken back out
// when the event is a normal race (nothing in the game's own menus offers 3, so one that is there is left over from an earlier event).
func (w *World) modeOptions(size int, payload bits.Int) (int, bits.Int, error) {
	et, err := gameopts.EndConditionType(size, payload)
	if err != nil {
		return 0, nil, err
	}
	preset, hasPreset, err := gameopts.GameTypePreset(size, payload)
	if err != nil {
		return 0, nil, err
	}
	bigger, hasBigger, err := gameopts.Var(size, payload, gameopts.ScoringBiggerIsBetterID)
	if err != nil {
		return 0, nil, err
	}
	if w.LastMan {
		if et == nil || *et != gameopts.EndConditionElimination {
			if size, payload, err = gameopts.ForceEndCondition(size, payload, gameopts.EndConditionElimination); err != nil {
				return 0, nil, err
			}
		}
		// the game's own Elimination preset (GameTypePreset 9) goes with it, which is what the HUD's Elimination banners may key on [G]
		if lastManPreset && (!hasPreset || preset != gameopts.GameTypePresetElimination) {
			if size, payload, err = gameopts.ForceGameTypePreset(size, payload, gameopts.GameTypePresetElimination); err != nil {
				return 0, nil, err
			}
		}
		// The game's Elimination ranks the cars the wrong way round on dev (the two leaders were the ones eliminated, 2026-11-24): the scoring
		// direction is turned the other way [G: which variable; FH2MP_LMS_BIGGER=0 leaves it alone].
		if lastManBigger && (!hasBigger || bigger != 1) {
			return gameopts.SetVar(size, payload, gameopts.ScoringBiggerIsBetterID, 1)
		}
		return size, payload, nil
	}
	if et != nil && *et == gameopts.EndConditionElimination {
		if size, payload, err = gameopts.ForceEndCondition(size, payload, 1); err != nil {
			return 0, nil, err
		}
	}
	if hasPreset && preset == gameopts.GameTypePresetElimination {
		if size, payload, err = gameopts.ForceGameTypePreset(size, payload, 0); err != nil {
			return 0, nil, err
		}
	}
	if hasBigger && bigger == 1 {
		return gameopts.SetVar(size, payload, gameopts.ScoringBiggerIsBetterID, 0)
	}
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
	} else if !w.LastMan && w.FreeRoamEndCondition == gameopts.EndConditionElimination {
		w.FreeRoamEndCondition = 1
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
	w.NotifyPlayer(leader, "lastman", 10, fmt.Sprintf("Last Man Standing needs %d racers.", LastManMinPlayers))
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

// lastManTick is the end rule of a Last Man Standing race: it ends when one racer is left, nobody is, or the time cap passes.
func (w *World) lastManTick(now float64) {
	ev := w.Event
	st := ev.LastMan
	var laps []int
	var out []bool
	alive := 0
	for _, q := range ev.People {
		l := 0
		if ev.Laps != nil {
			l, _ = ev.Laps.Get(q)
		}
		// A racer whose game sent its final score is the winner as much as a dropped one (nothing says which): only a racer that left is out of the count, the laps tell
		// the rest. Counting it out ended the race wrongly in a duel (the winner finished, "2 of 2 still in", the race never ended; dev 2026-11-24).
		gone := !q.Connected || ev.Quit[q]
		laps = append(laps, l)
		out = append(out, gone)
		if !gone && !ev.Finished.Has(q) {
			alive++
		}
	}
	s := lastManSurvivors(laps, out)
	if s != st.Survivors {
		st.Survivors = s
		w.Logf("last man standing: %d of %d racer(s) still in (laps %v)", s, len(laps), laps)
	}
	if s <= 1 && st.EndAt == nil {
		t := now + lastManEndDelay
		st.EndAt = &t
	}
	switch {
	case st.EndAt != nil && now >= *st.EndAt:
		w.EndRace("last man standing: one racer left")
	case alive == 0:
		w.EndRace("last man standing: nobody left in the race")
	case ev.RacingSince != 0 && now-ev.RacingSince > lastManMaxSeconds:
		w.EndRace("last man standing: time cap")
	}
}

// lastManPreset writes GameTypePreset 9 (the game's Elimination preset) beside end condition 3; FH2MP_LMS_PRESET=0 leaves it out.
var lastManPreset = envStr("FH2MP_LMS_PRESET", "1") != "0"

// lastManBigger turns the scoring direction (ScoringOptions BiggerIsBetter) the other way in a Last Man Standing event; FH2MP_LMS_BIGGER=0 leaves it out.
var lastManBigger = envStr("FH2MP_LMS_BIGGER", "1") != "0"
