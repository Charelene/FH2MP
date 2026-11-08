package main

import "sort"

// The Guide's state machine for the invite picker. No drawing and no I/O here, so it is testable on any OS and the
// renderer only reads it. Behaviour follows the Xbox 360 Guide: one friend at a time (the 360 had no multi-select),
// offline friends can be messaged but not invited to a game.

type Status int

const (
	Online Status = iota
	Away
	Busy
	Offline
)

type Friend struct {
	Xuid     int64
	Tag      string
	Presence string // second line under the gamertag, "Forza Horizon 2 - Free Roam" as the 360 friends list showed it
	Status   Status
	Joinable bool
}

type Screen int

const (
	ScreenFriends Screen = iota
	ScreenOptions
	ScreenText   // typing the message
	ScreenNotice // the answer to a send: it went out, or why it did not
)

type Key int

const (
	KeyUp Key = iota
	KeyDown
	KeyA
	KeyB
	KeyX
	KeyY
)

// Option rows on the per-friend screen, in the order the 360 listed them.
const (
	OptInvite = iota
	OptMessage
	OptVoice
	OptCard
	optCount
)

var OptionLabels = [optCount]string{"Send Game Invite", "Write a Message", "Record Voice Message", "View Gamercard"}

type Result struct {
	Kind    string // "invite", "card" or "message"
	Tag     string
	Xuid    int64
	Message string
	Voice   bool
}

type Guide struct {
	Title    string
	Subtitle string
	Friends  []Friend
	Order    []int // indexes into Friends: online first, then the rest, each group by name
	Screen   Screen
	Cursor   int // position in Order
	Opt      int
	Message  string
	Voice    bool
	Done     bool
	Out      *Result
	ScrollY  float64
	Draft    string // the message being typed
	Notice   string
	NoticeOK bool
	// Send delivers an invite. Nil in the demo, where the picker just ends with the result. An error keeps the Guide open on a notice.
	Send func(Result) error
}

func NewGuide(title, subtitle string, friends []Friend) *Guide {
	g := &Guide{Title: title, Subtitle: subtitle, Friends: friends}
	g.Order = make([]int, len(friends))
	for i := range friends {
		g.Order[i] = i
	}
	sort.SliceStable(g.Order, func(a, b int) bool {
		fa, fb := friends[g.Order[a]], friends[g.Order[b]]
		oa, ob := fa.Status != Offline, fb.Status != Offline
		if oa != ob {
			return oa
		}
		return lower(fa.Tag) < lower(fb.Tag)
	})
	return g
}

func lower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 32
		}
	}
	return string(b)
}

func (g *Guide) Selected() *Friend {
	if len(g.Order) == 0 {
		return nil
	}
	return &g.Friends[g.Order[g.Cursor]]
}

// OptionEnabled: a game invite needs the friend to be online.
func (g *Guide) OptionEnabled(opt int) bool {
	f := g.Selected()
	return f != nil && (opt != OptInvite || f.Status != Offline)
}

func (g *Guide) Press(k Key) {
	if g.Done {
		return
	}
	switch g.Screen {
	case ScreenFriends:
		switch k {
		case KeyUp:
			if g.Cursor > 0 {
				g.Cursor--
			}
		case KeyDown:
			if g.Cursor+1 < len(g.Order) {
				g.Cursor++
			}
		case KeyA:
			if g.Selected() != nil {
				g.Screen, g.Opt = ScreenOptions, 0
				if !g.OptionEnabled(OptInvite) {
					g.Opt = OptMessage
				}
			}
		case KeyY:
			if f := g.Selected(); f != nil {
				g.finish(&Result{Kind: "card", Tag: f.Tag})
			}
		case KeyB:
			g.finish(nil)
		}
	case ScreenText:
		switch k {
		case KeyA:
			g.Message, g.Screen = g.Draft, ScreenOptions
		case KeyB:
			g.Screen = ScreenOptions
		}
	case ScreenNotice:
		if k == KeyA || k == KeyB {
			if g.NoticeOK {
				g.Done = true
			} else {
				g.Screen = ScreenOptions
			}
		}
	case ScreenOptions:
		switch k {
		case KeyUp:
			for o := g.Opt - 1; o >= 0; o-- {
				if g.OptionEnabled(o) {
					g.Opt = o
					break
				}
			}
		case KeyDown:
			for o := g.Opt + 1; o < optCount; o++ {
				if g.OptionEnabled(o) {
					g.Opt = o
					break
				}
			}
		case KeyB:
			g.Screen = ScreenFriends
		case KeyA:
			f := g.Selected()
			switch g.Opt {
			case OptInvite:
				r := Result{Kind: "invite", Tag: f.Tag, Xuid: f.Xuid, Message: g.Message, Voice: g.Voice}
				if g.Send == nil {
					g.finish(&r)
					break
				}
				if err := g.Send(r); err != nil {
					g.Notice, g.NoticeOK = err.Error(), false
				} else {
					g.Notice, g.NoticeOK = "Game invite sent to "+f.Tag+".", true
					g.Out = &r
				}
				g.Screen = ScreenNotice
			case OptCard:
				g.finish(&Result{Kind: "card", Tag: f.Tag})
			case OptMessage:
				g.Draft, g.Screen = g.Message, ScreenText
			}
			// OptVoice opens the recorder; it comes with the voice engine.
		}
	}
}

func (g *Guide) finish(r *Result) {
	g.Out, g.Done = r, true
}

// MaxMessage is how many characters an invite message may hold; the server refuses more.
const MaxMessage = 256

func (g *Guide) Typing() bool { return g.Screen == ScreenText && !g.Done }

// Type adds a character to the message being typed; control characters are ignored.
func (g *Guide) Type(r rune) {
	if g.Typing() && r >= 32 && r != 127 && len([]rune(g.Draft)) < MaxMessage {
		g.Draft += string(r)
	}
}

func (g *Guide) Backspace() {
	if g.Typing() {
		if rs := []rune(g.Draft); len(rs) > 0 {
			g.Draft = string(rs[:len(rs)-1])
		}
	}
}
