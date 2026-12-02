package auth

import (
	"crypto/ed25519"
	"testing"
)

// A sign-in ends the account's older tokens, except a session the game is using: a game reads its token once, at Play, so ending it
// would refuse the running game's invites and web services in the middle of a session.
func TestSplitSessionsKeepsTheGamesToken(t *testing.T) {
	now := 1_800_000_000.0
	rows := []sessionRow{
		{hash: []byte{1}, lastUsed: now - 5, gameUsed: now - 5},                               // game used it 5 s ago: keep
		{hash: []byte{2}, lastUsed: now - SessionLiveS + 1, gameUsed: now - SessionLiveS + 1}, // just inside: keep
		{hash: []byte{3}, lastUsed: now - SessionLiveS, gameUsed: now - SessionLiveS},         // exactly the limit: end
		{hash: []byte{4}, lastUsed: now - 5},                                                  // the launcher used it, no game: end
		{hash: []byte{5}, lastUsed: now - 3600, gameUsed: now - 3600},                         // game long gone: end
	}
	kept, dropped := splitSessions(rows, now)
	if len(kept) != 2 || len(dropped) != 3 {
		t.Fatalf("kept %d dropped %d, want 2 and 3", len(kept), len(dropped))
	}
	if kept[0].hash[0] != 1 || kept[1].hash[0] != 2 {
		t.Fatalf("kept the wrong rows: %v", kept)
	}
	for _, want := range []byte{3, 4, 5} {
		found := false
		for _, d := range dropped {
			found = found || d.hash[0] == want
		}
		if !found {
			t.Fatalf("row %d should have been dropped: %v", want, dropped)
		}
	}
}

// A registration and a sign-in the way a launcher makes them, for the session tests below.
func keepAccount(t *testing.T, s *Service, ip, tag string) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	chal, bits, _, err := s.Challenge(ip)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := unb64u(chal)
	if err != nil {
		t.Fatal(err)
	}
	var c uint64
	for !PowOK(raw, pub, c, bits) {
		c++
	}
	sig := ed25519.Sign(priv, SignMessage("dev", "register", raw, pub, []byte(tag)))
	if _, err := s.Register(ip, chal, B64u(pub), tag, int64(c), B64u(sig), ""); err != nil {
		t.Fatalf("register: %v", err)
	}
	return pub, priv
}

func keepSignIn(t *testing.T, s *Service, ip string, pub ed25519.PublicKey, priv ed25519.PrivateKey) (string, int64) {
	t.Helper()
	chal, _, _, err := s.Challenge(ip)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := unb64u(chal)
	if err != nil {
		t.Fatal(err)
	}
	sig := ed25519.Sign(priv, SignMessage(s.Env, "login", raw, pub))
	token, acct, _, err := s.Login(ip, chal, B64u(pub), B64u(sig), "launcher/test windows")
	if err != nil {
		t.Fatalf("sign-in: %v", err)
	}
	return token, acct.Xuid
}

// The game's token still works after the launcher signs in again, up to its own idle/hard limits.
func TestALiveGameSessionSurvivesTheNextSignIn(t *testing.T) {
	const ip = "203.0.113.21"
	now := 1_800_000_000.0
	s := service(t, &now)
	pub, priv := keepAccount(t, s, ip, "Keep Alive")
	game, _ := keepSignIn(t, s, ip, pub, priv)
	if _, err := s.AuthenticateGame(game, ip); err != nil { // the game makes a request
		t.Fatal(err)
	}
	now += 10
	launcher, _ := keepSignIn(t, s, ip, pub, priv)
	if _, err := s.Authenticate(game, ip); err != nil {
		t.Fatalf("a token the game used 10 s before a sign-in must stay valid: %v", err)
	}
	if _, err := s.Authenticate(launcher, ip); err != nil {
		t.Fatalf("the new token: %v", err)
	}
	now += SessionIdle + 1
	if _, err := s.Authenticate(game, ip); err == nil || err.(*Error).Code != "token_expired" {
		t.Fatalf("the kept token must keep its own idle limit: %v", err)
	}
}

// A token only the launcher used ends at the next sign-in even if it was used seconds ago: the exception is for games, not for any
// recent use.
func TestALauncherTokenIsEndedEvenIfUsedRecently(t *testing.T) {
	const ip = "203.0.113.22"
	now := 1_800_000_000.0
	s := service(t, &now)
	pub, priv := keepAccount(t, s, ip, "Launcher Only")
	old, _ := keepSignIn(t, s, ip, pub, priv)
	if _, err := s.Authenticate(old, ip); err != nil {
		t.Fatal(err)
	}
	now += 10
	keepSignIn(t, s, ip, pub, priv)
	if _, err := s.Authenticate(old, ip); err == nil || err.(*Error).Code != "invalid_token" {
		t.Fatalf("a launcher token must end at the next sign-in: %v", err)
	}
}

// A kick/ban still ends the kept token, so the exception cannot be used to survive a revocation.
func TestAKeptGameSessionIsEndedByAKick(t *testing.T) {
	const ip = "203.0.113.23"
	now := 1_800_000_000.0
	s := service(t, &now)
	pub, priv := keepAccount(t, s, ip, "Kicked Session")
	game, xuid := keepSignIn(t, s, ip, pub, priv)
	if _, err := s.AuthenticateGame(game, ip); err != nil {
		t.Fatal(err)
	}
	now += 10
	keepSignIn(t, s, ip, pub, priv) // the replacement keeps the game's token
	if _, err := s.Revoke(xuid); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate(game, ip); err == nil || err.(*Error).Code != "invalid_token" {
		t.Fatalf("a kicked account's kept token must end: %v", err)
	}
}

// After the launcher's logout the game's kept session is still live: the LSP asks LiveSessions before it clears the account's lobby state.
func TestLiveSessionsAfterALogout(t *testing.T) {
	const ip = "203.0.113.24"
	now := 1_800_000_000.0
	s := service(t, &now)
	pub, priv := keepAccount(t, s, ip, "Live Count")
	game, xuid := keepSignIn(t, s, ip, pub, priv)
	if _, err := s.AuthenticateGame(game, ip); err != nil { // the game uses its token, so the next sign-in keeps it
		t.Fatal(err)
	}
	now += 10
	launcher, _ := keepSignIn(t, s, ip, pub, priv)
	if n, err := s.LiveSessions(xuid); err != nil || n != 2 {
		t.Fatalf("two live sessions: %d, %v", n, err)
	}
	if err := s.Logout(launcher); err != nil {
		t.Fatal(err)
	}
	if n, err := s.LiveSessions(xuid); err != nil || n != 1 {
		t.Fatalf("the game's kept session should remain after the launcher's logout: %d, %v", n, err)
	}
	if _, err := s.Authenticate(game, ip); err != nil {
		t.Fatalf("the game's token should still work: %v", err)
	}
	if err := s.Logout(game); err != nil {
		t.Fatal(err)
	}
	if n, err := s.LiveSessions(xuid); err != nil || n != 0 {
		t.Fatalf("no session should remain: %d, %v", n, err)
	}
}
