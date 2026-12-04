package game

import (
	"strings"
	"testing"

	"fh2mp/internal/bits"
	"fh2mp/internal/netv2"
	"fh2mp/internal/omap"
)

func openConnMsg(xuid uint64) netv2.Baked {
	return netv2.Bake(func(w *bits.Writer) {
		w.Bits(uint64(netv2.MsgOpenConnection), 7)
		w.String(netv2.VersionString)
		w.String(netv2.GameString)
		w.Bits(0, 2)
		w.Bits(xuid, 64)
		w.Bits(LobbyTypeFreeRoam, 32)
		w.Bits(0, 32)
		w.Bits(7, 32)
	})
}

func openRespAckMsg(echo uint64) netv2.Baked {
	return netv2.Bake(func(w *bits.Writer) {
		w.Bits(uint64(netv2.MsgOpenConnectionResponse), 7)
		w.Bits(0, 2)
		w.Bits(ResponseAck, 3)
		w.Bits(echo, 32)
		w.Bits(1, 32)
	})
}

func TestSinglePacketOpenAndResponseRefused(t *testing.T) {
	r := newModsRig(t, 1, false)
	victim := r.peers[0]
	r.hub.UDPAuth = "required"
	r.hub.Authed[victim.Xuid] = authEnt{ip: victim.Addr.IP, until: r.clk.t + 600}

	// Spoofed attacker from another port on victim's IP sends [OpenConnection, OpenConnectionResponse(echo=1)] in one datagram.
	spoof := Addr{victim.Addr.IP, victim.Addr.Port + 99}
	pkt := netv2.PackMessages([]netv2.Baked{openConnMsg(victim.Xuid), openRespAckMsg(1)}, netv2.UnreliableID, 0, 0)
	r.hub.Handle(pkt, spoof)

	// Victim must still be connected (replaceConnections is deferred until handshake ACK).
	if !victim.Connected {
		t.Fatal("spoofed OpenConnection kicked the live victim before handshake completion")
	}
	if sp, ok := r.w.Peers.Get(spoof); ok && sp.Connected {
		t.Fatal("attacker completed handshake in a single datagram")
	}
}

func TestSecondaryOpenConnectionIgnored(t *testing.T) {
	r := newLoadRig(t, 1)
	p := r.peers[0]
	ownerBefore := p.Owner
	ping := netv2.Bake(func(w *bits.Writer) {
		w.Bits(uint64(netv2.MsgPing), 7)
		w.Bits(42, 32)
	})
	pkt := netv2.PackMessages([]netv2.Baked{ping, openConnMsg(p.Xuid)}, netv2.UnreliableID, 0, 0)
	r.w.Handle(pkt, p.Addr)
	if !p.Connected || p.Owner != ownerBefore {
		t.Fatalf("secondary MsgOpenConnection reset peer state: connected=%v owner=%d", p.Connected, p.Owner)
	}
}

func TestTagCollisionRequiresInvolvedParticipant(t *testing.T) {
	r := newLoadRig(t, 3)
	p1, p2, outsider := r.peers[0], r.peers[1], r.peers[2]
	ev := &Event{
		People:  []*Peer{p1, p2},
		Members: map[*Peer]struct{}{p1: {}, p2: {}},
		Begun:   true,
		Racing:  true,
		Tag: &Tag{
			Mode:     TagModes[RaceModeKing],
			Buckets:  omap.New[*Peer, int](),
			Assigned: true,
		},
	}
	ev.Tag.Buckets.Set(p1, TagBucketIt)
	ev.Tag.Buckets.Set(p2, 0)
	r.w.Event = ev

	// Outsider (not in event) tries to forge collision between p1 and p2 using two relay keys.
	r.w.TagCollision(outsider, carKey{kind: "relay", owner: uint64(p1.Owner)}, carKey{kind: "relay", owner: uint64(p2.Owner)}, TagBucketIt, 0, 0, TagBucketIt)
	if ev.Tag.bucket(p1) != TagBucketIt || ev.Tag.bucket(p2) != 0 {
		t.Fatalf("outsider altered tag buckets: p1=%d p2=%d", ev.Tag.bucket(p1), ev.Tag.bucket(p2))
	}

	// Involved participant p2 reports collision with p1 -> succeeds.
	r.w.TagCollision(p2, carKey{kind: "relay", owner: uint64(p1.Owner)}, carKey{kind: "own"}, TagBucketIt, 0, 0, TagBucketIt)
	if ev.Tag.bucket(p1) != 0 || ev.Tag.bucket(p2) != TagBucketIt {
		t.Fatalf("legitimate tag collision ignored: p1=%d p2=%d", ev.Tag.bucket(p1), ev.Tag.bucket(p2))
	}
}

func TestLastManRefusalToastDelivered(t *testing.T) {
	r := newModsRig(t, 2, false)
	w, leader := r.w, r.peers[0]
	lastManOptions(t, w)
	w.SetLastMan(true, leader, "test", true)
	leader.Entered = true
	if !w.lastManShort(leader) {
		t.Fatal("expected single-racer Last Man Standing to be refused")
	}
	if w.LastMan {
		t.Fatal("w.LastMan should be false after refusal")
	}
	before := len(r.sock.sent)
	r.hub.Handle(eventoptsTestRequest(r.keys[0], modsVecEpoch, leader.Xuid, 1, eventoptsNone), leader.Addr)
	if len(r.sock.sent) <= before+1 {
		t.Fatalf("expected eventopts reply + refusal toast packet, got %d packets", len(r.sock.sent)-before)
	}
	foundToast := false
	for _, s := range r.sock.sent[before:] {
		if len(s.data) > 20 && s.data[19] == 3 && strings.Contains(string(s.data), "Needs 2 racers") {
			foundToast = true
		}
	}
	if !foundToast {
		t.Fatal("refuseLastMan toast was not delivered over eventopts")
	}
}

func TestRoadTripMissingCandidatesNoPanic(t *testing.T) {
	r := newLoadRig(t, 1)
	r.w.Roadtrip = true
	r.w.RtCandidates = nil
	r.w.RtState = RTDestinationVote
	r.w.RtVote(r.peers[0], 0)
	r.w.RtFinishVote()
	r.w.RtStartDrive()
}
