package game

import (
	"strings"
	"testing"

	"fh2mp/internal/bits"
	"fh2mp/internal/netv2"
)

// bytesMsg is a message of n bytes whose type is 43 (0xab & 0x7f).
func bytesMsg(n int) netv2.Baked {
	return netv2.Bake(func(w *bits.Writer) {
		for k := 0; k < n; k++ {
			w.Bits(0xab, 8)
		}
	})
}

// FH2 1.0.0.64 takes a datagram of up to 0x55c = 1372 bytes (Connection::ReadPacketHeader game+0x17672b0 disconnects above it with
// 0x80600007). A datagram above it is logged and dropped so no peer is disconnected.
func TestADatagramTheGameWouldRefuseIsLoggedAndDropped(t *testing.T) {
	r := newLoadRig(t, 1)
	p := r.peers[0]
	sock := r.w.Sock.(*fakeSock)

	p.Outbox = []netv2.Baked{bytesMsg(1372 - 11)} // with the 11-byte header exactly the largest the game takes
	r.w.FlushPeer(p)
	if len(sock.sent) != 1 || len(sock.sent[0].data) != 1372 {
		t.Fatalf("sent %d datagram(s)", len(sock.sent))
	}
	for _, l := range r.log {
		if strings.Contains(l, "the game disconnects on more than") {
			t.Fatalf("a 1372-byte datagram logged: %s", l)
		}
	}

	p.Outbox = []netv2.Baked{bytesMsg(1372 - 11 + 1)}
	r.w.FlushPeer(p)
	if len(sock.sent) != 1 {
		t.Fatalf("the 1373-byte datagram was sent instead of dropped: %d datagram(s)", len(sock.sent))
	}
	found := false
	for _, l := range r.log {
		if strings.Contains(l, "WARN") && strings.Contains(l, "a datagram of 1373 bytes (1 message(s), the first of type 43 and 10896 bits) goes to owner 1 xuid 0x64; "+
			"the game disconnects on more than 1372 (reason 0x80600007") && strings.Contains(l, "dropped") {
			found = true
		}
	}
	if !found {
		t.Fatalf("no line for the dropped 1373-byte datagram in %q", r.log)
	}
}

func TestOversizeIncomingObjectRejectedBeforeRelay(t *testing.T) {
	r := newLoadRig(t, 2)
	sender, other := r.peers[0], r.peers[1]
	other.Outbox = nil

	// Router 3 (console): idBits=5, typeBits=0. Send a 1400-byte (11200-bit) MsgObjectUpdate which exceeds GameMaxDatagramBytes.
	msg := netv2.Bake(func(bw *bits.Writer) {
		bw.Bits(uint64(netv2.MsgObjectUpdate), 7)
		bw.Bits(3, 4)      // router 3
		bw.Bits(0, 2)      // flags 00
		bw.Bits(0, 5)      // oid
		bw.Bits(1, 8)      // seq
		bw.Bits(11200, 14) // 1400 bytes
		for i := 0; i < 1400; i++ {
			bw.Bits(0xaa, 8)
		}
	})
	pkt := netv2.PackMessages([]netv2.Baked{msg}, netv2.UnreliableID, 0, 0)
	r.w.Handle(pkt, sender.Addr)

	if hist, ok := sender.Objs.Get(ObjKey{3, 0}); ok && len(hist) > 0 {
		t.Fatalf("oversize object was stored in sender.Objs (%d entries)", len(hist))
	}
	if len(other.Outbox) != 0 {
		t.Fatalf("oversize object was relayed to other peer (%d messages)", len(other.Outbox))
	}
}

func TestRelayHistoryCapAndCompactThresholdBounded(t *testing.T) {
	r := newLoadRig(t, 1)
	p := r.peers[0]
	key := ObjKey{netv2.RouterCar, 1}
	payload := bits.FromUint64(0x1234)
	for i := 0; i < RelayHistoryCap+500; i++ {
		r.w.rememberAndRelay(p, netv2.MsgObjectUpdate, netv2.RouterCar, 1, nil, i%0xFF, 16, payload, nil)
	}
	hist, _ := p.Objs.Get(key)
	if len(hist) > RelayHistoryCap {
		t.Fatalf("history exceeded RelayHistoryCap: %d > %d", len(hist), RelayHistoryCap)
	}
	if capAt := p.CompactAt[key]; capAt > RelayHistoryCap {
		t.Fatalf("CompactAt exceeded RelayHistoryCap: %d > %d", capAt, RelayHistoryCap)
	}
}
