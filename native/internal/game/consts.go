// Package game is the game server engine (= server/fh2mp_server.py): worlds, peers, relay, race flow, Road Trip, Car Meet, the hub that routes
// datagrams to worlds, and its control protocol. It is deterministic given a Clock, a random source and a PacketConn.
package game

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"fh2mp/internal/capacity"
	"fh2mp/internal/diag"
)

func envStr(name, def string) string {
	if v, ok := os.LookupEnv(name); ok {
		return v
	}
	return def
}

func envFloat(name string, def float64) float64 {
	if v := strings.TrimSpace(os.Getenv(name)); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			return f
		}
	}
	return def
}

func envInt(name string, def int) int {
	if v := strings.TrimSpace(os.Getenv(name)); v != "" {
		if f, err := strconv.ParseInt(v, 0, 64); err == nil {
			return int(f)
		}
	}
	return def
}

// Timing and limits.
const (
	KeepaliveSeconds       = 1.0
	TimeSyncSeconds        = 30.0
	ClockOffsetMaxMs       = 86_400_000
	WorldTickSeconds       = 0.02
	ReplyHoldSeconds       = 0.002
	StaleSeconds           = 20.0
	PendingSeconds         = 15.0
	HalfOpenMaxSeconds     = 30.0 // a connection that never sends the handshake ack is dropped after this, however much else it sends
	MaxPendingPeers        = 256
	MaxPendingPerIP        = 8
	RelayOwnerLast         = 127
	RelayHistoryCap        = 8000
	RaceCountdownMs        = 5000
	RaceGridReportSecs     = 10.0
	RaceGridBackstopSecs   = 240.0
	RaceInviteSeconds      = 20.0
	RaceJoinGraceSeconds   = 45.0
	BlRequestGraceSecs     = 0.8
	RaceOwnRequestSecs     = 3.0
	LeaderSetupSeconds     = 120.0
	EventBlockMaxSeconds   = 1200.0
	RaceFlagsClearSecs     = 120.0
	RaceLastFinisherSecs   = 30.0
	ProgressSendSeconds    = 1.0
	NoticeRepairSeconds    = 600.0
	NoticeRefusedSeconds   = 60.0
	ClockSamples           = 30
	SpinLimit              = 6.0
	HardCapKmh             = 451.0
	SoftFactor             = 1.5
	SoftExtraKmh           = 140.0
	TeleportKmh            = 1000.0
	VisibilityCheckSecs    = 10.0
	VisibilityMinPreds     = 300
	SpeedSeconds           = 3.0
	FlightClimbKmh         = 150.0
	FlightSeconds          = 3.0
	PositionLimit          = 50000.0
	PositionWithholdLim    = 1e6
	WipeMinDrops           = 3
	WipeWindowS            = 3.0
	WipeContextS           = 14.0
	RentalClassID          = 7
	RentalPI               = 0.99995
	AuthTTLSeconds         = 600.0
	TicketMagic            = "FH2MPTK1"
	TicketLen              = 84
	TicketSkewSeconds      = 86400.0
	TicketBindSeconds      = 120.0
	MaxTicketNonces        = 500000
	MaxTicketNoncesPerXuid = 2000 // one account cannot fill the replay table for everyone (a ticket goes out per OpenConnection; nonces live 48 h)
	IdleWorldSeconds       = 120.0

	TagSlots           = 12
	TagBucketNotIt     = 0
	TagBucketIt        = 1
	RaceModeKing       = 25
	RaceModeInfection  = 26
	TagKeyframeMinSecs = 20.0
	TagGridAssignDelay = 1.5
	TagResyncS         = 3.0
	raceOverResendS    = 2.0 // a client still hitting in a finished tag event gets the race-over flag again at most this often

	// Nerd::NetworkLobbyType, the session types of the game's matchmaking-group table (game+0x80e7d0): 1..3 the mainland, 4..6 Storm Island
	// (hoppers IslandRoadTrip_qos, IslandFreeRoam_qos and CarMeet_qos, game+0x8c5750)
	LobbyTypeRoadTrip       = 1
	LobbyTypeFreeRoam       = 2
	LobbyTypeCarMeet        = 3
	LobbyTypeIslandRoadTrip = 4
	LobbyTypeIslandFreeRoam = 5
	LobbyTypeIslandCarMeet  = 6

	ResultOK, ResultVersionMismatch, ResultGameMismatch, ResultBanned = 0, 1, 2, 3
	ResponseAck                                                       = 6
)

// Console / SessionHost / player variable ids.
const (
	ConsoleVarSessionEntryFinalised = 1
	ConsoleVarParticipatingInRace   = 2
	ConsoleVarHasLoadedCars         = 5
	ConsoleVarHasGrid               = 6
	ConsoleVarRenderReady           = 0

	SHRaceReady                = 4
	SHRaceParticipantsSelected = 5
	SHInRace                   = 6
	// CloseConnection's reason for a player its leader removed: NetworkDisconnectType::PlayerKick (game+0x10fd80: 1 LiveFailure, 2 Network,
	// 3 PlayerKick, 4 PlayerInactive, 5 PlayerChoice) [I: that the transport's 3-bit reason is that enum]
	CloseReasonPlayerKick = 3
	SHLobbyType           = 0
	SHLobbyTypeBits       = 3
	// SessionHostSynced.PrivacyMode (var 1, SyncedEnum<SessionPrivacy,0,2,0>: 2 bits): 0 Public, 1 InviteOnly. The game's session object reads
	// it (States::NetworkGetSessionPrivacy, game+0x8c80c0); InviteOnly shows the leader's crown in the HUD list and lets only the leader
	// start events (NotPrivateLeader for everybody else), docs/protocol.md "Event leader".
	SHPrivacyMode        = 1
	SHPrivacyModeBits    = 2
	SHPrivacyInviteOnly  = 1
	SHCountdownType      = 2
	SHCountdownTypeBits  = 2
	SHCountdownStartRace = 2
	// SHCountdownLaunch: CountdownType 1, the join wait of a Free Roam event. On a change of CountdownType or CountdownEndTime every game runs
	// SessionHost::helper_a313f0 (game+0xa313f0, from vfunc_13 +0xa2e490); with type 1 it sets the network manager's +0x44 to CountdownEndTime,
	// sets its own Console.HasGrid and raises NetworkLaunchCountdownStarted. +0x44 is the {0} of the leader's "Waiting for Players {0}"
	// (ShowLoadingMessageNetworkLaunchCountdown, wait_for_additional_players; FUN_140a2adc0(1) = +0x44 - clock) [C: decompile].
	SHCountdownLaunch = 1
	// SessionHostSynced.CountdownEndTime (var 3, u32, network clock): a Showdown's staggered start counts each car's RollOffDelay from it
	// (States::WaitForPlayerBucketRollOffDelay game+0x964dc0, read while CountdownType is StartRace).
	SHCountdownEndTime = 3
	SHRaceStartTime    = 9
	SHNumLapsCompleted = 10
	SHFurthestProgress = 11
	// SessionHostSynced.GroupSatNavNode (var 12, SyncedInt<long, full range, 32>, default 0; ctor game+0x180ff70): the road node of the group
	// route. Every game's SatNavComponent plans the group route to it each frame, 0 clears it (game+0xa52ce0).
	SHGroupSatNavNode = 12

	PlayerVarTeamID   = 90
	PlayerVarBucketID = 91 // PlayerChoices.PlayerBucketId (3 bits, 0..7), registered right after TeamId [I: order]
	PlayerVarIsLeader = 5
	// What the car wears, in the player object [I: registration order of Nerd::PlayerData (BufChoices 0, HasLivery 1, IsNewLivery 2, docs/protocol.md)
	// and of PlayerChoices from CarClass 81 (TeamId 90 is confirmed): PlayerBucketId 91, PittingProfile 92, LiveryId 93, TuneId 94, both 64 bits in
	// playersetup's widths; StockCorrection writes -1 to 94 as the stock tune].
	PlayerVarHasLivery       = 1
	PlayerVarIsNewLivery     = 2
	PlayerVarLiveryID        = 93
	PlayerVarTuneID          = 94
	PlayerVarFlags           = 31
	PlayerFlagVIP            = 1
	PlayerVarPrivateUniverse = 40
	// LobbyPlayer.PlayerStatus (var 19, 4 bits, CPlayerStatus::Enum): 1 CarSelect, 3 PreRace (see the Python server's PLAYER_VAR_STATUS).
	PlayerVarStatus       = 19
	PlayerStatusCarSelect = 1
	PlayerStatusPreRace   = 3
	PrivateUniverseBits   = 5
	PrivateUniverseFirst  = 1
	PrivateUniverseCount  = 17
	LobbyPlayerPlayerHost = 1
)

// ConsoleBoolVarNames names the Console bool variables.
var ConsoleBoolVarNames = map[int]string{0: "RenderReady", 1: "SessionEntryFinalised", 2: "ParticipatingInRace", 3: "RaceInProgress", 4: "Ready",
	5: "HasLoadedCarsForAllParticipants", 6: "HasGrid"}

// Environment-derived settings, read once at start.
var (
	Verbosity      = diag.NewVerbosity(nil, nil)
	RelayFlushSecs = envFloat("FH2MP_RELAY_FLUSH_MS", 10) / 1000.0
	MaxPacketBytes = envInt("FH2MP_MAX_PACKET_BYTES", 1000)
	Reliable       = envStr("FH2MP_RELIABLE", "0") == "1"
	// StartResend: MsgStartRace goes out once as a plain datagram; a participant that has sent no score message StartResendSeconds after it gets it
	// again with the same start time (prod 2026-11-11: one lost start left the event leader on the grid while seven others raced). "0" = off.
	StartResend = envStr("FH2MP_START_RESEND", "1") == "1"
	// PopFreeRoam: the "pop" report also names the lobbies that have a Free Roam world with players (" !freeroam=a,b"), so the LSP can keep a
	// Car Meet that went to Free Roam (the game's private Free Roam) out of matchmaking and the lobby list. FH2MP_POP_FREEROAM=0 leaves it out.
	PopFreeRoam = envStr("FH2MP_POP_FREEROAM", "1") == "1"
	// RtClassMode: a Road Trip car above the trip's class after car select (a tune loaded mid-trip, as FH2 ANNA's Tune Car allowed): "log" (default,
	// one line per owner and class every 5 min), "enforce" (Ready refused, out of the event at its start) or "off".
	RtClassMode = strings.ToLower(strings.TrimSpace(envStr("FH2MP_RT_CLASS", "log")))
	// StartResendSeconds: when the resend rounds run, in seconds after the start message (the countdown is RaceCountdownMs, so 5 and 12 s of racing).
	StartResendSeconds = []float64{10, 17}
	OwnerQuarantineS   = envFloat("FH2MP_OWNER_QUARANTINE", 30)
	// CarPolicy for a car players cannot get (traffic-only cars, catalog.Blocked): "events" (default, user decision 2026-11-08: it drives in Free
	// Roam, events and Road Trip refuse it, like a car pack's own car), "kick" (ends the connection and puts the account in the cheater pool),
	// "log" or "off".
	CarPolicy        = envStr("FH2MP_CAR_POLICY", "events")
	PartPolicy       = strings.ToLower(strings.TrimSpace(envStr("FH2MP_PART_POLICY", "fix")))
	UnknownCarPolicy = envStr("FH2MP_UNKNOWN_CAR_POLICY", "standin")
	StandinCar       = int64(envInt("FH2MP_STANDIN_CAR", 1215))
	// StandinStock: the default stand-in (StandinCar, the game's placeholder car) gets its complete stock setup like a stand-in the launcher
	// named, so the custom car's tune never reaches it. Off ("0"), the placeholder keeps the custom car's tune: a car pack car's tune on
	// NUL_Car_00 can make its physics NaN, and every other client then throws while building its AI driver (game+0xf48fe0, #454-#456).
	StandinStock     = envStr("FH2MP_STANDIN_STOCK", "1") != "0"
	SpeedPolicy      = envStr("FH2MP_SPEED_POLICY", "kick")
	CarCapture       = os.Getenv("FH2MP_CAR_CAPTURE") != ""
	CheaterPoolHours = envFloat("FH2MP_CHEATER_POOL_HOURS", 24)
	EventLoadTimeout = envFloat("FH2MP_EVENT_LOAD_TIMEOUT", 30)
	// EventCarLook: the event start and the load timeout lines name each participant's livery and tune as its game last wrote them, and a participant
	// that changes them while the event loads gets a line (prod 2026-11-11: a client waited for another participant's car and the log could not say
	// which car or what it wore). FH2MP_EVENT_CAR_LOOK=0 turns the lines off.
	EventCarLook = envStr("FH2MP_EVENT_CAR_LOOK", "1") != "0"
	// CarselPickedBeforeStart: a participant whose game wrote PlayerStatus PreRace after the race request and before the event start has left its car
	// select; it no longer counts as choosing, so it does not hold the others until the group's deadline (prod 2026-11-11: such players were listed as
	// "still in the car select" with status 3 and every race waited the full 26 s). FH2MP_CARSEL_PICKED_EARLY=0 turns it off.
	CarselPickedBeforeStart = envStr("FH2MP_CARSEL_PICKED_EARLY", "1") != "0"
	// CarselLateRelease: a connected participant still in its car select (PlayerStatus CarSelect) after the hold's end keeps everybody's load clock
	// from starting until it leaves, for at most CarselLateReleaseSeconds; a participant that picked after the hold's end starts the clock when it did
	// (prod 2026-11-11 20:37: owner 3 left the car select 43.8 s after the start, seven players reported their cars loaded in the same second, and a
	// slow loader had already used 18 of its 30 s). FH2MP_CARSEL_LATE_RELEASE=0 turns it off.
	CarselLateRelease        = envStr("FH2MP_CARSEL_LATE_RELEASE", "1") != "0"
	CarselLateReleaseSeconds = 30.0
	// RaceFlagClear: the end of an event sets ParticipatingInRace to 0 for the finishers who left its results screen too, and an event start sets it
	// to 0 for every connected player outside the event that still has it (prod 2026-11-09..19: finishers kept the flag, the next event's games
	// counted them as racers whose car choice was pending, and 121 of the 123 events that ended "nobody loaded" had such a player outside them).
	// FH2MP_RACEFLAG_CLEAR=0 turns it off.
	RaceFlagClear = envStr("FH2MP_RACEFLAG_CLEAR", "1") != "0"
	// EventFlowV2 (user design 2026-11-20, after dev tests where one invitee whose car was refused held everyone for the 45 s join grace): the join
	// wait is EventJoinSeconds; at its end the event starts at once, an invitee whose Ready was refused on its car is a participant and gets the
	// event car select like everybody (nobody joins after the wait); a participant whose picked car does not fit is out EventPickJudgeSeconds
	// after it left the car select (its game's new car numbers have arrived by then), not when everybody has loaded. FH2MP_EVENT_FLOW=1 = the
	// old flow (RaceInviteSeconds, the RaceJoinGraceSeconds hold, the check after loading only). In a Free Roam world it also runs the join wait
	// the way the game shows it (user design 2026-11-20: the leader sees "Waiting for Players 0:10", then everybody goes to the car select): the
	// request starts the SessionHost launch countdown (SHCountdownLaunch) to the end of the wait, and an invitee's Console.Ready = 1 reaches every
	// game but the leader's until the event starts (the leader's wait_for_additional_players_internal leaves on NetworkAnyRemoteConsolesReady, so
	// the first accept took it to the car select at once; at the start its own ParticipatingInRace = 1 takes it there, the held Ready follows).
	EventFlowV2           = envStr("FH2MP_EVENT_FLOW", "2") != "1"
	EventJoinSeconds      = envFloat("FH2MP_EVENT_JOIN_SECONDS", 10)
	EventPickJudgeSeconds = 3.0
	LspURL                = envStr("FH2MP_LSP", "http://127.0.0.1:5080")
	TracePackets          = Verbosity.Enabled(diag.Trace, "packet")
)

// ValidatePolicies is the start-up check Python does at import time.
func ValidatePolicies() error {
	switch PartPolicy {
	case "fix", "kick", "fix+kick", "log", "off", "event":
	default:
		return fmt.Errorf("invalid FH2MP_PART_POLICY")
	}
	return nil
}

// ClientLimit is a convenience for the 12-client formats.
const ClientLimit = capacity.ClientLimit

// Introduce points (FH2MP_INTRODUCE_AT).
var IntroducePoints = []string{"finalise", "console", "handshake"}

// EntryOnlyRouters wait for the entry (introduce replays them then).
var EntryOnlyRouters = map[int]bool{2: true}

// TagMode is one tag mode's name, time limit and players per It car.
type TagMode struct {
	Name    string
	Seconds float64
	PerIt   int
}

// TagSeconds is how long a King or Infection event lasts when the leader did not pick a time (5 minutes; FH2MP_TAG_SECONDS).
var TagSeconds = envFloat("FH2MP_TAG_SECONDS", 300)

// TagModes by RaceModes.id.
var TagModes = map[int]*TagMode{
	RaceModeKing:      {"King", TagSeconds, 6},
	RaceModeInfection: {"Infection", TagSeconds, 0},
}

// TagAssignRepeats: seconds after the first send.
var TagAssignRepeats = []float64{0.0, 0.4, 1.2, 3.0}

// GameMaxDatagramBytes is the largest datagram FH2 takes: Connection::ReadPacketHeader (1.0.0.64, game+0x17672b0) disconnects with
// 0x80600007 ("Disconnect Invalid Msg Size.") when the header's size field is above 0x55c bytes. FlushPeer logs a datagram above it.
const GameMaxDatagramBytes = 0x55c

// lobbyTypeKnown: one of the game's six session types.
func lobbyTypeKnown(t int) bool { return t >= LobbyTypeRoadTrip && t <= LobbyTypeIslandCarMeet }

// isIslandType: a Storm Island session type.
func isIslandType(t int) bool { return t >= LobbyTypeIslandRoadTrip && t <= LobbyTypeIslandCarMeet }

// isRoadTripType / isCarMeetType / isFreeRoamType: the mode of a session type, on either side.
func isRoadTripType(t int) bool { return t == LobbyTypeRoadTrip || t == LobbyTypeIslandRoadTrip }
func isCarMeetType(t int) bool  { return t == LobbyTypeCarMeet || t == LobbyTypeIslandCarMeet }
func isFreeRoamType(t int) bool { return t == LobbyTypeFreeRoam || t == LobbyTypeIslandFreeRoam }

// sameSide: both session types are on the mainland or both on Storm Island.
func sameSide(a, b int) bool { return isIslandType(a) == isIslandType(b) }

// lobbyKind is the world kind of a session type ("freeroam", "islandroadtrip", ...), the number for an unknown one.
func lobbyKind(t int) string {
	if k, ok := map[int]string{1: "roadtrip", 2: "freeroam", 3: "carmeet", 4: "islandroadtrip", 5: "islandfreeroam", 6: "islandcarmeet"}[t]; ok {
		return k
	}
	return fmt.Sprint(t)
}
