package lsp

import (
	"crypto/rand"
	"fmt"
	"strings"
	"testing"
	"time"

	"fh2mp/internal/auth"
	"fh2mp/internal/db"
	"fh2mp/internal/dbtest"
	"fh2mp/internal/pyjson"
	"fh2mp/internal/xbl"
)

// A sign-in keeps the session a running game uses (auth.Login). When the launcher that signed in later signs out again, that game's seats,
// reservations and tickets are still in use, so OnLogout must not drop the account's lobby state; only the account's last live session does.
func TestLogoutKeepsALiveGameSessionsSeats(t *testing.T) {
	t.Setenv("FH2MP_AUTH_SECRET", "test-secret")
	hub := &logoutHub{}
	c := &Core{Xbl: xbl.New(hub)}
	d, err := db.Open(dbtest.New(t, ""))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	s, err := auth.NewService(d, "dev", "optional", "open", "exact")
	if err != nil {
		t.Fatal(err)
	}
	c.Auth = s

	// An account with one live session: the game's, which a later sign-in kept.
	xuid := int64(0x00090000abcd)
	now := float64(time.Now().Unix())
	var pub, hash [32]byte
	rand.Read(pub[:])
	rand.Read(hash[:])
	if _, err := d.Exec("INSERT INTO accounts (xuid, pubkey, gamertag, gamertag_key, created) VALUES (?,?,?,?,?)",
		xuid, pub[:], "Kept Seat", "kept seat", now); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec("INSERT INTO auth_sessions (token_hash, xuid, ip, client, created, last_used, expires, hard_expires) VALUES (?,?,?,?,?,?,?,?)",
		hash[:], xuid, "203.0.113.5", "launcher/test", now, now, now+3600, now+3600); err != nil {
		t.Fatal(err)
	}

	who := fmt.Sprint(xuid)
	path := "/serviceconfigs/s/sessionTemplates/" + xbl.TargetTemplate + "/sessions/00000000-0000-4000-8000-000000000002"
	join := []byte(`{"members": {"me": {"properties": {"system": {"active": true}}}}}`)
	for _, x := range []string{who, "1002"} {
		if st, _ := c.Xbl.PutSession(path, join, x); st != 200 && st != 201 {
			t.Fatalf("PUT as %s: status %d", x, st)
		}
	}
	members := func() string {
		st, doc := c.Xbl.GetSession(path, "")
		if st != 200 {
			t.Fatalf("GET: status %d", st)
		}
		text, err := pyjson.Dumps(doc, pyjson.Opts{})
		if err != nil {
			t.Fatal(err)
		}
		return text
	}

	// The launcher that signed in later signs out: the game's session is still live, so its seat stays.
	c.OnLogout(xuid, "fh2.launcher-token")
	if text := members(); !strings.Contains(text, fmt.Sprintf("%q", who)) {
		t.Fatalf("a live game session's seat was dropped: %s", text)
	}
	if !strings.Contains(members(), `"1002"`) {
		t.Fatal("the other player lost its seat")
	}
	if n := len(hub.control); n == 0 || !strings.HasPrefix(hub.control[n-1], "logout ") {
		t.Fatalf("the signed-out session's own connections should still end: %q", hub.control)
	}

	// The game ended too (its session gone): the next logout clears the account's lobby state as before.
	if _, err := d.Exec("DELETE FROM auth_sessions WHERE xuid=?", xuid); err != nil {
		t.Fatal(err)
	}
	c.OnLogout(xuid, "fh2.launcher-token")
	if text := members(); strings.Contains(text, fmt.Sprintf("%q", who)) {
		t.Fatalf("the seat of an account with no live session should be gone: %s", text)
	}
}
