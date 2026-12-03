package game

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fh2mp/internal/catalog"
	"fh2mp/internal/omap"
	"fh2mp/internal/pyrand"
)

// The frozen vectors the shim's test checks its wire code against (shim/tests/test_mods.c): key bytes 0..31, epoch 16..31, xuid 0x9000123456789.
var (
	modsVecKey = func() []byte {
		k := make([]byte, 32)
		for i := range k {
			k[i] = byte(i)
		}
		return k
	}()
	modsVecEpoch = func() []byte {
		e := make([]byte, 16)
		for i := range e {
			e[i] = byte(16 + i)
		}
		return e
	}()
)

const modsVecXuid = 0x9000123456789

// modsVecUG is a lit underglow: front and both sides, 10/6/6 LEDs, Rainbow Wave front, Comet right, Police rear, Static left, cyan and pink,
// brightness 0.25, 0.3 cycles a second, a 0.85 m half width, front edge 1.6 m, rear -1.4 m, side trim 80 cm, 1 cm up.
func modsVecUG() []byte {
	ug := make([]byte, modsUG)
	ug[0], ug[1], ug[2], ug[3], ug[4] = 1, 0x0b, 10, 6, 6
	ug[5], ug[6], ug[7], ug[8] = 2, 13, 7, 0
	copy(ug[9:15], []byte{0, 255, 255, 255, 25, 153})
	ug[15], ug[16] = 16, 15
	binary.LittleEndian.PutUint16(ug[17:], 850)
	binary.LittleEndian.PutUint16(ug[19:], 1600)
	binary.LittleEndian.PutUint16(ug[21:], uint16(0x10000-1400))
	ug[23], ug[24] = 80, 1
	return ug
}

func modsTestRequest(key, epoch []byte, xuid, seq uint64, car, nos byte, ug []byte) []byte {
	d := make([]byte, modsBase)
	copy(d, sideHeader[:9])
	binary.LittleEndian.PutUint16(d[9:], modsRequest)
	copy(d[11:19], modsMagic)
	d[19] = 1
	binary.LittleEndian.PutUint64(d[20:], xuid)
	binary.LittleEndian.PutUint64(d[28:], seq)
	copy(d[36:52], epoch)
	d[52], d[53] = car, nos
	copy(d[modsHead:], ug)
	return signed(d, key)
}

func vectorFile(t *testing.T, name string) string {
	t.Helper()
	return filepath.Join("..", "..", "..", "shim", "tests", "vectors", name)
}

// checkVector compares b with a frozen vector (FH2MP_WRITE_VECTORS=1 writes it instead).
func checkVector(t *testing.T, name string, b []byte) {
	t.Helper()
	path := vectorFile(t, name)
	if os.Getenv("FH2MP_WRITE_VECTORS") == "1" {
		if err := os.WriteFile(path, []byte(hex.EncodeToString(b)+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("vector %s: %v", name, err)
	}
	if got, want := hex.EncodeToString(b), strings.TrimSpace(string(raw)); got != want {
		t.Fatalf("vector %s differs:\n got %s\nwant %s", name, got, want)
	}
}

func TestModsWireRules(t *testing.T) {
	ug := modsVecUG()
	if !modsUGValid(ug) || !modsUGValid(make([]byte, modsUG)) {
		t.Fatal("a valid underglow state was refused")
	}
	bad := func(edit func(u []byte)) []byte { u := append([]byte(nil), ug...); edit(u); return u }
	for name, u := range map[string][]byte{
		"flags":         bad(func(u []byte) { u[0] = 2 }),
		"parts":         bad(func(u []byte) { u[1] = 16 }),
		"too many LEDs": bad(func(u []byte) { u[2], u[3], u[4] = 30, 3, 2 }),
		"effect":        bad(func(u []byte) { u[7] = modsUGEffects }),
		"width":         bad(func(u []byte) { binary.LittleEndian.PutUint16(u[17:], modsUGWidthMax+1) }),
		"front < rear":  bad(func(u []byte) { binary.LittleEndian.PutUint16(u[19:], uint16(0x10000-1500)) }),
		"reserved":      bad(func(u []byte) { u[26] = 1 }),
	} {
		if modsUGValid(u) {
			t.Errorf("%s: an invalid underglow state was accepted", name)
		}
	}
	req := modsTestRequest(modsVecKey, modsVecEpoch, modsVecXuid, 9, 6, modsNosSwitch|modsNosAllowed|modsNosBurning, ug)
	if len(req) != modsRequest || !modsParse(req) {
		t.Fatalf("request of %d bytes refused", len(req))
	}
	checkVector(t, "mods_request.hex", req)
	for name, edit := range map[string]func(d []byte){
		"type":     func(d []byte) { d[19] = 2 },
		"car":      func(d []byte) { d[52] = 128 },
		"nos":      func(d []byte) { d[53] = 0x10 },
		"reserved": func(d []byte) { d[54] = 1 },
		"length":   func(d []byte) { d[9]++ },
	} {
		d := append([]byte(nil), req...)
		edit(d)
		if modsParse(d) {
			t.Errorf("%s: a malformed request was accepted", name)
		}
	}
}

type modsRig struct {
	t     *testing.T
	clk   *fakeClock
	sock  *fakeSock
	hub   *Hub
	w     *World
	peers []*Peer
	keys  [][]byte
	log   []string
}

// newModsRig is a hub with one Free Roam world and n ticket-bound, entered players (owner i+1, car i+3, xuid 0x9000000000000100+i).
func newModsRig(t *testing.T, n int, roadtrip bool) *modsRig {
	t.Helper()
	t.Setenv("FH2MP_UDP_AUTH", "ticket")
	r := &modsRig{t: t, clk: &fakeClock{t: 1000}}
	r.sock = &fakeSock{clk: r.clk}
	cat, err := catalog.Load()
	if err != nil {
		t.Fatal("the embedded catalog does not load:", err)
	}
	out := NewLogOut(func(chunk string) error {
		r.log = append(r.log, strings.Split(strings.TrimRight(chunk, "\n"), "\n")...)
		return nil
	})
	hub, err := NewHub(HubConfig{Clock: r.clk, Rng: pyrand.New(1), Sock: r.sock, Out: out, Catalog: cat, CtlSend: func([]byte, Addr) {}, Sinks: &Sinks{}})
	if err != nil {
		t.Fatal(err)
	}
	r.hub = hub
	w, err := NewWorld("[test]", out, r.clk, pyrand.New(1), r.sock, nil, &Sinks{}, func() *catalog.Catalog { return cat }, roadtrip, false, 0)
	if err != nil {
		t.Fatal(err)
	}
	w.Hub = hub
	r.w = w
	for i := 0; i < n; i++ {
		p := NewPeer(Addr{"10.0.0.1", 40000 + i}, 1000)
		car := i + 3
		p.Owner, p.Xuid, p.Connected, p.Entered, p.ConnectedAt, p.CarID = i+1, 0x9000000000000100+uint64(i), true, true, 900, &car
		p.State, p.OpenedAt = PeerConnected, 900
		pos := [3]float64{float64(i) * 10, 0, 0}
		p.Pos = &pos
		w.Peers.Set(p.Addr, p)
		hub.Route.Set(p.Addr, w)
		key := make([]byte, 32)
		for k := range key {
			key[k] = byte(100 + i*7 + k) // never the vector key
		}
		hub.Bound[p.Addr] = boundEnt{xuid: p.Xuid, until: 5000, key: string(key)}
		hub.Keys[p.Xuid] = map[string]float64{string(key): 5000}
		hub.TicketEpochs[p.Addr] = modsVecEpoch
		r.peers = append(r.peers, p)
		r.keys = append(r.keys, key)
	}
	return r
}

// send has player i report its state; -> the server's reply to it (nil: none).
func (r *modsRig) send(i int, seq uint64, nos byte, ug []byte) []byte {
	r.t.Helper()
	p := r.peers[i]
	before := len(r.sock.sent)
	r.hub.Handle(modsTestRequest(r.keys[i], modsVecEpoch, p.Xuid, seq, byte(*p.CarID), nos, ug), p.Addr)
	if len(r.sock.sent) == before {
		return nil
	}
	reply := r.sock.sent[len(r.sock.sent)-1].data
	m := hmac.New(sha256.New, r.keys[i])
	m.Write(reply[:len(reply)-sideMacSize])
	if !hmac.Equal(m.Sum(nil), reply[len(reply)-sideMacSize:]) || reply[19] != 2 || int(binary.LittleEndian.Uint16(reply[9:])) != len(reply) {
		r.t.Fatalf("player %d got a reply that is not a signed type 2 mod state reply: % x", i, reply)
	}
	return reply
}

func modsRecords(reply []byte) [][]byte {
	var out [][]byte
	for k := 0; k < int(reply[54]); k++ {
		out = append(out, reply[modsHead+modsRecord*k:modsHead+modsRecord*(k+1)])
	}
	return out
}

// Prod 2026-11-27 (xuid 0x90000bd3d29d0): a player stayed 64 min in Free Roam without a signed-in LSP request after the first 10 min; the
// ticket key lapsed and lights, horn and mod sync were refused while the game connection lived. A key bound to a live connection stays valid;
// one whose connection ended lapses as before.
func TestATicketKeyLivesWithItsConnection(t *testing.T) {
	r := newModsRig(t, 2, false)
	for i := range r.peers {
		r.hub.Keys[r.peers[i].Xuid][string(r.keys[i])] = r.clk.t + AuthTTLSeconds
	}
	r.hub.Route.Delete(r.peers[1].Addr) // player 2's connection ended
	for step := 0; step < 64; step++ {
		r.clk.t += 60
		r.hub.Sweep()
	}
	if r.send(0, 1, modsNosSwitch, make([]byte, modsUG)) == nil {
		t.Fatal("a connected player's key lapsed after 64 min without a sign-in renewal")
	}
	if _, ok := r.hub.Keys[r.peers[1].Xuid][string(r.keys[1])]; ok {
		t.Fatal("the key of an ended connection was kept alive")
	}
}

// Prod 2026-11-26 (xuid 0x9000045fd30f9, Encore 2.1.0): the launcher signed in 39 times in a day; each sign-in brought a new ticket key and the
// replaced sessions' keys stayed until they lapsed, so at 16 the newest sign-in's key was refused. Now a key no live connection uses goes first.
func TestASignInLoopDoesNotLockTheNewestSessionOut(t *testing.T) {
	r := newModsRig(t, 1, false)
	x := r.peers[0].Xuid
	keyHex := func(i int) string { return fmt.Sprintf("%064x", 0x5000+i) }
	for i := 0; i < 15; i++ { // 15 replaced sessions plus the live connection's key: the limit
		r.clk.t++
		r.hub.ControlText(fmt.Sprintf("auth %x 10.0.0.1 %s", x, keyHex(i)), nil)
	}
	if len(r.hub.Keys[x]) != 16 {
		t.Fatalf("%d keys", len(r.hub.Keys[x]))
	}
	r.hub.ControlText(fmt.Sprintf("auth %x 10.0.0.1 %s", x, keyHex(99)), nil)
	newest, _ := hex.DecodeString(keyHex(99))
	oldest, _ := hex.DecodeString(keyHex(0))
	if _, ok := r.hub.Keys[x][string(newest)]; !ok {
		t.Fatal("the newest sign-in's key was refused")
	}
	if _, ok := r.hub.Keys[x][string(oldest)]; ok {
		t.Fatal("the oldest idle key stayed")
	}
	if _, ok := r.hub.Keys[x][string(r.keys[0])]; !ok {
		t.Fatal("the key of the live connection went")
	}
	if r.send(0, 1, modsNosSwitch, make([]byte, modsUG)) == nil {
		t.Fatal("the live connection lost its side channel")
	}
}

// Two players in Free Roam: each sees the other's underglow and NOS, NOS is allowed; in an event it is not, and a burn there is not shown.
func TestModsRelayAndNosRule(t *testing.T) {
	r := newModsRig(t, 2, false)
	ug := modsVecUG()
	a := r.send(0, 1, modsNosSwitch|modsNosAllowed|modsNosBurning, ug)
	if a == nil || a[53] != modsServerNosOK || a[54] != 0 {
		t.Fatalf("first reply: % x", a)
	}
	b := r.send(1, 1, modsNosSwitch, make([]byte, modsUG))
	recs := modsRecords(b)
	if b[53] != modsServerNosOK || len(recs) != 1 || recs[0][0] != 1 || recs[0][1] != 3 || recs[0][2] != modsNosSwitch|modsNosAllowed|modsNosBurning ||
		!bytes.Equal(recs[0][4:], ug) {
		t.Fatalf("B's reply does not carry A's state: % x", b)
	}
	if !r.w.nosBurningRecently(r.peers[0]) || r.w.nosBurningRecently(r.peers[1]) {
		t.Fatal("the push check's NOS window is wrong")
	}

	// A enters an event: NOS is off for A (the reply says so) and A's burn is neither stored nor shown
	r.clk.t += 0.1
	r.w.Event = &Event{Started: r.clk.t, Finished: omap.New[*Peer, float64](), Quit: map[*Peer]bool{}, People: []*Peer{r.peers[0]}}
	a = r.send(0, 2, modsNosSwitch|modsNosBurning, ug)
	if a[53] != 0 {
		t.Fatalf("NOS allowed in an event: % x", a)
	}
	found := false
	for _, l := range r.log {
		found = found || strings.Contains(l, "reports NitroSystem's NOS burning in an event")
	}
	if !found {
		t.Fatalf("no warning for a NOS burn in an event; log %q", r.log)
	}
	b = r.send(1, 2, modsNosSwitch, make([]byte, modsUG))
	if recs = modsRecords(b); len(recs) != 1 || recs[0][2]&modsNosBurning != 0 {
		t.Fatalf("a NOS burn in an event was shown to B: % x", b)
	}
	r.clk.t += modsNosGrace + 0.1
	if r.w.nosBurningRecently(r.peers[0]) {
		t.Fatal("the push check stays quiet after the grace although NOS was off")
	}

	// a stale state is not relayed; a replayed sequence number gets no answer
	r.clk.t += modsLease + 0.1
	if b = r.send(1, 3, 0, make([]byte, modsUG)); len(modsRecords(b)) != 0 {
		t.Fatalf("a state older than the lease was relayed: % x", b)
	}
	if again := r.send(1, 3, 0, make([]byte, modsUG)); again != nil {
		t.Fatal("a replayed sequence number was answered")
	}
}

// A Road Trip world never allows NOS.
func TestModsNosOffInRoadTrip(t *testing.T) {
	r := newModsRig(t, 1, true)
	if a := r.send(0, 1, modsNosSwitch|modsNosBurning, make([]byte, modsUG)); a == nil || a[53] != 0 {
		t.Fatalf("NOS allowed in a Road Trip: % x", a)
	}
}

// A request signed with another key, or for another car than the server has, is ignored.
func TestModsRefusesForeignRequests(t *testing.T) {
	r := newModsRig(t, 1, false)
	p := r.peers[0]
	before := len(r.sock.sent)
	r.hub.Handle(modsTestRequest(modsVecKey, modsVecEpoch, p.Xuid, 1, byte(*p.CarID), 0, make([]byte, modsUG)), p.Addr)
	r.hub.Handle(modsTestRequest(r.keys[0], modsVecEpoch, p.Xuid, 2, byte(*p.CarID)+1, 0, make([]byte, modsUG)), p.Addr)
	if len(r.sock.sent) != before || p.Mods != nil {
		t.Fatal("a request with a foreign signature or the wrong car was acted on")
	}
}

// The reply the shim's test reads (tests/vectors/mods_reply.hex): to the vector request, from a Free Roam world where owner 10, car 5 burns NOS with
// the vector underglow.
func TestModsReplyVector(t *testing.T) {
	req := modsTestRequest(modsVecKey, modsVecEpoch, modsVecXuid, 9, 6, modsNosSwitch|modsNosAllowed|modsNosBurning, modsVecUG())
	reply := append([]byte(nil), req[:modsHead]...)
	reply[19], reply[53], reply[54] = 2, modsServerNosOK, 1
	rec := make([]byte, modsRecord)
	rec[0], rec[1], rec[2] = 10, 5, modsNosSwitch|modsNosAllowed|modsNosBurning
	copy(rec[4:], modsVecUG())
	reply = append(reply, rec...)
	binary.LittleEndian.PutUint16(reply[9:], uint16(len(reply)+sideMacSize))
	checkVector(t, "mods_reply.hex", signed(reply, modsVecKey))
}

// A NOS burn where it is allowed keeps the push check quiet; the same push without it is logged.
func TestPushCheckSkipsAllowedNos(t *testing.T) {
	g := func(nos bool) int {
		r := newLoadRig(t, 1)
		p := r.peers[0]
		r.w.Event = nil
		mid := int64(1234)
		p.ModelID = &mid
		speed, x := 30.0, 0.0
		hits := 0
		for i := 0; float64(i)*0.05 <= 6; i++ {
			if nos {
				p.Mods = &ModState{NosAt: r.clk.t}
			}
			r.w.TrackPush(p, pushBody([3]float64{speed, 0, 0}, 0), [3]float64{x, 0, 0}, uint64(uint32(i*50)), 0)
			speed += 25 * 0.05
			x += speed * 0.05
		}
		for _, l := range r.log {
			if strings.Contains(l, "PUSH") {
				hits++
			}
		}
		return hits
	}
	if g(false) == 0 {
		t.Fatal("the push without NOS was not logged (the test does not push hard enough)")
	}
	if n := g(true); n != 0 {
		t.Fatalf("%d PUSH line(s) for an allowed NOS burn", n)
	}
}

func modsTestRequestV2(key, epoch []byte, xuid, seq uint64, car, nos, addons byte, ug []byte) []byte {
	d := modsTestRequest(key, epoch, xuid, seq, car, nos, ug)[:modsBase]
	d[19], d[54] = modsReqV2, addons
	return signed(d, key)
}

// v2 requests carry PoliceLightbars' flags (loaded, flashing); a lit bar without the DLL, or an unknown bit, is malformed, as is any flag in v1.
func TestModsV2WireRules(t *testing.T) {
	ug := modsVecUG()
	for addons, ok := range map[byte]bool{0: true, modsAddonLightbars: true, modsAddonLightbars | modsAddonLightsOn: true, modsAddonLightsOn: false, 0x04: false, 0x80: false} {
		if got := modsParse(modsTestRequestV2(modsVecKey, modsVecEpoch, modsVecXuid, 9, 6, 0, addons, ug)); got != ok {
			t.Errorf("v2 request with add-on byte %#x accepted %v, want %v", addons, got, ok)
		}
	}
	req := modsTestRequestV2(modsVecKey, modsVecEpoch, modsVecXuid, 9, 6, modsNosSwitch|modsNosAllowed|modsNosBurning, modsAddonLightbars|modsAddonLightsOn, ug)
	checkVector(t, "mods_request_v2.hex", req)
	for _, typ := range []byte{2, 4, 5} {
		d := append([]byte(nil), req...)
		d[19] = typ
		if modsParse(d) {
			t.Errorf("request of type %d accepted", typ)
		}
	}
}

// A v2 player sees the others' bar flags in v2 replies; a v1 player (an older shim) gets v1 replies with the byte at 0, as before.
func TestModsV2CarriesTheLightbar(t *testing.T) {
	r := newModsRig(t, 3, false)
	zero := make([]byte, modsUG)
	sendV2 := func(i int, seq uint64, addons byte) []byte {
		t.Helper()
		p := r.peers[i]
		before := len(r.sock.sent)
		r.hub.Handle(modsTestRequestV2(r.keys[i], modsVecEpoch, p.Xuid, seq, byte(*p.CarID), 0, addons, zero), p.Addr)
		if len(r.sock.sent) == before {
			t.Fatalf("player %d got no reply", i)
		}
		reply := r.sock.sent[len(r.sock.sent)-1].data
		if reply[19] != modsReplyV2 {
			t.Fatalf("a v2 request got a type %d reply", reply[19])
		}
		return reply
	}
	sendV2(0, 1, modsAddonLightbars|modsAddonLightsOn)
	r.send(1, 1, 0, zero) // v1: the rig's send insists on a type 2 reply
	b := sendV2(2, 1, modsAddonLightbars)
	flags := map[byte]byte{}
	for _, rec := range modsRecords(b) {
		flags[rec[0]] = rec[3]
	}
	if flags[1] != modsAddonLightbars|modsAddonLightsOn || flags[2] != 0 || len(flags) != 2 {
		t.Fatalf("v2 reply's add-on flags by owner %v, want owner 1 flashing, owner 2 none", flags)
	}
	r.clk.t += 0.1
	a := r.send(1, 2, 0, zero)
	for _, rec := range modsRecords(a) {
		if rec[3] != 0 {
			t.Fatalf("a v1 reply carries add-on byte %#x for owner %d", rec[3], rec[0])
		}
	}
	found := false
	for _, l := range r.log {
		found = found || strings.Contains(l, "mods: owner 1 car 3 no NitroSystem, underglow dark, PoliceLightbars flashing")
	}
	if !found {
		t.Fatalf("no state line for the flashing bar: %q", r.log)
	}
}

// The v2 reply the shim's test reads (tests/vectors/mods_reply_v2.hex): to the v2 vector request, owner 10 car 5 with a flashing bar.
func TestModsReplyV2Vector(t *testing.T) {
	req := modsTestRequestV2(modsVecKey, modsVecEpoch, modsVecXuid, 9, 6, modsNosSwitch|modsNosAllowed|modsNosBurning, modsAddonLightbars|modsAddonLightsOn, modsVecUG())
	reply := append([]byte(nil), req[:modsHead]...)
	reply[19], reply[53], reply[54] = modsReplyV2, modsServerNosOK, 1
	rec := make([]byte, modsRecord)
	rec[0], rec[1], rec[2], rec[3] = 10, 5, modsNosSwitch, modsAddonLightbars|modsAddonLightsOn
	copy(rec[4:], modsVecUG())
	reply = append(reply, rec...)
	binary.LittleEndian.PutUint16(reply[9:], uint16(len(reply)+sideMacSize))
	checkVector(t, "mods_reply_v2.hex", signed(reply, modsVecKey))
}

// modsVecPlate is the plate "FH2MP" with the gold sticker in the last field (F H 2 M P, two spaces, {2}) on car 2145.
func modsVecPlate() []byte {
	return []byte{modsPlateLoaded, 6, 8, 29, 13, 16, 0, 0, 39, 0, 0x61, 0x08}
}

func modsTestRequestV3(key, epoch []byte, xuid, seq uint64, car, nos, addons byte, ug, plate []byte) []byte {
	d := modsTestRequest(key, epoch, xuid, seq, car, nos, ug)[:modsBase]
	d[19], d[54] = modsReqV3, addons
	d = append(d, plate...)
	binary.LittleEndian.PutUint16(d[9:], uint16(modsRequestV3))
	return signed(d, key)
}

// v3 requests carry the plate: the mod's flag, eight fields under 40, the reserved byte 0; a plate without the mod is all zero; a plate in a
// v2-length request, or a v3 type at the v2 length, is malformed.
func TestModsV3WireRules(t *testing.T) {
	ug := modsVecUG()
	cases := []struct {
		plate []byte
		ok    bool
	}{
		{modsVecPlate(), true},
		{make([]byte, modsPlate), true},
		{[]byte{modsPlateLoaded | modsPlateRemoved, 8, 15, 18, 9, 26, 15, 14, 37, 0, 0, 0}, true},
		{[]byte{modsPlateLoaded, 40, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}, false},
		{[]byte{modsPlateLoaded, 1, 1, 1, 1, 1, 1, 1, 1, 1, 0, 0}, false},
		{[]byte{0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}, false},
		{[]byte{modsPlateRemoved, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}, false},
		{[]byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0x61, 0x08}, false}, // a car without the mod
		{[]byte{0x05, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}, false},
	}
	for _, c := range cases {
		if got := modsParse(modsTestRequestV3(modsVecKey, modsVecEpoch, modsVecXuid, 9, 6, 0, 0, ug, c.plate)); got != c.ok {
			t.Errorf("v3 request with plate % x accepted %v, want %v", c.plate, got, c.ok)
		}
	}
	req := modsTestRequestV3(modsVecKey, modsVecEpoch, modsVecXuid, 9, 6, modsNosSwitch, modsAddonLightbars, ug, modsVecPlate())
	if len(req) != modsRequestV3 {
		t.Fatalf("v3 request is %d bytes", len(req))
	}
	checkVector(t, "mods_request_v3.hex", req)
	short := modsTestRequestV2(modsVecKey, modsVecEpoch, modsVecXuid, 9, 6, 0, 0, ug)
	short[19] = modsReqV3
	if modsParse(short) {
		t.Error("a type 5 request without the plate was accepted")
	}
	long := append([]byte(nil), req...)
	long[19] = modsReqV2
	if modsParse(long) {
		t.Error("a type 3 request with a plate was accepted")
	}
	if got := modsPlateText(modsVecPlate()); got != "FH2MP  {2}" {
		t.Errorf("plate text %q", got)
	}
}

// A v3 player sees the others' plates (v3 records); a v2 player gets v2 records without them; an older player's plate is all zero.
func TestModsV3CarriesThePlate(t *testing.T) {
	r := newModsRig(t, 3, false)
	zero := make([]byte, modsUG)
	sendV3 := func(i int, seq uint64, plate []byte) []byte {
		t.Helper()
		p := r.peers[i]
		before := len(r.sock.sent)
		r.hub.Handle(modsTestRequestV3(r.keys[i], modsVecEpoch, p.Xuid, seq, byte(*p.CarID), 0, 0, zero, plate), p.Addr)
		if len(r.sock.sent) == before {
			t.Fatalf("player %d got no reply", i)
		}
		reply := r.sock.sent[len(r.sock.sent)-1].data
		if reply[19] != modsReplyV3 || int(binary.LittleEndian.Uint16(reply[9:])) != len(reply) || len(reply) != modsHead+modsRecordV3*int(reply[54])+sideMacSize {
			t.Fatalf("a v3 request got % x", reply)
		}
		return reply
	}
	records := func(reply []byte) map[byte][]byte {
		out := map[byte][]byte{}
		for k := 0; k < int(reply[54]); k++ {
			rec := reply[modsHead+modsRecordV3*k : modsHead+modsRecordV3*(k+1)]
			out[rec[0]] = rec[modsRecord:]
		}
		return out
	}
	sendV3(0, 1, modsVecPlate())
	r.send(1, 1, 0, zero)
	got := records(sendV3(2, 1, make([]byte, modsPlate)))
	if len(got) != 2 || !bytes.Equal(got[1], modsVecPlate()) || !bytes.Equal(got[2], make([]byte, modsPlate)) {
		t.Fatalf("v3 reply's plates by owner % x", got)
	}
	r.clk.t += 0.1
	removed := []byte{modsPlateLoaded | modsPlateRemoved, 6, 8, 29, 13, 16, 0, 0, 39, 0, 0x61, 0x08}
	sendV3(0, 2, removed)
	found := false
	for _, l := range r.log {
		found = found || strings.Contains(l, `mods: owner 1 car 3 no NitroSystem, underglow dark, licence plate removed ("FH2MP  {2}")`)
	}
	if !found {
		t.Fatalf("no state line for the removed plate: %q", r.log)
	}
	if got = records(sendV3(2, 2, make([]byte, modsPlate))); !bytes.Equal(got[1], removed) {
		t.Fatalf("the removed plate did not reach owner 3: % x", got[1])
	}
	v2 := func() []byte {
		p := r.peers[1]
		r.hub.Handle(modsTestRequestV2(r.keys[1], modsVecEpoch, p.Xuid, 2, byte(*p.CarID), 0, 0, zero), p.Addr)
		return r.sock.sent[len(r.sock.sent)-1].data
	}()
	if v2[19] != modsReplyV2 || len(v2) != modsHead+modsRecord*int(v2[54])+sideMacSize {
		t.Fatalf("a v2 request got % x", v2)
	}
}

// The v3 reply the shim's test reads (tests/vectors/mods_reply_v3.hex): to the v3 vector request, owner 10 car 5 with the vector plate.
func TestModsReplyV3Vector(t *testing.T) {
	req := modsTestRequestV3(modsVecKey, modsVecEpoch, modsVecXuid, 9, 6, modsNosSwitch, modsAddonLightbars, modsVecUG(), modsVecPlate())
	reply := append([]byte(nil), req[:modsHead]...)
	reply[19], reply[53], reply[54] = modsReplyV3, modsServerNosOK, 1
	binary.LittleEndian.PutUint16(reply[9:], 0)
	rec := make([]byte, modsRecordV3)
	rec[0], rec[1], rec[2], rec[3] = 10, 5, modsNosSwitch, modsAddonLightbars
	copy(rec[4:], modsVecUG())
	copy(rec[modsRecord:], modsVecPlate())
	reply = append(reply, rec...)
	binary.LittleEndian.PutUint16(reply[9:], uint16(len(reply)+sideMacSize))
	checkVector(t, "mods_reply_v3.hex", signed(reply, modsVecKey))
}
