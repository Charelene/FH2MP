package clubs

import (
	"errors"
	"testing"

	"fh2mp/internal/db"
	"fh2mp/internal/dbtest"
)

func TestLeaderSelfDemotionAndCoLeaderTransferCap(t *testing.T) {
	d, err := db.Open(dbtest.New(t, ""))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	for x := int64(1); x <= 6; x++ {
		if _, err := d.Exec("INSERT INTO players (xuid, gamertag, first_seen, last_seen) VALUES (?,?,?,?)", x, "P"+string(rune('0'+x)), 1.0, 1.0); err != nil {
			t.Fatal(err)
		}
	}
	s := New(d)
	cid, err := s.Create(1, "TST1", "Test Club", "", PrivacyOpen, 0, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	// Leader cannot demote themselves and orphan the club.
	if _, _, err := s.ChangeRole(1, 1, RoleCoLeader); err == nil {
		t.Fatal("leader was allowed to self-demote to Co-Leader")
	} else {
		var ce *Error
		if !errors.As(err, &ce) || ce.Code != Codes["no_privilege"] {
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if _, _, err := s.ChangeRole(1, 1, RoleMember); err == nil {
		t.Fatal("leader was allowed to self-demote to Member")
	}

	// Fill all 3 Co-Leader slots (xuids 2, 3, 4) and add member 5.
	for x := int64(2); x <= 5; x++ {
		if _, _, err := s.RequestJoin(x, &cid, ""); err != nil {
			t.Fatal(err)
		}
	}
	for x := int64(2); x <= 4; x++ {
		if _, _, err := s.ChangeRole(1, x, RoleCoLeader); err != nil {
			t.Fatal(err)
		}
	}
	// Promoting Member 5 to Leader when 3 Co-Leaders already exist must not exceed MaxCoLeaders.
	if _, _, err := s.ChangeRole(1, 5, RoleLeader); err != nil {
		t.Fatalf("leadership transfer failed: %v", err)
	}
	members, err := s.Members(cid, 20)
	if err != nil {
		t.Fatal(err)
	}
	coLeaders, leaders := 0, 0
	for _, m := range members {
		if m.Role == RoleCoLeader {
			coLeaders++
		}
		if m.Role == RoleLeader {
			leaders++
		}
	}
	if leaders != 1 || coLeaders > MaxCoLeaders {
		t.Fatalf("after transfer: leaders=%d coLeaders=%d (max %d)", leaders, coLeaders, MaxCoLeaders)
	}
}
