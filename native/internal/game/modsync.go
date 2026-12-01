package game

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"sort"

	"fh2mp/internal/flags"
)

// Mod state side channel (magic FH2MPMD1, shim/src/mods_wire.h; same ride on the game port as lighting and horns). Each player's game reports
// the state of its add-on mods that other players should see: NitroSystem's NOS burning (qiangqiang101/FH2-NitroSystem 2.0.0) and the lights of
// FH2-Underglow (qiangqiang101/FH2-Underglow 1.1.0). The reply carries the other players of the same world, and whether NOS may burn where this
// player is: user decision 2026-11-12, NOS is on in online Free Roam lobbies only, off in events, Rivals and Road Trip. The shim keeps
// NitroSystem's NOS switched off unless the server's last reply allows it, so a server without this channel leaves NOS off everywhere online.
// v2 (2026-11-21) adds whether PoliceLightbars (suderek22/FH2_Lightbars 0.2.2) is loaded and its bar flashes; a shim sends v2 and goes back to
// v1 when a server answers no v2 request, and a v2 reply goes only to a v2 request (a v1 shim refuses a record whose byte 3 is not 0).
// v3 (2026-11-25) adds each player's licence plate (LicencePlates 1.0.0 by Philipp55112): its text and whether it is taken off, which the other
// players' games draw on that player's car; a shim sends v3 and steps back to v2, then v1, for an older server.
const (
	modsMagic       = "FH2MPMD1"
	modsUG          = 28
	modsHead        = 55
	modsBase        = modsHead + modsUG
	modsRequest     = modsBase + sideMacSize
	modsRecord      = 4 + modsUG
	modsMaxRecs     = 12
	modsLease       = 1.0  // s a state stands without a refresh (the shim reports every 50-200 ms)
	modsMinInterval = 0.03 // s between two requests of one player that are acted on
	modsNosGrace    = 2.5  // s after the last allowed NOS burn the push check stays quiet (the boost ramps down; the check's window is 1 s)
	modsLogEvery    = 60.0

	modsNosBurning  = 0x01 // the player's NOS burns
	modsNosAllowed  = 0x02 // the shim lets it burn now
	modsNosSwitch   = 0x04 // NitroSystem with its off switch is loaded
	modsNosNoSwitch = 0x08 // a NitroSystem without the switch is loaded (its NOS cannot be turned off)
	modsNosAll      = 0x0F
	modsServerNosOK = 0x01

	// v2 (type 3 request, type 4 reply): byte 54 of a request and byte 3 of a record carry add-on flags (a v1 request and its reply keep
	// them 0). PoliceLightbars (suderek22/FH2_Lightbars 0.2.2): its DLL is loaded, and its Police lights switch is on (the bar flashes).
	modsReqV1, modsReplyV1 = 1, 2
	modsReqV2, modsReplyV2 = 3, 4
	modsAddonLightbars     = 0x01
	modsAddonLightsOn      = 0x02
	modsAddonAll           = 0x03

	// v3 (type 5 request, type 6 reply; 2026-11-25): v2 plus the player's licence plate (LicencePlates 1.0.0 by Philipp55112), modsPlate bytes
	// after the underglow state of a request and of each record. +0 flags (modsPlateLoaded: the mod's plugin is loaded; modsPlateRemoved: the
	// player took the plate off), +1..+8 the plate's eight fields (0 space, 1..26 A-Z, 27..36 0-9, 37..39 the stickers blue, turquoise, gold),
	// +9 reserved 0, +10 the car model the player drives (Data_Car.Id, u16 LE, 0 not known: other games tell its car by it while it loads).
	// A plate without the mod is all zero. A v3 reply goes only to a v3 request.
	modsReqV3, modsReplyV3 = 5, 6
	modsPlate              = 12
	modsPlateLoaded        = 0x01
	modsPlateRemoved       = 0x02
	modsPlateFields        = 8
	modsPlateSymbols       = 40
	modsRequestV3          = modsRequest + modsPlate
	modsRecordV3           = modsRecord + modsPlate

	modsUGLights    = 64
	modsUGEffects   = 61
	modsUGWidthMax  = 3000
	modsUGLengthMax = 6000
)

// ModState is a player's last mod state report.
type ModState struct {
	Epoch  []byte
	Seq    uint64
	At     float64
	Car    int
	Nos    byte            // as reported, but the burning bit only where NOS is allowed
	UG     [modsUG]byte    // the underglow state as reported (validated)
	NosAt  float64         // the last report of an allowed NOS burn (0: none in this ticket epoch)
	Addons byte            // add-on flags (v2 requests; 0 for v1)
	V2     bool            // the request was v2 or v3: its reply has add-on flags
	Plate  [modsPlate]byte // the licence plate (v3 requests; all zero otherwise)
	V3     bool            // the request was v3: its reply is v3
}

// modsPlateValid checks a licence plate state against the rules of mods_wire.h.
func modsPlateValid(p []byte) bool {
	if len(p) != modsPlate || p[0]&^(modsPlateLoaded|modsPlateRemoved) != 0 || p[9] != 0 {
		return false
	}
	if p[0]&modsPlateLoaded == 0 {
		return bytes.Equal(p, make([]byte, modsPlate))
	}
	for _, f := range p[1 : 1+modsPlateFields] {
		if f >= modsPlateSymbols {
			return false
		}
	}
	return true
}

// modsPlateText is a plate as LicencePlates writes it in its ini: "HORIZON{0}" (A-Z, 0-9, space; {0}..{2} the stickers).
func modsPlateText(p []byte) string {
	var b []byte
	for _, f := range p[1 : 1+modsPlateFields] {
		switch {
		case f == 0:
			b = append(b, ' ')
		case f <= 26:
			b = append(b, 'A'+f-1)
		case f <= 36:
			b = append(b, '0'+f-27)
		default:
			b = append(b, '{', '0'+f-37, '}')
		}
	}
	return string(b)
}

func modsDescribePlate(p []byte) string {
	switch {
	case p[0]&modsPlateLoaded == 0:
		return ""
	case p[0]&modsPlateRemoved != 0:
		return fmt.Sprintf(", licence plate removed (%q)", modsPlateText(p))
	}
	return fmt.Sprintf(", licence plate %q", modsPlateText(p))
}

// NosAllowed says whether NitroSystem's NOS may burn for p: a Free Roam world (not a Road Trip, not a Car Meet) and not taking part in its event.
// FH2MP_NO_NOS=1 turns NOS off everywhere. So does the operator's nos switch (features file, internal/flags), which needs no restart.
func (w *World) NosAllowed(p *Peer) bool {
	return !w.IsIdle && !w.Roadtrip && !w.Carmeet && !w.inEvent(p) && envStr("FH2MP_NO_NOS", "") == "" && flags.On(flags.NOS)
}

// nosBurningRecently says whether p reported an allowed NOS burn within modsNosGrace (the push check does not read those windows).
func (w *World) nosBurningRecently(p *Peer) bool {
	st := p.Mods
	return st != nil && st.NosAt > 0 && w.Clk.Mono()-st.NosAt <= modsNosGrace
}

func modsS16(b []byte) int { return int(int16(binary.LittleEndian.Uint16(b))) }

// modsUGValid checks an underglow state against the rules of mods_wire.h.
func modsUGValid(ug []byte) bool {
	if len(ug) != modsUG || ug[0] > 1 || ug[1] > 15 || 2*int(ug[2])+int(ug[3])+int(ug[4]) > modsUGLights || ug[25] != 0 || ug[26] != 0 || ug[27] != 0 {
		return false
	}
	for _, e := range ug[5:9] {
		if e >= modsUGEffects {
			return false
		}
	}
	width, front, rear := int(binary.LittleEndian.Uint16(ug[17:])), modsS16(ug[19:]), modsS16(ug[21:])
	return width <= modsUGWidthMax && front <= modsUGLengthMax && front >= -modsUGLengthMax && rear <= modsUGLengthMax && rear >= -modsUGLengthMax && front >= rear
}

// modsParse checks a request's fields (its length, header and magic are checked by the caller).
func modsParse(data []byte) bool {
	addons := data[54]
	switch data[19] {
	case modsReqV1:
		if addons != 0 {
			return false
		}
	case modsReqV2, modsReqV3:
		if addons&^modsAddonAll != 0 || (addons&modsAddonLightsOn != 0 && addons&modsAddonLightbars == 0) {
			return false
		}
	default:
		return false
	}
	if data[19] == modsReqV3 {
		if len(data) != modsRequestV3 || !modsPlateValid(data[modsBase:modsBase+modsPlate]) {
			return false
		}
	} else if len(data) != modsRequest {
		return false
	}
	return int(binary.LittleEndian.Uint16(data[9:11])) == len(data) && data[52] <= 127 && data[53] <= modsNosAll && modsUGValid(data[modsHead:modsBase])
}

func (h *Hub) modsRoutes(only *World) map[uint64]Addr {
	if only == nil {
		return h.ModsRoutes
	}
	if only.modsRoutes == nil {
		only.modsRoutes = map[uint64]Addr{}
	}
	return only.modsRoutes
}

// modsStateLive says whether other's report stands: fresh, for the car the server has, from its live ticket.
func (h *Hub) modsStateLive(other *Peer, now float64) bool {
	st := other.Mods
	binding, ok := h.Bound[other.Addr]
	if st == nil || now-st.At > modsLease || other.CarID == nil || st.Car != *other.CarID || !other.Connected || !other.Entered ||
		!(1 <= other.Owner && other.Owner <= 254) || !ok || binding.xuid != other.Xuid || h.isRevoked(other.Xuid) || h.Keys[other.Xuid][binding.key] <= now {
		return false
	}
	return bytes.Equal(h.TicketEpochs[other.Addr], st.Epoch)
}

// modsRecordOf is other's record in a reply: the burning bit only while NOS is allowed for it now; its add-on flags only in a v2 or v3
// reply, its licence plate only in a v3 reply.
func modsRecordOf(world *World, other *Peer, v2, v3 bool) []byte {
	st := other.Mods
	nos := st.Nos
	if !world.NosAllowed(other) {
		nos &^= modsNosBurning
	}
	size := modsRecord
	if v3 {
		size = modsRecordV3
	}
	rec := make([]byte, size)
	rec[0], rec[1], rec[2] = byte(other.Owner), byte(st.Car), nos
	if v2 || v3 {
		rec[3] = st.Addons
	}
	copy(rec[4:], st.UG[:])
	if v3 {
		copy(rec[modsRecord:], st.Plate[:])
	}
	return rec
}

func modsDescribeAddons(addons byte) string {
	switch {
	case addons&modsAddonLightsOn != 0:
		return ", PoliceLightbars flashing"
	case addons&modsAddonLightbars != 0:
		return ", PoliceLightbars off"
	}
	return ""
}

func modsDescribe(nos byte, ug []byte) string {
	n := "no NitroSystem"
	switch {
	case nos&modsNosSwitch != 0:
		n = "NitroSystem"
	case nos&modsNosNoSwitch != 0:
		n = "NitroSystem without its off switch"
	}
	if nos&modsNosBurning != 0 {
		n += " burning"
	} else if nos&(modsNosSwitch|modsNosNoSwitch) != 0 && nos&modsNosAllowed == 0 {
		n += " off"
	}
	u := "underglow dark"
	if ug[0]&1 != 0 {
		u = fmt.Sprintf("underglow lit (parts %#x, %d/%d/%d LEDs, effects %d/%d/%d/%d)", ug[1], ug[2], ug[3], ug[4], ug[5], ug[6], ug[7], ug[8])
	}
	return n + ", " + u
}

// modsHandle consumes a mod state request: stores the player's state and answers with the others' of its world.
func (h *Hub) modsHandle(data []byte, addr Addr, only *World) {
	if (len(data) != modsRequest && len(data) != modsRequestV3) || !bytes.Equal(data[:9], sideHeader[:9]) || string(data[11:19]) != modsMagic || envStr("FH2MP_NO_MODS", "") != "" {
		return
	}
	if !modsParse(data) {
		if ok, skipped := sideRate.Allow("md-malformed", rejectLogSeconds); ok {
			extra := ""
			if skipped > 0 {
				extra = fmt.Sprintf(" (+%d more since the last line)", skipped)
			}
			plate := ""
			if len(data) == modsRequestV3 {
				plate = fmt.Sprintf(", licence plate % x", data[modsBase:modsBase+modsPlate])
			}
			modsLog.Warn(fmt.Sprintf("request with the mod state magic is malformed and ignored: length field %d of %d bytes, type %d (expected 1, 3 for v2, 5 for v3 with %d more bytes), car %d (max 127), NOS flags %#x (max %#x), add-on byte %#x (0 in v1; v2/v3: %#x at most, lights on only with the bar), underglow % x%s%s",
				binary.LittleEndian.Uint16(data[9:11]), len(data), data[19], modsPlate, data[52], data[53], modsNosAll, data[54], modsAddonAll, data[modsHead:modsBase], plate, extra))
		}
		return
	}
	xuid := binary.LittleEndian.Uint64(data[20:])
	seq := binary.LittleEndian.Uint64(data[28:])
	now := h.Clk.Mono()
	if seq == 0 || h.isRevoked(xuid) {
		return
	}
	world, peer, key := h.sideAuthed(only, h.modsRoutes(only), xuid, data, now, true, addr)
	if world == nil {
		if ok, skipped := sideRate.Allow([2]any{"md-unmatched", xuid}, rejectLogSeconds); ok {
			why, expected := h.whyUnmatched(xuid, data, now)
			extra := ""
			if skipped > 0 {
				extra = fmt.Sprintf(" (+%d more since the last line)", skipped)
			}
			msg := fmt.Sprintf("request from xuid %d ignored: %s%s", xuid, why, extra)
			if expected {
				modsLog.Debug(msg)
			} else {
				modsLog.Warn(msg)
			}
		}
		return
	}
	epoch := append([]byte(nil), data[36:52]...)
	old := peer.Mods
	same := old != nil && bytes.Equal(old.Epoch, epoch)
	if same && (seq <= old.Seq || now-old.At < modsMinInterval) {
		return
	}
	carID := -1
	if peer.CarID != nil {
		carID = *peer.CarID
	}
	allowed := world.NosAllowed(peer)
	st := &ModState{Epoch: epoch, Seq: seq, At: now, Car: carID, Nos: data[53], Addons: data[54], V2: data[19] == modsReqV2, V3: data[19] == modsReqV3}
	copy(st.UG[:], data[modsHead:modsBase])
	if st.V3 {
		copy(st.Plate[:], data[modsBase:modsBase+modsPlate])
	}
	if same {
		st.NosAt = old.NosAt
	}
	if st.Nos&modsNosBurning != 0 {
		if allowed {
			st.NosAt = now
		} else {
			st.Nos &^= modsNosBurning
			if now-peer.ModsNosWarnedAt >= modsLogEvery || peer.ModsNosWarnedAt == 0 {
				peer.ModsNosWarnedAt = now
				where := "an event"
				switch {
				case world.Roadtrip:
					where = "a Road Trip"
				case world.Carmeet:
					where = "a Car Meet"
				}
				world.Warnf("mods: owner %d xuid %#x car %d reports NitroSystem's NOS burning in %s, where it is off (the shim's switch did not hold, or the report came before it saw the event); not shown to others",
					peer.Owner, peer.Xuid, carID, where)
			}
		}
	}
	peer.Mods = st
	if old == nil || old.Car != carID || old.Nos&^modsNosBurning != st.Nos&^modsNosBurning || old.UG != st.UG || old.Addons != st.Addons || old.Plate != st.Plate {
		peer.ModsChanges++
		// a new plate is said at once (it is rare, and the others' games draw it from this state); the rest at most once a minute
		if now-peer.ModsLoggedAt >= modsLogEvery || peer.ModsLoggedAt == 0 || (old != nil && old.Plate != st.Plate) {
			world.Logf("mods: owner %d car %d %s%s%s (%d change(s) in the last minute)", peer.Owner, carID, modsDescribe(st.Nos, st.UG[:]), modsDescribeAddons(st.Addons),
				modsDescribePlate(st.Plate[:]), peer.ModsChanges)
			peer.ModsLoggedAt, peer.ModsChanges = now, 0
		}
	}
	others := world.Others(peer)
	if len(others) > modsMaxRecs && peer.Pos != nil && allFinite(*peer.Pos) {
		// more players than records: the nearest ones (a far car's lights and flames are not seen anyway)
		me := *peer.Pos
		dist := func(q *Peer) float64 {
			if q.Pos == nil || !allFinite(*q.Pos) {
				return 1e18
			}
			return dist3(*q.Pos, me)
		}
		sort.SliceStable(others, func(i, j int) bool { return dist(others[i]) < dist(others[j]) })
	}
	var records []byte
	n := 0
	for _, other := range others {
		if !h.modsStateLive(other, now) {
			continue
		}
		records = append(records, modsRecordOf(world, other, st.V2, st.V3)...)
		n++
		if n == modsMaxRecs {
			break
		}
	}
	reply := append([]byte(nil), data[:modsHead]...)
	reply[19], reply[53], reply[54] = modsReplyV1, 0, byte(n)
	switch {
	case st.V3:
		reply[19] = modsReplyV3
	case st.V2:
		reply[19] = modsReplyV2
	}
	if allowed {
		reply[53] = modsServerNosOK
	}
	reply = append(reply, records...)
	binary.LittleEndian.PutUint16(reply[9:], uint16(len(reply)+sideMacSize))
	h.Sock.SendTo(signed(reply, key), addr)
}
