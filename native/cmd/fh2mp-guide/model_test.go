package main

import "testing"

func testGuide() *Guide {
	return NewGuide("Invite to Game", "", []Friend{
		{Tag: "Zed", Status: Offline},
		{Tag: "bob", Status: Online},
		{Tag: "Amy", Status: Away},
	})
}

func TestOrderOnlineFirstThenByName(t *testing.T) {
	g := testGuide()
	var got []string
	for _, i := range g.Order {
		got = append(got, g.Friends[i].Tag)
	}
	if want := "Amy bob Zed"; got[0]+" "+got[1]+" "+got[2] != want {
		t.Fatalf("order %v, want %s", got, want)
	}
}

func TestInviteIsOneFriendAtATime(t *testing.T) {
	g := testGuide()
	g.Press(KeyDown)
	g.Press(KeyA)
	g.Message = "hi"
	g.Press(KeyA)
	if !g.Done || g.Out == nil || g.Out.Kind != "invite" || g.Out.Tag != "bob" || g.Out.Message != "hi" {
		t.Fatalf("result %+v", g.Out)
	}
}

func TestOfflineFriendCannotBeInvited(t *testing.T) {
	g := testGuide()
	g.Press(KeyDown)
	g.Press(KeyDown)
	g.Press(KeyA)
	if g.OptionEnabled(OptInvite) || g.Opt != OptMessage {
		t.Fatalf("offline friend: invite enabled=%v, cursor on %d", g.OptionEnabled(OptInvite), g.Opt)
	}
	g.Press(KeyUp)
	if g.Opt != OptMessage {
		t.Fatal("cursor moved onto a disabled row")
	}
}

func TestBackLeavesWithoutResult(t *testing.T) {
	g := testGuide()
	g.Press(KeyA)
	g.Press(KeyB)
	if g.Screen != ScreenFriends || g.Done {
		t.Fatal("B on the options screen must go back one level")
	}
	g.Press(KeyB)
	if !g.Done || g.Out != nil {
		t.Fatal("B on the friends list must close the Guide with no result")
	}
}

func TestSendErrorKeepsGuideOpenOnANotice(t *testing.T) {
	g := testGuide()
	g.Press(KeyDown) // bob, online
	g.Press(KeyA)
	g.Send = func(Result) error { return errString("Start or join a game first.") }
	g.Press(KeyA)
	if g.Done || g.Screen != ScreenNotice || g.NoticeOK || g.Notice != "Start or join a game first." {
		t.Fatalf("after a refusal: done=%v screen=%v notice=%q", g.Done, g.Screen, g.Notice)
	}
	g.Press(KeyA)
	if g.Done || g.Screen != ScreenOptions {
		t.Fatal("OK on an error notice must return to the friend's options")
	}
	g.Send = func(Result) error { return nil }
	g.Press(KeyA)
	if g.Screen != ScreenNotice || !g.NoticeOK || g.Out == nil || g.Out.Tag != "bob" {
		t.Fatalf("after success: screen=%v ok=%v out=%+v", g.Screen, g.NoticeOK, g.Out)
	}
	g.Press(KeyA)
	if !g.Done {
		t.Fatal("OK on the success notice must close the Guide")
	}
}

type errString string

func (e errString) Error() string { return string(e) }

func TestTypingBuildsTheMessage(t *testing.T) {
	g := testGuide()
	g.Press(KeyDown)
	g.Press(KeyA)
	g.Press(KeyDown) // Write a Message
	g.Press(KeyA)
	if !g.Typing() {
		t.Fatal("not typing after choosing Write a Message")
	}
	for _, r := range "hi!\x07" {
		g.Type(r)
	}
	g.Backspace()
	g.Type('?')
	g.Press(KeyA)
	if g.Screen != ScreenOptions || g.Message != "hi?" {
		t.Fatalf("screen=%v message=%q", g.Screen, g.Message)
	}
	g.Press(KeyDown)
	g.Press(KeyUp)
	g.Press(KeyA) // write again
	for i := 0; i < MaxMessage+5; i++ {
		g.Type('x')
	}
	if len([]rune(g.Draft)) != MaxMessage {
		t.Fatalf("draft is %d characters, the cap is %d", len([]rune(g.Draft)), MaxMessage)
	}
}
