package xbl

import "testing"

func TestSessionAuthorizationGuards(t *testing.T) {
	r := newHeldSeatRig(t)

	// 1. Uninvited player cannot PUT into an existing private game.
	priv := "aaaa1111-2222-3333-4444-555566667777"
	r.putQos(priv, joinBody, "2001")
	if !r.s.AllocateServerFor(r.qosPath(priv), "2001") {
		t.Fatal("owner could not allocate server for private game")
	}
	if st, _ := r.s.PutSession(r.qosPath(priv), []byte(joinBody), "2099"); st != 403 {
		t.Fatalf("uninvited player joined private game: status %d, want 403", st)
	}

	// 2. Non-owner / non-member cannot AllocateServerFor another player's session.
	other := "bbbb1111-2222-3333-4444-555566667777"
	r.putQos(other, joinBody, "2001")
	if r.s.AllocateServerFor(r.qosPath(other), "2099") {
		t.Fatal("non-member was allowed to allocate server on another player's session")
	}

	// 3. Non-owner member cannot rewrite constants/properties on a server-owned public lobby in a 2nd PUT.
	pub := r.match("2001", true)
	pubPath := "/serviceconfigs/s/sessionTemplates/" + TargetTemplate + "/sessions/" + pub
	if st, _ := r.s.PutSession(pubPath, []byte(joinBody), "2001"); st != 200 {
		t.Fatalf("join public lobby failed: %d", st)
	}
	sabotage := `{"properties": {"system": {"closed": true}}, "constants": {"system": {"maxMembersCount": 1}}}`
	if st, _ := r.s.PutSession(pubPath, []byte(sabotage), "2001"); st != 403 {
		t.Fatalf("non-owner member rewrote server-owned lobby: status %d, want 403", st)
	}
}
