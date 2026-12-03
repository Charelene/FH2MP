package game

import (
	"encoding/binary"
	"testing"
)

// sideKind is one side-channel request kind: how a signed request of player i of a modsRig looks.
type sideKind struct {
	name string
	req  func(r *modsRig, i int, seq uint64) []byte
}

func sideHead(n int, magic string, kind byte, xuid, seq uint64) []byte {
	d := make([]byte, n)
	copy(d, sideHeader[:9])
	binary.LittleEndian.PutUint16(d[9:], uint16(n+sideMacSize))
	copy(d[11:19], magic)
	d[19] = kind
	binary.LittleEndian.PutUint64(d[20:], xuid)
	binary.LittleEndian.PutUint64(d[28:], seq)
	copy(d[36:52], modsVecEpoch)
	return d
}

// Every side-channel kind the hub knows. A new kind goes here, so it is checked like its siblings.
var sideKinds = []sideKind{
	{"lighting", func(r *modsRig, i int, seq uint64) []byte {
		p := r.peers[i]
		d := sideHead(lightingBase, lightingMagic, 1, p.Xuid, seq)
		d[52], d[53] = byte(*p.CarID), 1
		return signed(d, r.keys[i])
	}},
	{"horn", func(r *modsRig, i int, seq uint64) []byte {
		p := r.peers[i]
		return honkTestRequest(r.keys[i], modsVecEpoch, p.Xuid, seq, byte(*p.CarID), 1, 1, false)
	}},
	{"car select", func(r *modsRig, i int, seq uint64) []byte {
		p := r.peers[i]
		d := sideHead(carselBase, carselMagic, 1, p.Xuid, seq)
		d[52] = 1
		return signed(d, r.keys[i])
	}},
	{"mods", func(r *modsRig, i int, seq uint64) []byte {
		p := r.peers[i]
		return modsTestRequest(r.keys[i], modsVecEpoch, p.Xuid, seq, byte(*p.CarID), 0, modsVecUG())
	}},
	{"event options", func(r *modsRig, i int, seq uint64) []byte {
		return eventoptsTestRequest(r.keys[i], modsVecEpoch, r.peers[i].Xuid, seq, 1)
	}},
	{"quick chat", func(r *modsRig, i int, seq uint64) []byte {
		return quickchatTestRequest(r.keys[i], modsVecEpoch, r.peers[i].Xuid, seq, 1, 2)
	}},
}

// sideRun sends one signed request of player 1 over the tunnel address `from`, through HandleDatagram with workers or Handle without; -> the
// datagrams the server sent, the tunnel addresses kept, the worker pauses it took and the size of the datagram the catch-all world parsed (0: none).
func sideRun(t *testing.T, k sideKind, workers bool) (sent []outRow, kept []Addr, stops int64, idle int) {
	r := newModsRig(t, 3, false)
	keep := &keepRecorder{}
	r.hub.Tunnel = keep
	if workers {
		r.hub.StartWorkers(2, true)
		t.Cleanup(r.hub.StopWorkers)
	}
	from := Addr{"10.0.0.1", 51234}
	before := r.hub.stopCalls.Load()
	r.hub.Idle.rx = rxState{}
	if workers {
		r.hub.HandleDatagram(k.req(r, 1, 7), from)
	} else {
		r.hub.Handle(k.req(r, 1, 7), from)
	}
	return append([]outRow(nil), r.sock.sent...), keep.kept, r.hub.stopCalls.Load() - before, r.hub.Idle.rx.size
}

// Each kind reaches its own handler and nothing else, the same with and without workers, and a signed request keeps the tunnel it came over
// (an eventopts request used to fall through to the NetV2 path with workers; eventopts and quick chat used to skip KeepSide).
func TestSideKindsDispatchAuthAndKeep(t *testing.T) {
	for _, k := range sideKinds {
		t.Run(k.name, func(t *testing.T) {
			plain, plainKept, _, _ := sideRun(t, k, false)
			sent, kept, stops, idle := sideRun(t, k, true)
			if idle != 0 {
				t.Fatalf("with workers the request also went to the catch-all world as a %d-byte NetV2 datagram", idle)
			}
			if len(plainKept) != 1 || plainKept[0] != (Addr{"10.0.0.1", 51234}) {
				t.Fatalf("without workers the signed request kept %v, want the tunnel address once", plainKept)
			}
			if len(kept) != 1 || kept[0] != plainKept[0] {
				t.Fatalf("with workers the signed request kept %v, want %v", kept, plainKept)
			}
			if len(sent) != len(plain) {
				t.Fatalf("with workers the server sent %d datagram(s), without %d: the request went somewhere else too", len(sent), len(plain))
			}
			for i := range sent {
				if string(sent[i].data) != string(plain[i].data) || sent[i].addr != plain[i].addr {
					t.Fatalf("datagram %d differs with workers: % x to %v, without: % x to %v", i, sent[i].data, sent[i].addr, plain[i].data, plain[i].addr)
				}
			}
			if stops != 1 {
				t.Fatalf("with workers the request took %d worker pause(s), want 1 (its world has no worker of its own here)", stops)
			}
		})
	}
}
