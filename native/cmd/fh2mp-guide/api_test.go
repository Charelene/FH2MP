package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func session(t *testing.T, url string) string {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "fh2mp-session.txt"), []byte("xuid=2533277673447315\ntoken=tok123\nrun=abc\n"), 0o600)
	os.WriteFile(filepath.Join(dir, "fh2mp-lsp.txt"), []byte(url+"/\n"), 0o644)
	return dir
}

func TestFriendsAreReadFromTheCommunitySnapshot(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/community" || r.Header.Get("Authorization") != "Bearer tok123" {
			http.Error(w, "no", 403)
			return
		}
		w.Write([]byte(`{"friends":[
			{"xuid":11,"gamertag":"Ann","state":"playing","lobby":{"kind":"freeroam","id":"x"}},
			{"xuid":12,"gamertag":"Bob","state":"online","lobby":null},
			{"xuid":13,"gamertag":"Cy","state":"offline","lobby":null}]}`))
	}))
	defer srv.Close()
	c, err := LoadSession(session(t, srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	if c.Xuid != 0x2533277673447315 || c.Base != srv.URL {
		t.Fatalf("session: %+v", c)
	}
	fr, err := c.Friends()
	if err != nil {
		t.Fatal(err)
	}
	want := []Friend{
		{Xuid: 11, Tag: "Ann", Presence: "Forza Horizon 2 - Free Roam", Status: Online, Joinable: true},
		{Xuid: 12, Tag: "Bob", Presence: "Online", Status: Online},
		{Xuid: 13, Tag: "Cy", Presence: "Offline", Status: Offline},
	}
	for i := range want {
		if fr[i] != want[i] {
			t.Errorf("friend %d = %+v, want %+v", i, fr[i], want[i])
		}
	}
}

func TestInviteSendsTheFriendAndTheText(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/v1/community/invites" {
			http.Error(w, "no", 404)
			return
		}
		got = map[string]any{}
		json.NewDecoder(r.Body).Decode(&got)
		w.Write([]byte(`{"ok":true,"id":1}`))
	}))
	defer srv.Close()
	c, _ := LoadSession(session(t, srv.URL))
	if err := c.Invite(77, "come drive"); err != nil {
		t.Fatal(err)
	}
	if got["player"] != "77" || got["text"] != "come drive" {
		t.Fatalf("body %v", got)
	}
	if err := c.Invite(77, ""); err != nil {
		t.Fatal(err)
	}
	if _, has := got["text"]; has {
		t.Fatalf("an empty message must not be sent: %v", got)
	}
}

func TestServerRefusalReachesThePlayerInTheServersWords(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(409)
		w.Write([]byte(`{"error":"not_in_game","message":"Start or join a game first, then invite your friends."}`))
	}))
	defer srv.Close()
	c, _ := LoadSession(session(t, srv.URL))
	err := c.Invite(1, "")
	ae, ok := err.(*APIError)
	if !ok || ae.Code != "not_in_game" || err.Error() != "Start or join a game first, then invite your friends." {
		t.Fatalf("error %#v", err)
	}
}

func TestMissingSessionSaysWhatToDo(t *testing.T) {
	if _, err := LoadSession(t.TempDir()); err == nil {
		t.Fatal("a folder without a session was accepted")
	}
}
