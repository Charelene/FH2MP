package game

// FH2MP Eliminator: a last-car-standing mode inside an Online Free Roam world. See docs/eliminator/design.md.
//
// The groundwork is Trinculo54's (Avalon), PR 512: the state machine's skeleton and phases, the FH2MPEL1 side channel with its handler and
// frozen vectors, which worlds host a match (a Free Roam world named elim-...), forgetting a player who goes. The referee on top of it is
// FH2MP's (2026-11-19): head-to-heads to a road node judged from the cars' positions, the shrinking area and its damage, eliminations with
// their reasons and places, the final race, car-drop pickups the server sees, and the group route the game draws to the destination.
//
// The rules follow what FH4 keeps of its own Eliminator (Notion "FH4 PC build: static analysis and capture notes"): its state and enums are
// in the FH4 exe, its rules engine ran on Microsoft's servers and is not. From FH4 [confirmed names, FH4 PC build strings and tables]:
// health 0..63, the elimination reasons (no health, lost head-to-head, aborted head-to-head, debug, lost final race, head-to-head timeout),
// arena stages that shrink to a target radius after a wait, a head-to-head race time, a final race, position rewards. From FH4
// [inferred there]: being outside the area drains health, the head-to-head winner takes the loser's car level. Every number in
// elimTuning is ours, picked for FH2's map and lobby sizes, and each has an FH2MP_EL_* switch.
//
// A match is a Free Roam world of its own whose name starts with ElimWorldPrefix: only such a world has an Eliminator (Hub.WorldFor) and
// answers the side channel. There is no lobby type for the mode: the type only picks the session the game builds, and the six the game
// knows are taken. Not built yet: matchmaking (players are sent with the control message "assign <xuid> elim-..."), car drops as objects
// in the world and the car swap their level stands for, cameras, sounds.

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"sort"
	"strings"

	"fh2mp/internal/diag"
	"fh2mp/internal/navgraph"
)

// ElimWorldPrefix starts the name of every Eliminator match's world (a Free Roam world, lobby type 2).
// Private games' names are UUIDs, so no other lobby's name starts with it.
const ElimWorldPrefix = "elim-"

// Side-channel constants, kept in lockstep with shim/src/eliminator_wire.h.
const (
	elimMagic       = "FH2MPEL1"
	elimBase        = 58
	elimRequest     = elimBase + sideMacSize
	elimYou         = 28 // reply only, after the base: the asking player's block (snapshot lays it out)
	elimRecord      = 12
	elimDropMax     = 24
	elimLimit       = elimBase + elimYou + elimRecord*elimDropMax + sideMacSize
	elimMinInterval = 0.05 // s between two requests of one player that are acted on
)

// Reply flags (reply byte 56), mirrored by EL_FLAG_* in eliminator_wire.h.
const (
	elimFlagShrinking  = 1  // the play area still has steps to shrink
	elimFlagEliminated = 2  // the asking player is out
	elimFlagJoined     = 4  // the asking player is in the mode
	elimFlagOutside    = 8  // the asking player's car is outside the area and losing health
	elimFlagReach      = 16 // another car still in and not racing is within challenge reach of the asking player's (a challenge would find it)
)

// Eliminator phases (reply byte 53), mirrored by EL_PHASE_* in eliminator_wire.h.
const (
	ElimPhaseNone     = 0
	ElimPhaseWaiting  = 1
	ElimPhaseDropping = 2
	ElimPhaseActive   = 3
	ElimPhaseFinal    = 4 // the final race to one destination for everybody still in (head-to-heads run inside Active, two cars each)
	ElimPhaseFinished = 5
)

// Eliminator commands (request byte 53), mirrored by EL_CMD_* in eliminator_wire.h.
const (
	ElimCmdJoin      = 1
	ElimCmdLeave     = 2
	ElimCmdReady     = 3
	ElimCmdChallenge = 4 // arg0 = target owner id (1..254), 0 = the nearest player in reach
	ElimCmdAccept    = 5 // arg0 = challenger owner id, 0 = whoever challenged this player
	ElimCmdDecline   = 6 // arg0 = challenger owner id, 0 = whoever challenged this player
	ElimCmdDropClaim = 7 // arg0 = drop id
)

// Why a player is out (reply "you" byte 4), FH4's elimination reasons in FH4's order from 1 (4 is FH4's debug reason, unused).
const (
	ElimOutNone              = 0
	ElimOutNoHealth          = 1
	ElimOutLostHeadToHead    = 2
	ElimOutAbortedHeadToHead = 3
	ElimOutLostFinalRace     = 5
	ElimOutHeadToHeadTimeout = 6
)

var elimOutNames = map[int]string{ElimOutNoHealth: "no health left outside the area", ElimOutLostHeadToHead: "lost a head-to-head",
	ElimOutAbortedHeadToHead: "left a head-to-head", ElimOutLostFinalRace: "lost the final race", ElimOutHeadToHeadTimeout: "farther from the destination when a head-to-head ran out of time"}

// Duel kinds (reply "you" byte 5).
const (
	elimDuelNone  = 0
	elimDuelHead  = 1
	elimDuelFinal = 2
)

// Mode limits that are not tuning.
const (
	ElimTiers          = 6 // car class tiers, D (0) .. S2 (5)
	ElimDropCount      = 12
	ElimDropRespawnS   = 30.0
	ElimWaitMinPlayers = 2
	ElimHealthMax      = 63 // FH4's health field, 0..63
	elimArriveDy       = 15.0
)

// ElimTuning is every number of the rules (ours; see the file comment).
type ElimTuning struct {
	LobbyS       float64   // Waiting: from the second join to the drop
	DropS        float64   // Dropping -> Active
	StageWaitS   float64   // an area stage holds this long ...
	ShrinkS      float64   // ... then shrinks to the next radius over this long
	Radii        []float64 // area radius of each stage, metres; the first grows to take in every joined car
	DrainPerS    float64   // health lost a second outside the area at stage 0, half again for each stage shrunk
	ChallengeM   float64   // a challenge reaches a car this close
	AnswerS      float64   // a challenge stands this long
	DuelMinM     float64   // a head-to-head's destination, straight-line from the two cars' midpoint
	DuelMaxM     float64
	ArriveM      float64 // a car this close (flat) to the destination node has arrived
	FinalPlayers int     // the final race starts once this many or fewer are in ...
	FinalStage   int     // ... and the area has shrunk this many times
	PickupM      float64 // a car this close to a car drop takes it
}

func elimTuning() ElimTuning {
	return ElimTuning{
		LobbyS: envFloat("FH2MP_EL_LOBBY_S", 30), DropS: envFloat("FH2MP_EL_DROP_S", 3),
		StageWaitS: envFloat("FH2MP_EL_STAGE_WAIT_S", 75), ShrinkS: envFloat("FH2MP_EL_SHRINK_S", 25),
		Radii:     []float64{3500, 2600, 1900, 1300, 850, 500},
		DrainPerS: envFloat("FH2MP_EL_DRAIN", 63.0/30), ChallengeM: envFloat("FH2MP_EL_CHALLENGE_M", 150), AnswerS: envFloat("FH2MP_EL_ANSWER_S", 20),
		DuelMinM: envFloat("FH2MP_EL_DUEL_MIN_M", 800), DuelMaxM: envFloat("FH2MP_EL_DUEL_MAX_M", 1800), ArriveM: envFloat("FH2MP_EL_ARRIVE_M", 25),
		FinalPlayers: envInt("FH2MP_EL_FINAL_PLAYERS", 3), FinalStage: envInt("FH2MP_EL_FINAL_STAGE", 3), PickupM: envFloat("FH2MP_EL_PICKUP_M", 15),
	}
}

// duelLimit is how long a race to a destination this far away (straight line) may take: road detours at about 15 m/s plus 30 s.
func duelLimit(dist float64) float64 { return 30 + dist/15 }

var elimLog = diag.Get("eliminator")

// EliminatorDrop is one car drop: a class-tier pickup the server places on a road node inside the area.
type EliminatorDrop struct {
	ID    uint8
	Class uint8
	X, Z  float32
}

// EliminatorPlayer is one participant's Eliminator state, keyed by peer.Owner.
type EliminatorPlayer struct {
	Owner        int
	Tier         int // car class tier 0..ElimTiers-1
	ChallengedBy int // owner id of the challenger, 0 = none
	ChallengedAt float64
	Eliminated   bool
	Out          int     // why (ElimOut*), once Eliminated
	Place        int     // the place the player finished in, once out (how many were still in, this one included) or won (1)
	Health       float64 // 0..ElimHealthMax
	Duel         *ElimDuel
}

// ElimDuel is a race to one road node: a head-to-head of two cars, or the final race of everybody still in.
type ElimDuel struct {
	Racers []int // owner ids
	Node   navgraph.Node
	Start  float64
	Limit  float64 // seconds
	Final  bool
}

// ElimEvent is something the world does for the mode: a log line, and the group route of some players set to a node (0 = cleared).
type ElimEvent struct {
	Text  string
	Route []int
	Node  int32
	Level int
}

// Eliminator is the server-authoritative state of one world's Eliminator mode. It is owned by that world's goroutine (the
// one-world-one-goroutine rule); the side-channel handler, World.Tick and World.dropPeer are the only callers.
type Eliminator struct {
	Phase   int
	Area    int // shrinks done, 0..len(Radii)-1
	Players map[int]*EliminatorPlayer
	Drops   []EliminatorDrop
	Duels   []*ElimDuel
	Winner  int
	Nodes   []navgraph.Node // the paved road nodes (Hub.roadNodes); none: no destinations, so no head-to-heads and no final race
	Centre  [2]float64      // x, z of the area's centre
	Events  []ElimEvent     // for the world to act on (World.elimFlush)

	tune       ElimTuning
	radius0    float64 // stage 0's radius, grown to take in every joined car at the drop
	nextDropID uint8
	dropAt     float64 // monotonic: next drop respawn/placement
	stageAt    float64 // monotonic: when the current area stage began
	phaseAt    float64 // monotonic: when the current phase began
	lobbyAt    float64 // monotonic: when Waiting drops, 0 = fewer than ElimWaitMinPlayers joined
	lastTick   float64
	pos        map[int][3]float64 // the joined players' car positions at the last tick
	rng        Rand
}

// NewEliminator makes a waiting Eliminator for a world.
func NewEliminator(rng Rand) *Eliminator {
	t := elimTuning()
	return &Eliminator{Phase: ElimPhaseWaiting, Players: map[int]*EliminatorPlayer{}, rng: rng, tune: t, radius0: t.Radii[0], pos: map[int][3]float64{}}
}

func (e *Eliminator) emit(level int, format string, a ...any) {
	e.Events = append(e.Events, ElimEvent{Text: fmt.Sprintf(format, a...), Level: level})
}

func (e *Eliminator) route(owners []int, node int32) {
	e.Events = append(e.Events, ElimEvent{Route: append([]int(nil), owners...), Node: node})
}

var elimPhaseNames = map[int]string{ElimPhaseWaiting: "Waiting", ElimPhaseDropping: "Dropping", ElimPhaseActive: "Active", ElimPhaseFinal: "Final race", ElimPhaseFinished: "Finished"}

func (e *Eliminator) setPhase(p int, now float64, why string) {
	e.emit(diag.Info, "phase %s -> %s: %s (%d of %d player(s) still in)", elimPhaseNames[e.Phase], elimPhaseNames[p], why, e.remaining(), len(e.Players))
	e.Phase, e.phaseAt = p, now
}

// remaining counts the players still in the mode (not eliminated).
func (e *Eliminator) remaining() int {
	n := 0
	for _, p := range e.Players {
		if !p.Eliminated {
			n++
		}
	}
	return n
}

func flat(a [3]float64, x, z float64) float64 { return math.Hypot(a[0]-x, a[2]-z) }

// Radius is the area's radius now: each stage holds for StageWaitS, then shrinks to the next stage's radius over ShrinkS.
func (e *Eliminator) Radius(now float64) float64 {
	r := e.tune.Radii
	cur := e.radius0
	if e.Area > 0 {
		cur = r[e.Area]
	}
	if e.Area+1 >= len(r) || (e.Phase != ElimPhaseActive && e.Phase != ElimPhaseFinal) {
		return cur
	}
	f := (now - e.stageAt - e.tune.StageWaitS) / e.tune.ShrinkS
	if f <= 0 {
		return cur
	}
	return cur + (r[e.Area+1]-cur)*math.Min(f, 1)
}

// shrink finishes a stage once its shrink is over.
func (e *Eliminator) shrink(now float64) {
	if e.Area+1 < len(e.tune.Radii) && now-e.stageAt >= e.tune.StageWaitS+e.tune.ShrinkS {
		e.Area++
		e.stageAt = now
		e.emit(diag.Info, "area stage %d: radius %.0f m around (%.0f, %.0f)", e.Area, e.tune.Radii[e.Area], e.Centre[0], e.Centre[1])
	}
}

// nearestNode is the paved node closest (flat) to x, z; ok false without a node table.
func (e *Eliminator) nearestNode(x, z float64) (navgraph.Node, bool) {
	best, bestD := navgraph.Node{}, math.Inf(1)
	for _, n := range e.Nodes {
		if d := math.Hypot(float64(n.X)-x, float64(n.Z)-z); d < bestD {
			best, bestD = n, d
		}
	}
	return best, len(e.Nodes) > 0
}

// elimCentreRoads is how many paved nodes the final area must hold around the centre, so the final race has somewhere to go (at the map's
// east edge, Montellino, the node nearest the cars had too few: no final race could start).
const elimCentreRoads = 25

// centreNode is the paved node nearest x, z with at least elimCentreRoads paved nodes within the last area's radius; the nearest node when
// none of the 200 nearest has; ok false without a node table.
func (e *Eliminator) centreNode(x, z float64) (navgraph.Node, bool) {
	if len(e.Nodes) == 0 {
		return navgraph.Node{}, false
	}
	order := make([]int, len(e.Nodes))
	for i := range order {
		order[i] = i
	}
	d := func(i int) float64 { return math.Hypot(float64(e.Nodes[i].X)-x, float64(e.Nodes[i].Z)-z) }
	sort.Slice(order, func(a, b int) bool { return d(order[a]) < d(order[b]) })
	last := e.tune.Radii[len(e.tune.Radii)-1]
	for _, i := range order[:min(200, len(order))] {
		c, n := e.Nodes[i], 0
		for _, o := range e.Nodes {
			if math.Hypot(float64(o.X-c.X), float64(o.Z-c.Z)) <= last-100 {
				n++
			}
		}
		if n >= elimCentreRoads {
			return c, true
		}
	}
	return e.Nodes[order[0]], true
}

// drop starts the match: the area is centred on the road node nearest the joined cars' middle that has roads around it for the final race,
// and its first radius takes every car in.
func (e *Eliminator) drop(now float64) {
	var sx, sz float64
	n := 0
	for o := range e.Players {
		if p, ok := e.pos[o]; ok {
			sx, sz, n = sx+p[0], sz+p[2], n+1
		}
	}
	if n > 0 {
		e.Centre = [2]float64{sx / float64(n), sz / float64(n)}
	} else if len(e.Nodes) > 0 {
		for _, nd := range e.Nodes {
			sx, sz = sx+float64(nd.X), sz+float64(nd.Z)
		}
		e.Centre = [2]float64{sx / float64(len(e.Nodes)), sz / float64(len(e.Nodes))}
	}
	if nd, ok := e.centreNode(e.Centre[0], e.Centre[1]); ok {
		e.Centre = [2]float64{float64(nd.X), float64(nd.Z)}
	}
	e.radius0 = e.tune.Radii[0]
	for o := range e.Players {
		if p, ok := e.pos[o]; ok {
			e.radius0 = math.Max(e.radius0, flat(p, e.Centre[0], e.Centre[1])+300)
		}
	}
	for _, p := range e.Players {
		p.Health = ElimHealthMax
	}
	e.setPhase(ElimPhaseDropping, now, fmt.Sprintf("the area is %.0f m around (%.0f, %.0f), %d car position(s) known", e.radius0, e.Centre[0], e.Centre[1], n))
	if len(e.Nodes) == 0 {
		e.emit(diag.Warn, "no road node table (FH2MP_ROADNODES, made by fh2mp-navexport): no head-to-head and no final race can be given a destination, car drops sit at random places")
	}
	e.placeDrops()
}

// placeDrops fills the drop list up to ElimDropCount on paved road nodes inside the area (random places around the centre without a node
// table). Placement uses the world's Rand.
func (e *Eliminator) placeDrops() {
	r := e.Radius(e.lastTick)
	for tries := 0; len(e.Drops) < ElimDropCount && tries < 50*ElimDropCount; tries++ {
		var x, z float64
		if len(e.Nodes) > 0 {
			nd := e.Nodes[e.rng.Intn(len(e.Nodes))]
			x, z = float64(nd.X), float64(nd.Z)
			if math.Hypot(x-e.Centre[0], z-e.Centre[1]) > r-50 {
				continue
			}
		} else {
			ang := e.rng.Float64() * 2 * math.Pi
			rad := math.Sqrt(e.rng.Float64()) * r
			x, z = e.Centre[0]+math.Cos(ang)*rad, e.Centre[1]+math.Sin(ang)*rad
		}
		e.nextDropID++
		if e.nextDropID == 0 || e.nextDropID == 255 {
			e.nextDropID = 1
		}
		e.Drops = append(e.Drops, EliminatorDrop{ID: e.nextDropID, Class: uint8(e.rng.Intn(ElimTiers)), X: float32(x), Z: float32(z)})
	}
	e.dropAt = 0
}

// takeDrop gives a drop's class tier to a player (a higher one only) and schedules its respawn.
func (e *Eliminator) takeDrop(i int, p *EliminatorPlayer, now float64) {
	d := e.Drops[i]
	old := p.Tier
	if int(d.Class) > p.Tier {
		p.Tier = int(d.Class)
	}
	e.Drops = append(e.Drops[:i], e.Drops[i+1:]...)
	e.dropAt = now + ElimDropRespawnS
	e.emit(diag.Info, "owner %d took car drop %d (tier %d): car tier %d -> %d", p.Owner, d.ID, d.Class, old, p.Tier)
}

// pickups: a car that drives over a drop takes it. The server sees every car, so the game needs no pickup detection of its own.
func (e *Eliminator) pickups(now float64) {
	for _, o := range e.order() { // in owner order, so two cars on one drop always give it to the same one
		p := e.Players[o]
		pos, ok := e.pos[o]
		if !ok || p.Eliminated {
			continue
		}
		for i := 0; i < len(e.Drops); i++ {
			if flat(pos, float64(e.Drops[i].X), float64(e.Drops[i].Z)) <= e.tune.PickupM {
				e.takeDrop(i, p, now)
				i--
			}
		}
	}
}

// damage drains the health of a car outside the area; none while it races (its destination is inside, and the race decides), and none before
// the first shrink starts: a car whose position the server learns only after the drop (its game was still loading) may start outside and gets
// the first stage's wait to come in.
func (e *Eliminator) damage(now, dt float64) {
	if e.Area == 0 && now-e.stageAt < e.tune.StageWaitS {
		return
	}
	r := e.Radius(now)
	drain := e.tune.DrainPerS * (1 + 0.5*float64(e.Area)) * dt
	for _, o := range e.order() {
		p := e.Players[o]
		pos, ok := e.pos[o]
		if !ok || p.Eliminated || p.Duel != nil || flat(pos, e.Centre[0], e.Centre[1]) <= r {
			continue
		}
		p.Health -= drain
		if p.Health <= 0 {
			p.Health = 0
			e.eliminate(p, ElimOutNoHealth, now, fmt.Sprintf("%.0f m from the centre, the area is %.0f m", flat(pos, e.Centre[0], e.Centre[1]), r))
		}
	}
}

// order is the player owner ids sorted, so a tick acts the same on every run.
func (e *Eliminator) order() []int {
	out := make([]int, 0, len(e.Players))
	for o := range e.Players {
		out = append(out, o)
	}
	sort.Ints(out)
	return out
}

// eliminate takes a player out: the place is how many were still in, this player included.
func (e *Eliminator) eliminate(p *EliminatorPlayer, why int, now float64, detail string) {
	if p.Eliminated {
		return
	}
	p.Place = e.remaining()
	p.Eliminated, p.Out = true, why
	p.ChallengedBy, p.ChallengedAt = 0, 0
	e.emit(diag.Info, "owner %d is out in place %d: %s (%s); %d still in", p.Owner, p.Place, elimOutNames[why], detail, e.remaining())
}

// pickDestination is a paved node inside the area, as near equally far from each racer (straight line) as the area allows, between lo and hi
// from their middle (DuelMinM..DuelMaxM, narrower in a small area): every paved node inside the area is looked at, and one of the fairest (within
// 25 m of the best spread) is taken at random. When none lies in the band, the fairest node inside the area at least 150 m from the cars' middle.
// ok false without a node table or any node that fits.
func (e *Eliminator) pickDestination(at [][3]float64, now float64) (nd navgraph.Node, spread, lo, hi float64, ok bool) {
	if len(e.Nodes) == 0 || len(at) == 0 {
		return navgraph.Node{}, 0, 0, 0, false
	}
	var mx, mz float64
	for _, p := range at {
		mx, mz = mx+p[0], mz+p[2]
	}
	mx, mz = mx/float64(len(at)), mz/float64(len(at))
	r := e.Radius(now)
	if e.Area+1 < len(e.tune.Radii) {
		r = math.Min(r, e.tune.Radii[e.Area+1]) // inside the area it is shrinking to, so the destination stays in it
	}
	// the band shrinks with the area: a final area of 500 m has no node 800 m from the cars
	lo = math.Min(e.tune.DuelMinM, 0.5*r)
	hi = math.Max(lo+200, math.Min(e.tune.DuelMaxM, 2*r))
	spreadOf := func(x, z float64) float64 {
		near, far := math.Inf(1), 0.0
		for _, p := range at {
			d := flat(p, x, z)
			near, far = math.Min(near, d), math.Max(far, d)
		}
		return far - near
	}
	pick := func(minD, maxD float64) (navgraph.Node, float64, bool) {
		type cand struct {
			n      navgraph.Node
			spread float64
		}
		var cs []cand
		best := math.Inf(1)
		for _, n := range e.Nodes {
			x, z := float64(n.X), float64(n.Z)
			if math.Hypot(x-e.Centre[0], z-e.Centre[1]) > r-100 {
				continue
			}
			if d := math.Hypot(x-mx, z-mz); d < minD || d > maxD {
				continue
			}
			s := spreadOf(x, z)
			cs = append(cs, cand{n, s})
			best = math.Min(best, s)
		}
		var fair []cand
		for _, c := range cs {
			if c.spread <= best+25 {
				fair = append(fair, c)
			}
		}
		if len(fair) == 0 {
			return navgraph.Node{}, 0, false
		}
		c := fair[e.rng.Intn(len(fair))]
		return c.n, c.spread, true
	}
	if nd, spread, ok = pick(lo, hi); ok {
		return nd, spread, lo, hi, true
	}
	nd, spread, ok = pick(150, math.Inf(1))
	return nd, spread, lo, hi, ok
}

// startDuel sends racers to a destination: a head-to-head of two, or the final race. False when the racers' cars or a destination cannot
// be found (then nothing changes).
func (e *Eliminator) startDuel(racers []int, final bool, now float64) bool {
	at := make([][3]float64, 0, len(racers))
	for _, o := range racers {
		p, ok := e.pos[o]
		if !ok {
			e.emit(diag.Info, "race of owners %v not started: owner %d's car position is not known yet", racers, o)
			return false
		}
		at = append(at, p)
	}
	nd, spread, lo, hi, ok := e.pickDestination(at, now)
	if !ok {
		e.emit(diag.Warn, "race of owners %v not started: no paved road node inside the area (%.0f m) and at least 150 m from them (wanted %.0f..%.0f m; %d nodes in the table)", racers, e.Radius(now), lo, hi, len(e.Nodes))
		return false
	}
	far := 0.0
	for _, p := range at {
		far = math.Max(far, flat(p, float64(nd.X), float64(nd.Z)))
	}
	d := &ElimDuel{Racers: append([]int(nil), racers...), Node: nd, Start: now, Limit: duelLimit(far), Final: final}
	e.Duels = append(e.Duels, d)
	for _, o := range racers {
		e.Players[o].Duel = d
		e.Players[o].ChallengedBy, e.Players[o].ChallengedAt = 0, 0
	}
	kind := "head-to-head"
	if final {
		kind = "final race"
	}
	e.emit(diag.Info, "%s of owners %v to road node %d at (%.0f, %.0f): %.0f m for the farthest car, the cars' distances differ by %.0f m, %.0f s to get there", kind, racers, nd.ID, nd.X, nd.Z, far, spread, d.Limit)
	e.route(racers, nd.ID)
	return true
}

// endDuel takes a race off the board and clears its racers' group routes.
func (e *Eliminator) endDuel(d *ElimDuel) {
	for i, x := range e.Duels {
		if x == d {
			e.Duels = append(e.Duels[:i], e.Duels[i+1:]...)
			break
		}
	}
	var left []int
	for _, o := range d.Racers {
		if p, ok := e.Players[o]; ok && p.Duel == d {
			p.Duel = nil
			left = append(left, o)
		}
	}
	if len(left) > 0 {
		e.route(left, 0)
	}
}

// arrived reports whether a car is at the race's destination node.
func (e *Eliminator) arrived(pos [3]float64, d *ElimDuel) bool {
	return flat(pos, float64(d.Node.X), float64(d.Node.Z)) <= e.tune.ArriveM && math.Abs(pos[1]-float64(d.Node.Y)) <= elimArriveDy
}

// judge ends the races a car has finished or whose time ran out.
func (e *Eliminator) judge(now float64) {
	for _, d := range append([]*ElimDuel(nil), e.Duels...) {
		var in []int
		for _, o := range d.Racers {
			if p, ok := e.Players[o]; ok && !p.Eliminated && p.Duel == d {
				in = append(in, o)
			}
		}
		dist := func(o int) float64 {
			if pos, ok := e.pos[o]; ok {
				return flat(pos, float64(d.Node.X), float64(d.Node.Z))
			}
			return math.Inf(1)
		}
		winner := 0
		for _, o := range in {
			if pos, ok := e.pos[o]; ok && e.arrived(pos, d) && (winner == 0 || dist(o) < dist(winner)) {
				winner = o
			}
		}
		timeUp := now-d.Start >= d.Limit
		switch {
		case len(in) == 0:
			e.endDuel(d)
		case len(in) == 1 && !d.Final:
			// the other racer went (aborted): the one left wins without a race
			e.emit(diag.Info, "head-to-head to node %d won by owner %d: the other racer left", d.Node.ID, in[0])
			e.endDuel(d)
		case winner != 0:
			e.decide(d, winner, in, now, fmt.Sprintf("arrived at node %d after %.1f s", d.Node.ID, now-d.Start))
		case timeUp:
			sort.Slice(in, func(i, j int) bool { return dist(in[i]) < dist(in[j]) || (dist(in[i]) == dist(in[j]) && in[i] < in[j]) })
			if d.Final {
				e.decide(d, in[0], in, now, fmt.Sprintf("time ran out after %.0f s; %.0f m from node %d, the nearest", d.Limit, dist(in[0]), d.Node.ID))
			} else if math.IsInf(dist(in[1]), 1) && math.IsInf(dist(in[0]), 1) {
				e.emit(diag.Info, "head-to-head of owners %v to node %d called off after %.0f s: neither car's position is known", in, d.Node.ID, d.Limit)
				e.endDuel(d)
			} else {
				e.eliminate(e.Players[in[1]], ElimOutHeadToHeadTimeout, now, fmt.Sprintf("%.0f m from node %d after %.0f s, owner %d was %.0f m", dist(in[1]), d.Node.ID, d.Limit, in[0], dist(in[0])))
				e.endDuel(d)
			}
		}
	}
}

// decide ends a race with a winner: in a head-to-head the other car is out and the winner takes its car tier if it is higher; in the final
// race everybody else is out and the match is over.
func (e *Eliminator) decide(d *ElimDuel, winner int, in []int, now float64, how string) {
	w := e.Players[winner]
	if d.Final {
		e.emit(diag.Info, "final race won by owner %d: %s", winner, how)
		// the others go out farthest first, so the nearest gets the better place
		others := []int{}
		for _, o := range in {
			if o != winner {
				others = append(others, o)
			}
		}
		dist := func(o int) float64 {
			if pos, ok := e.pos[o]; ok {
				return flat(pos, float64(d.Node.X), float64(d.Node.Z))
			}
			return math.Inf(1)
		}
		sort.Slice(others, func(i, j int) bool { return dist(others[i]) > dist(others[j]) })
		for _, o := range others {
			e.eliminate(e.Players[o], ElimOutLostFinalRace, now, fmt.Sprintf("%.0f m from node %d when owner %d arrived", dist(o), d.Node.ID, winner))
		}
	} else {
		loser := 0
		for _, o := range in {
			if o != winner {
				loser = o
			}
		}
		l := e.Players[loser]
		old := w.Tier
		if l.Tier > w.Tier {
			w.Tier = l.Tier
		}
		e.emit(diag.Info, "head-to-head to node %d won by owner %d: %s; car tier %d -> %d", d.Node.ID, winner, how, old, w.Tier)
		e.eliminate(l, ElimOutLostHeadToHead, now, fmt.Sprintf("owner %d got to node %d first", winner, d.Node.ID))
	}
	e.endDuel(d)
}

// Tick advances the mode with the joined players' car positions (owner id -> x, y, z; a player without a known position is missing):
// Waiting -> Dropping -> Active -> Final race -> Finished, the area, its damage, pickups, races and challenges.
func (e *Eliminator) Tick(now float64, pos map[int][3]float64) {
	if pos != nil {
		e.pos = pos
	}
	dt := 0.0
	if e.lastTick > 0 {
		dt = math.Min(math.Max(now-e.lastTick, 0), 1)
	}
	e.lastTick = now
	switch e.Phase {
	case ElimPhaseWaiting:
		n := len(e.Players)
		switch {
		case n >= ElimWaitMinPlayers && e.lobbyAt == 0:
			e.lobbyAt = now + e.tune.LobbyS
			e.emit(diag.Info, "%d players joined: the drop is in %.0f s", n, e.tune.LobbyS)
		case n < ElimWaitMinPlayers && e.lobbyAt != 0:
			e.lobbyAt = 0
			e.emit(diag.Info, "%d player(s) joined, %d needed: the drop countdown stops", n, ElimWaitMinPlayers)
		case e.lobbyAt != 0 && now >= e.lobbyAt:
			e.drop(now)
		}
	case ElimPhaseDropping:
		if now-e.phaseAt >= e.tune.DropS {
			e.setPhase(ElimPhaseActive, now, "the drop is over")
			e.stageAt = now
		}
	case ElimPhaseActive, ElimPhaseFinal:
		e.shrink(now)
		e.pickups(now)
		e.damage(now, dt)
		e.judge(now)
		for _, o := range e.order() {
			p := e.Players[o]
			if p.ChallengedBy != 0 && now-p.ChallengedAt >= e.tune.AnswerS {
				e.emit(diag.Info, "owner %d's challenge to owner %d ran out after %.0f s unanswered", p.ChallengedBy, o, e.tune.AnswerS)
				p.ChallengedBy, p.ChallengedAt = 0, 0
			}
		}
		if e.dropAt > 0 && now >= e.dropAt {
			e.placeDrops()
		}
		left := e.remaining()
		if left <= 1 {
			e.finish(now)
		} else if e.Phase == ElimPhaseActive && left <= e.tune.FinalPlayers && e.Area >= e.tune.FinalStage && len(e.Duels) == 0 {
			var racers []int
			for _, o := range e.order() {
				if !e.Players[o].Eliminated {
					racers = append(racers, o)
				}
			}
			if e.startDuel(racers, true, now) {
				e.setPhase(ElimPhaseFinal, now, fmt.Sprintf("%d still in and the area has shrunk %d time(s)", left, e.Area))
			}
		}
	}
}

// finish ends the match: the one still in wins.
func (e *Eliminator) finish(now float64) {
	for _, o := range e.order() {
		if p := e.Players[o]; !p.Eliminated {
			p.Place, e.Winner = 1, o
		}
	}
	for _, d := range append([]*ElimDuel(nil), e.Duels...) {
		e.endDuel(d)
	}
	why := "nobody is left"
	if e.Winner != 0 {
		why = fmt.Sprintf("owner %d is the last car standing", e.Winner)
	}
	e.setPhase(ElimPhaseFinished, now, why)
}

// Handle applies one player command.
func (e *Eliminator) Handle(cmd int, arg0, arg1 uint32, peer *Peer, now float64) {
	_ = arg1
	if peer == nil {
		return
	}
	p, in := e.Players[peer.Owner]
	switch cmd {
	case ElimCmdJoin:
		if in {
			return
		}
		if e.Phase != ElimPhaseWaiting {
			e.emit(diag.Info, "owner %d's join refused: the match is %s, players join while it is waiting", peer.Owner, elimPhaseNames[e.Phase])
			return
		}
		e.Players[peer.Owner] = &EliminatorPlayer{Owner: peer.Owner, Health: ElimHealthMax}
		e.emit(diag.Info, "owner %d joined (%d in)", peer.Owner, len(e.Players))
	case ElimCmdLeave:
		if in {
			e.emit(diag.Info, "owner %d left the match", peer.Owner)
			e.Forget(peer.Owner, now)
		}
	case ElimCmdChallenge:
		t, ok := e.Players[int(arg0)]
		switch {
		case !in || p.Eliminated || e.Phase != ElimPhaseActive:
			return
		case p.Duel != nil:
			e.emit(diag.Debug, "owner %d's challenge ignored: already racing", peer.Owner)
		case arg0 == 0 || !ok || int(arg0) == peer.Owner || t.Eliminated:
			e.emit(diag.Info, "owner %d's challenge found nobody: no other car still in within %.0f m", peer.Owner, e.tune.ChallengeM)
		case t.Duel != nil || t.ChallengedBy != 0:
			e.emit(diag.Info, "owner %d's challenge to owner %d refused: owner %d is racing or already challenged", peer.Owner, arg0, arg0)
		default:
			a, aok := e.pos[peer.Owner]
			b, bok := e.pos[int(arg0)]
			if !aok || !bok || math.Hypot(a[0]-b[0], a[2]-b[2]) > e.tune.ChallengeM {
				e.emit(diag.Info, "owner %d's challenge to owner %d refused: the cars are not within %.0f m", peer.Owner, arg0, e.tune.ChallengeM)
				return
			}
			t.ChallengedBy, t.ChallengedAt = peer.Owner, now
			e.emit(diag.Info, "owner %d challenged owner %d (%.0f m apart)", peer.Owner, arg0, math.Hypot(a[0]-b[0], a[2]-b[2]))
		}
	case ElimCmdAccept:
		if !in || p.ChallengedBy == 0 || (arg0 != 0 && p.ChallengedBy != int(arg0)) {
			return
		}
		c, ok := e.Players[p.ChallengedBy]
		if !ok || c.Eliminated || c.Duel != nil {
			e.emit(diag.Info, "owner %d accepted owner %d's challenge, but owner %d is no longer free", peer.Owner, p.ChallengedBy, p.ChallengedBy)
			p.ChallengedBy, p.ChallengedAt = 0, 0
			return
		}
		challenger := p.ChallengedBy
		if !e.startDuel([]int{challenger, peer.Owner}, false, now) {
			p.ChallengedBy, p.ChallengedAt = 0, 0
		}
	case ElimCmdDecline:
		if in && p.ChallengedBy != 0 && (arg0 == 0 || p.ChallengedBy == int(arg0)) {
			e.emit(diag.Info, "owner %d declined owner %d's challenge", peer.Owner, p.ChallengedBy)
			p.ChallengedBy, p.ChallengedAt = 0, 0
		}
	case ElimCmdDropClaim:
		// the server takes pickups itself (pickups); a claim is honoured only for a car the server sees at the drop
		if !in || p.Eliminated {
			return
		}
		pos, ok := e.pos[peer.Owner]
		for i, d := range e.Drops {
			if d.ID == uint8(arg0) && ok && flat(pos, float64(d.X), float64(d.Z)) <= e.tune.PickupM {
				e.takeDrop(i, p, now)
				return
			}
		}
	}
}

// Forget takes a player out of the mode (a Leave command, or the player's connection went): the owner id is free for the next player, a
// challenge from it no longer stands, and a head-to-head it was in is won by the other car.
func (e *Eliminator) Forget(owner int, now float64) {
	p, ok := e.Players[owner]
	if !ok {
		return
	}
	if p.Duel != nil && !p.Eliminated {
		e.eliminate(p, ElimOutAbortedHeadToHead, now, "left during the race")
	}
	d := p.Duel
	delete(e.Players, owner)
	for _, q := range e.Players {
		if q.ChallengedBy == owner {
			q.ChallengedBy, q.ChallengedAt = 0, 0
		}
	}
	if d != nil {
		e.judge(now)
	}
}

// snapshot builds the reply payload for the player with this owner id: the 58-byte base, the 28-byte block about that player, then the
// drop records; without the MAC. The caller signs it with signed() and sends it, exactly like carselHandle.
//
// The player's block: 0 tier, 1 challenger, 2 head-to-head opponent, 3 health 0..63, 4 why out (ElimOut*), 5 race kind (0 none, 1
// head-to-head, 2 final race), 6-7 own distance to the destination and 8-9 the nearest rival's (metres, 0xffff unknown), 10-11 seconds
// left in the race, 12-13 seconds to the phase's next step (the drop, the next shrink; 0xffff none), 14-15 metres outside the area
// (signed, negative inside, -32768 unknown), 16 place, 17 the winner's owner id, 18-19 reserved, 20-23 and 24-27 the destination's x and z
// (float32).
func (e *Eliminator) snapshot(data []byte, owner int, now float64) []byte {
	n := len(e.Drops)
	if n > elimDropMax {
		n = elimDropMax
	}
	reply := make([]byte, elimBase+elimYou+elimRecord*n)
	copy(reply, data[:elimBase])
	// the length field counts the whole datagram: the request's own would make the shim refuse every reply that is longer than a request
	binary.LittleEndian.PutUint16(reply[9:], uint16(len(reply)+sideMacSize))
	reply[19] = 2 // type 2 = reply
	reply[53] = byte(e.Phase)
	reply[54] = byte(e.remaining())
	reply[55] = byte(e.Area)
	reply[56] = 0
	if (e.Phase == ElimPhaseActive || e.Phase == ElimPhaseFinal) && e.Area+1 < len(e.tune.Radii) {
		reply[56] |= elimFlagShrinking
	}
	reply[57] = byte(n)
	you := reply[elimBase : elimBase+elimYou]
	u16 := func(at int, v float64) {
		if math.IsInf(v, 0) || math.IsNaN(v) || v < 0 {
			binary.LittleEndian.PutUint16(you[at:], 0xffff)
			return
		}
		binary.LittleEndian.PutUint16(you[at:], uint16(math.Min(math.Round(v), 0xfffe)))
	}
	u16(6, math.Inf(1))
	u16(8, math.Inf(1))
	u16(12, e.phaseLeft(now))
	binary.LittleEndian.PutUint16(you[14:], 0x8000)
	you[17] = byte(e.Winner)
	if p, ok := e.Players[owner]; ok {
		reply[56] |= elimFlagJoined
		if p.Eliminated {
			reply[56] |= elimFlagEliminated
		}
		you[0], you[1], you[3], you[4], you[16] = byte(p.Tier), byte(p.ChallengedBy), byte(math.Ceil(p.Health)), byte(p.Out), byte(p.Place)
		pos, known := e.pos[owner]
		if known && (e.Phase == ElimPhaseActive || e.Phase == ElimPhaseFinal) {
			edge := flat(pos, e.Centre[0], e.Centre[1]) - e.Radius(now)
			binary.LittleEndian.PutUint16(you[14:], uint16(int16(math.Max(-32767, math.Min(32767, math.Round(edge))))))
			if edge > 0 && !p.Eliminated {
				reply[56] |= elimFlagOutside
			}
		}
		if known && e.Phase == ElimPhaseActive && !p.Eliminated && p.Duel == nil {
			for o, q := range e.Players {
				if qp, ok := e.pos[o]; ok && o != owner && !q.Eliminated && q.Duel == nil && q.ChallengedBy == 0 && math.Hypot(qp[0]-pos[0], qp[2]-pos[2]) <= e.tune.ChallengeM {
					reply[56] |= elimFlagReach
					break
				}
			}
		}
		if d := p.Duel; d != nil {
			you[5] = elimDuelHead
			if d.Final {
				you[5] = elimDuelFinal
			}
			x, z := float64(d.Node.X), float64(d.Node.Z)
			if known {
				u16(6, flat(pos, x, z))
			}
			rival := math.Inf(1)
			for _, o := range d.Racers {
				if q, ok := e.Players[o]; ok && o != owner && q.Duel == d {
					if !d.Final {
						you[2] = byte(o)
					}
					if rp, ok := e.pos[o]; ok {
						rival = math.Min(rival, flat(rp, x, z))
					}
				}
			}
			u16(8, rival)
			u16(10, math.Max(0, d.Start+d.Limit-now))
			binary.LittleEndian.PutUint32(you[20:], math.Float32bits(d.Node.X))
			binary.LittleEndian.PutUint32(you[24:], math.Float32bits(d.Node.Z))
		}
	}
	for i := 0; i < n; i++ {
		rec := reply[elimBase+elimYou+elimRecord*i : elimBase+elimYou+elimRecord*(i+1)]
		d := e.Drops[i]
		rec[0], rec[1] = d.ID, d.Class
		binary.LittleEndian.PutUint32(rec[2:], math.Float32bits(d.X))
		binary.LittleEndian.PutUint32(rec[6:], math.Float32bits(d.Z))
	}
	return reply
}

// phaseLeft is the seconds to the phase's next step: the drop while waiting (once enough joined), the next shrink's start or end while
// active; +Inf when none is due.
func (e *Eliminator) phaseLeft(now float64) float64 {
	switch e.Phase {
	case ElimPhaseWaiting:
		if e.lobbyAt != 0 {
			return math.Max(0, e.lobbyAt-now)
		}
	case ElimPhaseDropping:
		return math.Max(0, e.phaseAt+e.tune.DropS-now)
	case ElimPhaseActive, ElimPhaseFinal:
		if e.Area+1 < len(e.tune.Radii) {
			if t := e.stageAt + e.tune.StageWaitS - now; t > 0 {
				return t
			}
			return math.Max(0, e.stageAt+e.tune.StageWaitS+e.tune.ShrinkS-now)
		}
	}
	return math.Inf(1)
}

// eliminatorRoutes is the per-feature xuid -> address cache, like carselRoutes.
func (h *Hub) eliminatorRoutes(only *World) map[uint64]Addr {
	if only == nil {
		return h.ElimRoutes
	}
	if only.eliminatorRoutes == nil {
		only.eliminatorRoutes = map[uint64]Addr{}
	}
	return only.eliminatorRoutes
}

// elimNearest is the owner id of the nearest other player still in the mode and not racing, within the challenge reach; 0 when there is
// none or the asking player's car position is not known: who a challenge without a target is for.
func (w *World) elimNearest(peer *Peer) int {
	here, ok := peer.CarPos()
	if !ok {
		return 0
	}
	best, bestD := 0, w.El.tune.ChallengeM
	for _, o := range w.Peers.Values() {
		p, in := w.El.Players[o.Owner]
		pos, known := o.CarPos()
		if o == peer || !in || p.Eliminated || p.Duel != nil || !known {
			continue
		}
		if d := math.Hypot(pos[0]-here[0], pos[2]-here[2]); d <= bestD {
			best, bestD = o.Owner, d
		}
	}
	return best
}

// elimPositions is the joined players' last car positions, by owner id.
func (w *World) elimPositions() map[int][3]float64 {
	out := map[int][3]float64{}
	for _, q := range w.Peers.Values() {
		if _, in := w.El.Players[q.Owner]; in {
			if pos, ok := q.CarPos(); ok {
				out[q.Owner] = pos
			}
		}
	}
	return out
}

// elimTick runs the mode for this world tick and acts on what it asked for.
func (w *World) elimTick(now float64) {
	w.El.Tick(now, w.elimPositions())
	w.elimFlush()
}

// elimFlush logs the mode's events and sends the group routes it set: the game draws the route on the map and the HUD to the node in
// SessionHostSynced.GroupSatNavNode (var 12, groupnav.go), so each racer gets the race's node, and only the racers.
func (w *World) elimFlush() {
	evs := w.El.Events
	w.El.Events = nil
	for _, ev := range evs {
		if ev.Text != "" {
			w.logAt(ev.Level, "", "eliminator: "+ev.Text)
		}
		if ev.Route == nil {
			continue
		}
		var to []*Peer
		var names []string
		for _, q := range w.Peers.Values() {
			for _, o := range ev.Route {
				if q.Owner == o && q.Connected {
					to = append(to, q)
					names = append(names, fmt.Sprint(o))
				}
			}
		}
		sent := w.sendSessionHostVarsTo(to, []shVar{{SHGroupSatNavNode, 32, uint64(uint32(ev.Node))}})
		w.logAt(diag.Info, "", fmt.Sprintf("eliminator: SessionHost GroupSatNavNode = %d sent to %d racer(s) (owners %s)", ev.Node, sent, strings.Join(names, ", ")))
	}
}

// eliminatorHandle consumes an Eliminator request and answers with the world's snapshot. Never
// forwarded. Only a world that hosts the mode (World.El) answers: in any other world the request is
// dropped without a reply, which is what tells the shim to keep its Eliminator HUD and buttons off.
func (h *Hub) eliminatorHandle(data []byte, addr Addr, only *World) {
	if len(data) != elimRequest || !bytes.Equal(data[:9], sideHeader[:9]) || string(data[11:19]) != elimMagic || envStr("FH2MP_NO_ELIMINATOR", "") != "" {
		return
	}
	lenField := int(binary.LittleEndian.Uint16(data[9:11]))
	if lenField != len(data) || data[19] != 1 || data[52] > 127 || data[57] != 0 {
		if ok, skipped := sideRate.Allow("el-malformed", rejectLogSeconds); ok {
			extra := ""
			if skipped > 0 {
				extra = fmt.Sprintf(" (+%d more since the last line)", skipped)
			}
			elimLog.Warn(fmt.Sprintf("request with the eliminator magic is malformed and ignored: length field %d of %d bytes, type %d (expected 1), car %d (max 127), reserved byte %d (expected 0)%s",
				lenField, len(data), data[19], data[52], data[57], extra))
		}
		return
	}
	xuid := binary.LittleEndian.Uint64(data[20:])
	seq := binary.LittleEndian.Uint64(data[28:])
	now := h.Clk.Mono()
	if seq == 0 || h.isRevoked(xuid) {
		return
	}
	world, peer, key := h.findAuthedCar(only, h.eliminatorRoutes(only), xuid, data, now, false)
	if world == nil {
		if ok, skipped := sideRate.Allow([2]any{"el-unmatched", xuid}, rejectLogSeconds); ok {
			extra := ""
			if skipped > 0 {
				extra = fmt.Sprintf(" (+%d more since the last line)", skipped)
			}
			elimLog.Debug(fmt.Sprintf("request from xuid %d ignored: no live game connection of that player matches its address binding, ticket epoch and signature%s", xuid, extra))
		}
		return
	}
	if world.El == nil {
		return
	}
	// one request is acted on once, and not more often than the shim polls (carselHandle's rule): a recorded Join or drop claim cannot be sent again
	epoch := append([]byte(nil), data[36:52]...)
	if old := peer.Elim; old != nil && bytes.Equal(old.Epoch, epoch) && (seq <= old.Seq || now-old.At < elimMinInterval) {
		return
	}
	peer.Elim = &CarselState{Epoch: epoch, Seq: seq, At: now}
	cmd := data[53]
	arg0 := uint32(data[54]) | uint32(data[55])<<8
	arg1 := uint32(data[56])
	if cmd == ElimCmdChallenge && arg0 == 0 {
		world.El.pos = world.elimPositions()
		arg0 = uint32(world.elimNearest(peer))
	}
	world.El.Handle(int(cmd), arg0, arg1, peer, now)
	world.elimFlush()
	h.Sock.SendTo(signed(world.El.snapshot(data, peer.Owner, now), key), addr)
}
