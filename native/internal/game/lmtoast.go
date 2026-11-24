package game

import (
	"encoding/binary"
	"unicode/utf8"
)

// Last Man Standing pop-ups: the game's own HUD notification (FH2 Mod Platform show_toast: a picture, a title of up to 28 characters and a line of up to
// 45, bottom centre for about 5 s), shown by the shim. They ride the event options channel (eventopts.go) as a second datagram after the reply, type 3 of
// FH2MPEO1: id u32 @52, kind u8 @56, icon u8 @57, title length @58, subtitle length @59, title 28 bytes @60, subtitle 45 bytes @88, then the signature.
// UDP is unreliable, so a pop-up is repeated on every reply for lmToastKeep seconds; the shim shows each id once.
const (
	lmToastKeep     = 4.0
	lmToastMax      = 3
	lmToastTitleMax = 28
	lmToastSubMax   = 45
	eventoptsToast  = 136 // the type 3 datagram without its signature

	lmKindInfo    = 0
	lmKindWarning = 1
	lmKindOut     = 2
	lmKindWinner  = 3
)

type lmToast struct {
	ID         uint32
	Kind, Icon byte
	Title, Sub string
	At         float64
}

// lmClip cuts s to at most n bytes at a character boundary.
func lmClip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// lmToast queues a pop-up for p (what its shim will show the next replies).
func (w *World) lmToast(p *Peer, kind, icon byte, title, sub string) {
	w.lmToastSeq++
	t := &lmToast{ID: w.lmToastSeq, Kind: kind, Icon: icon, Title: lmClip(title, lmToastTitleMax), Sub: lmClip(sub, lmToastSubMax), At: w.Mono()}
	p.LmToasts = append(p.LmToasts, t)
	w.Logf("last man standing: pop-up #%d for owner %d: %s / %s", t.ID, p.Owner, t.Title, t.Sub)
}

// lmPending are the pop-ups to send now: the newest lmToastMax not older than lmToastKeep.
func (p *Peer) lmPending(now float64) []*lmToast {
	keep := p.LmToasts[:0]
	for _, t := range p.LmToasts {
		if now-t.At <= lmToastKeep {
			keep = append(keep, t)
		}
	}
	p.LmToasts = keep
	if len(keep) > lmToastMax {
		return keep[len(keep)-lmToastMax:]
	}
	return keep
}

// eventoptsToastPacket is the type 3 datagram (without its signature) for the request header (the first 52 bytes of a request: header, xuid, sequence
// number, ticket epoch).
func eventoptsToastPacket(header []byte, t *lmToast) []byte {
	d := make([]byte, eventoptsToast)
	copy(d, header[:52])
	d[19] = 3
	binary.LittleEndian.PutUint16(d[9:], eventoptsToast+32) // the length of the signed datagram
	binary.LittleEndian.PutUint32(d[52:], t.ID)
	d[56], d[57] = t.Kind, t.Icon
	d[58], d[59] = byte(len(t.Title)), byte(len(t.Sub))
	copy(d[60:60+lmToastTitleMax], t.Title)
	copy(d[88:88+lmToastSubMax], t.Sub)
	return d
}
