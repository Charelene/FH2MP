package mt

import (
	"testing"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/mt"
	"github.com/gotd/td/proto"

	"fh2mp/internal/mt/tl"
)

func TestStaleCiphertextDoesNotHijackLiveSession(t *testing.T) {
	ts := startServer(t, nil)
	victim := dialRaw(t, ts.addr, false).mustKey()
	victim.send(&mt.PingRequest{PingID: 1})
	victim.next(mt.NewSessionCreatedTypeID)
	victim.next(mt.PongTypeID)

	// Open a second connection sharing the same auth key + session_id and replay a frame with an expired msg_id.
	attacker := dialRaw(t, ts.addr, false)
	attacker.key = victim.key
	attacker.sid = victim.sid
	attacker.salt = victim.salt
	oldID := (time.Now().Add(-10*time.Minute).Unix() << 32) &^ 3
	attacker.sendRaw(attacker.salt, oldID, 1, encode(t, &mt.PingRequest{PingID: 99}))
	attacker.next(mt.BadMsgNotificationTypeID)

	// Victim's session must NOT have been hijacked onto attacker's connection.
	ts.s.mu.Lock()
	k := ts.s.keys[victim.key.ID]
	ts.s.mu.Unlock()
	k.mu.Lock()
	ss := k.sessions[victim.sid]
	k.mu.Unlock()
	ss.mu.Lock()
	connBefore := ss.conn
	ss.mu.Unlock()
	if connBefore == nil || connBefore.closed() {
		t.Fatal("victim session lost its connection")
	}
	attacker.nc.Close()
	victim.send(&mt.PingRequest{PingID: 2})
	var p mt.Pong
	if err := p.Decode(&bin.Buffer{Buf: victim.next(mt.PongTypeID).body}); err != nil || p.PingID != 2 {
		t.Fatalf("victim did not receive pong after attacker stale frame: %+v %v", p, err)
	}
}

func TestDestroyedSessionCannotBeReplayed(t *testing.T) {
	ts := startServer(t, nil)
	c1 := dialRaw(t, ts.addr, false).mustKey()
	c1.send(&mt.PingRequest{PingID: 1})
	c1.next(mt.NewSessionCreatedTypeID)
	c1.next(mt.PongTypeID)

	// Second session destroys c1's session.
	c2 := dialRaw(t, ts.addr, false)
	c2.key = c1.key
	c2.sid = c1.sid ^ 0x55aa
	c2.salt = c1.salt
	c2.send(&mt.DestroySessionRequest{SessionID: c1.sid})
	c2.next(mt.NewSessionCreatedTypeID)
	c2.next(proto.ResultTypeID)

	// Reusing c1's destroyed session_id must close the connection instead of recreating the session.
	c1.send(&mt.PingRequest{PingID: 2})
	if _, err := c1.readFrame(2 * time.Second); err == nil {
		t.Fatal("reusing a destroyed session_id was accepted instead of closing the connection")
	}
}

func TestGetDifferencePreservesUnackedE2EAcrossNonE2EAck(t *testing.T) {
	ts := startServer(t, nil)
	const xuid = int64(0x9000000000333)
	priv := ts.accs.add(xuid, "RacerE2E")

	c := dialRaw(t, ts.addr, false).mustKey().init()
	if _, e := c.signIn(priv, 1); e != nil {
		t.Fatalf("signIn: %+v", e)
	}

	// Populate pts 1..4 (non-E2E, acked), pts 5..7 (E2E), pts 8 (non-E2E notice), pts 9 (E2E).
	for i := 1; i <= 4; i++ {
		_, _ = ts.store.Append(xuid, encode(t, &tl.UpdateNotice{ID: int64(i), Text: "old", Date: 1}))
	}
	_ = ts.store.Ack(xuid, 4)
	for i := 5; i <= 7; i++ {
		_, _ = ts.store.AppendChat(xuid, encode(t, &tl.UpdateNewEncryptedMessage{Message: tl.EncryptedMessage{RandomID: int64(i), ChatID: 11, Date: 1, Bytes: []byte("abc"), Commitment: make([]byte, 32)}}), 11, true)
	}
	_, _ = ts.store.Append(xuid, encode(t, &tl.UpdateNotice{ID: 8, Text: "notice8", Date: 1}))
	_, _ = ts.store.AppendChat(xuid, encode(t, &tl.UpdateNewEncryptedMessage{Message: tl.EncryptedMessage{RandomID: 9, ChatID: 12, Date: 1, Bytes: []byte("xyz"), Commitment: make([]byte, 32)}}), 12, true)
	// Transport ack up to 9 deletes pts=8 and sets gone=8, while keeping pts=5,6,7,9.
	if err := ts.store.Ack(xuid, 9); err != nil {
		t.Fatal(err)
	}

	body, e := c.result(c.send(&tl.UpdatesGetDifferenceRequest{Pts: 4, Limit: 50}))
	if e != nil {
		t.Fatalf("getDifference rpc_error: %+v", e)
	}
	res, err := tl.DecodeUpdatesDifference(&bin.Buffer{Buf: body})
	if err != nil {
		t.Fatalf("decode difference: %v", err)
	}
	diff, ok := res.(*tl.UpdatesDifference)
	if !ok {
		t.Fatalf("getDifference returned %T, want *tl.UpdatesDifference with retained E2E updates", res)
	}
	if len(diff.NewUpdates) != 4 {
		t.Fatalf("got %d updates, want 4 retained E2E updates", len(diff.NewUpdates))
	}
}

func TestBindAtomicAndSessionBounds(t *testing.T) {
	ts := startServer(t, nil)
	s := ts.s

	// 1. Dead key cannot be bound into byXuid.
	deadKey := &authKey{sessions: map[int64]*session{}, dead: true}
	if err := s.bind(deadKey, 1001, "Dead", 1, nil); err == nil {
		t.Fatal("bind succeeded on dead authKey")
	}
	s.mu.Lock()
	if s.byXuid[1001] != nil {
		s.mu.Unlock()
		t.Fatal("dead authKey leaked into byXuid")
	}
	s.mu.Unlock()

	// 2. Bounded pushes and clean bySrv overwrite in session.
	ss := newSession(1, deadKey, time.Now())
	for i := 1; i <= maxPushes+50; i++ {
		ss.recordPush(int64(i), i)
	}
	if len(ss.pushes) > maxPushes {
		t.Fatalf("ss.pushes grew to %d > %d", len(ss.pushes), maxPushes)
	}
	ss.cacheResult(10, 100, []byte("a"))
	ss.cacheResult(10, 200, []byte("b"))
	if _, stale := ss.bySrv[100]; stale {
		t.Fatal("cacheResult left stale serverID in bySrv on overwrite")
	}
	if ss.bySrv[200] != 10 {
		t.Fatal("cacheResult did not record new serverID in bySrv")
	}
}
