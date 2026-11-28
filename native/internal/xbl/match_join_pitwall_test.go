package xbl

import "testing"

func TestMatchJoinUsesLatestTicketOnce(t *testing.T) {
	s := New(nil)
	now := 100.0
	s.Now = func() float64 { return now }
	target := &Session{Scid: "scid", Template: TargetTemplate, Name: "target"}
	s.sessions[lowerKey([3]string{target.Scid, target.Template, target.Name})] = target
	s.tickets["old"] = &Ticket{Scid: target.Scid, Xuid: "111", Lobby: target.Name, At: 90}
	s.tickets["latest"] = &Ticket{Scid: target.Scid, Xuid: "111", Lobby: target.Name, At: 98.75}
	s.tickets["advertise"] = &Ticket{Scid: target.Scid, Xuid: "111", Lobby: target.Name, At: 99, Preserve: "always"}
	if _, ok := s.matchJoinMillis(target, "222"); ok {
		t.Fatal("another player consumed the ticket")
	}
	if ms, ok := s.matchJoinMillis(target, "111"); !ok || ms != 1250 {
		t.Fatalf("completed join = %d ms, %t; want 1250 ms, true", ms, ok)
	}
	if _, ok := s.matchJoinMillis(target, "111"); ok || s.tickets["old"].Joined {
		t.Fatal("duplicate join fell back to an older ticket")
	}
}
