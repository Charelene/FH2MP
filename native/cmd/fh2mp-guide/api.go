package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// The Guide talks to the same LSP as the launcher, with the session the launcher wrote for the game (fh2mp-session.txt: xuid and token;
// fh2mp-lsp.txt: the server URL). It needs no sign-in of its own.

type Client struct {
	Base  string
	Token string
	Xuid  int64
	HTTP  *http.Client
}

type APIError struct {
	Status        int
	Code, Message string
}

func (e *APIError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return fmt.Sprintf("the server refused the request (%d %s)", e.Status, e.Code)
}

// LoadSession reads the two files the launcher wrote into the Azimuth folder's data\bin.
func LoadSession(bin string) (*Client, error) {
	raw, err := os.ReadFile(filepath.Join(bin, "fh2mp-session.txt"))
	if err != nil {
		return nil, fmt.Errorf("no session in %s: start the game from the launcher first (%v)", bin, err)
	}
	c := &Client{HTTP: &http.Client{Timeout: 6 * time.Second}}
	for _, line := range strings.Split(string(raw), "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		switch {
		case ok && k == "token":
			c.Token = v
		case ok && k == "xuid":
			c.Xuid, _ = strconv.ParseInt(v, 16, 64)
		}
	}
	url, err := os.ReadFile(filepath.Join(bin, "fh2mp-lsp.txt"))
	if err != nil {
		return nil, fmt.Errorf("no server address in %s: %v", bin, err)
	}
	c.Base = strings.TrimRight(strings.TrimSpace(string(url)), "/")
	if c.Token == "" || c.Base == "" {
		return nil, fmt.Errorf("the session in %s is incomplete", bin)
	}
	return c, nil
}

func (c *Client) do(method, path string, body any, out any) error {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, c.Base+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("User-Agent", "fh2mp-guide")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("the server did not answer: %w", err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 400 {
		var e struct{ Error, Message string }
		json.Unmarshal(data, &e)
		return &APIError{Status: resp.StatusCode, Code: e.Error, Message: e.Message}
	}
	if out != nil {
		return json.Unmarshal(data, out)
	}
	return nil
}

type card struct {
	Xuid     int64  `json:"xuid"`
	Gamertag string `json:"gamertag"`
	State    string `json:"state"`
	Lobby    *struct {
		Kind string `json:"kind"`
	} `json:"lobby"`
}

// Friends is the signed-in player's friend list as the Guide shows it, with the game they are in.
func (c *Client) Friends() ([]Friend, error) {
	var snap struct {
		Friends []card `json:"friends"`
	}
	if err := c.do("GET", "/v1/community", nil, &snap); err != nil {
		return nil, err
	}
	out := make([]Friend, 0, len(snap.Friends))
	for _, f := range snap.Friends {
		fr := Friend{Xuid: f.Xuid, Tag: f.Gamertag, Status: Offline, Presence: "Offline"}
		switch f.State {
		case "playing":
			fr.Status, fr.Presence = Online, "Forza Horizon 2"
			if f.Lobby != nil {
				fr.Joinable = true
				switch f.Lobby.Kind {
				case "freeroam":
					fr.Presence = "Forza Horizon 2 - Free Roam"
				case "roadtrip":
					fr.Presence = "Forza Horizon 2 - Road Trip"
				}
			}
		case "online":
			fr.Status, fr.Presence = Online, "Online"
		}
		out = append(out, fr)
	}
	return out, nil
}

// Invite sends a game invite to one friend, with an optional text.
func (c *Client) Invite(xuid int64, text string) error {
	body := map[string]any{"player": strconv.FormatInt(xuid, 10)}
	if text != "" {
		body["text"] = text
	}
	return c.do("POST", "/v1/community/invites", body, nil)
}
